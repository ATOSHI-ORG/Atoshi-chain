package keeper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"

	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

type msgServer struct {
	Keeper
}

func NewMsgServerImpl(keeper Keeper) tokenomicstypes.MsgServer {
	return &msgServer{Keeper: keeper}
}

var _ tokenomicstypes.MsgServer = msgServer{}

func (k msgServer) ClaimMigrationTokens(goCtx context.Context, msg *tokenomicstypes.MsgClaimMigrationTokens) (*tokenomicstypes.MsgClaimMigrationTokensResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if k.HasMigrationClaimed(ctx, msg.Claimer) {
		return nil, tokenomicstypes.ErrAlreadyClaimed
	}

	params := k.GetParams(ctx)
	if params.MigrationMerkleRoot == "" {
		return nil, tokenomicstypes.ErrInvalidMerkleProof
	}

	if params.MigrationClaimEndTimeUnix > 0 && ctx.BlockTime().Unix() > params.MigrationClaimEndTimeUnix {
		return nil, tokenomicstypes.ErrUnauthorized
	}

	ok := verifyMerkleClaim(msg.Claimer, msg.Amount, msg.MerkleProof, params.MigrationMerkleRoot)
	if !ok {
		return nil, tokenomicstypes.ErrInvalidMerkleProof
	}

	recipient, err := sdk.AccAddressFromBech32(msg.Claimer)
	if err != nil {
		return nil, err
	}
	coin := sdk.NewCoin(k.baseDenom(), msg.Amount)
	poolAddr := k.accountKeeper.GetModuleAddress(tokenomicstypes.MigrationPoolName)
	available := k.bankKeeper.GetBalance(ctx, poolAddr, k.baseDenom()).Amount
	if available.LT(msg.Amount) {
		return nil, tokenomicstypes.ErrInsufficientClaimable
	}
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, tokenomicstypes.MigrationPoolName, recipient, sdk.NewCoins(coin)); err != nil {
		return nil, err
	}

	k.SetMigrationClaimed(ctx, msg.Claimer)

	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			tokenomicstypes.EventTypeClaimMigration,
			sdk.NewAttribute(tokenomicstypes.AttributeKeyRecipient, msg.Claimer),
			sdk.NewAttribute(tokenomicstypes.AttributeKeyAmount, msg.Amount.String()),
		),
	)

	return &tokenomicstypes.MsgClaimMigrationTokensResponse{}, nil
}

func (k msgServer) UpdateParams(goCtx context.Context, msg *tokenomicstypes.MsgUpdateParams) (*tokenomicstypes.MsgUpdateParamsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if k.GetAuthority() != msg.Authority {
		return nil, fmt.Errorf("unauthorized: expected %s, got %s", k.GetAuthority(), msg.Authority)
	}
	if err := k.SetParams(ctx, msg.Params); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(tokenomicstypes.EventTypeUpdateParams))
	return &tokenomicstypes.MsgUpdateParamsResponse{}, nil
}

const (
	defaultForceJailDuration = 24 * time.Hour
	// maxForceJailSeconds is 100 years. Far longer values overflow time.Duration
	// and would give a jail that ends in the past.
	maxForceJailSeconds = 100 * 365 * 24 * 60 * 60
)

// SpendSlashPool transfers confiscated validator self-stake from slash_pool to
// a governance-designated recipient.
func (k msgServer) SpendSlashPool(goCtx context.Context, msg *tokenomicstypes.MsgSpendSlashPool) (*tokenomicstypes.MsgSpendSlashPoolResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if k.GetAuthority() != msg.Authority {
		return nil, fmt.Errorf("unauthorized: expected %s, got %s", k.GetAuthority(), msg.Authority)
	}
	recipient, err := sdk.AccAddressFromBech32(msg.Recipient)
	if err != nil {
		return nil, fmt.Errorf("invalid recipient %q: %w", msg.Recipient, err)
	}
	if !msg.Amount.IsValid() || !msg.Amount.IsAllPositive() {
		return nil, fmt.Errorf("spend amount must be valid and positive, got %s", msg.Amount)
	}

	if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, tokenomicstypes.SlashPoolName, recipient, msg.Amount); err != nil {
		return nil, err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeSpendSlashPool,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyRecipient, msg.Recipient),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyAmount, msg.Amount.String()),
	))
	return &tokenomicstypes.MsgSpendSlashPoolResponse{}, nil
}

// ForceJail allows governance to forcefully jail (or permanently tombstone) a
// validator. The validator is immediately marked jailed in x/staking (so it is
// evicted from the CometBFT active set at the next EndBlock) and locked out in
// x/slashing until JailUntil (or permanently when Tombstone=true).
func (k msgServer) ForceJail(goCtx context.Context, msg *tokenomicstypes.MsgForceJail) (*tokenomicstypes.MsgForceJailResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if k.GetAuthority() != msg.Authority {
		return nil, fmt.Errorf("unauthorized: expected %s, got %s", k.GetAuthority(), msg.Authority)
	}
	if msg.JailDurationSeconds < 0 {
		return nil, fmt.Errorf("jail_duration_seconds must be non-negative, got %d", msg.JailDurationSeconds)
	}
	if msg.JailDurationSeconds > maxForceJailSeconds {
		return nil, fmt.Errorf("jail_duration_seconds must not exceed %d, got %d; use tombstone for a permanent ban",
			maxForceJailSeconds, msg.JailDurationSeconds)
	}

	valAddr, err := sdk.ValAddressFromBech32(msg.ValidatorAddress)
	if err != nil {
		return nil, fmt.Errorf("invalid validator address %q: %w", msg.ValidatorAddress, err)
	}
	validator, err := k.stakingKeeper.GetValidator(ctx, valAddr)
	if err != nil {
		return nil, fmt.Errorf("validator %s not found: %w", msg.ValidatorAddress, err)
	}
	consAddrBz, err := validator.GetConsAddr()
	if err != nil {
		return nil, err
	}
	consAddr := sdk.ConsAddress(consAddrBz)

	// Jail in x/staking if not already jailed (allows governance to extend jail
	// or upgrade an already-jailed validator to a permanent tombstone).
	if !validator.IsJailed() {
		if err := k.stakingKeeper.Jail(ctx, consAddr); err != nil {
			return nil, err
		}
	}

	var jailUntil time.Time
	if msg.Tombstone {
		jailUntil = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	} else {
		dur := defaultForceJailDuration
		if msg.JailDurationSeconds > 0 {
			dur = time.Duration(msg.JailDurationSeconds) * time.Second
		}
		jailUntil = ctx.BlockTime().Add(dur)
	}

	if k.slashingKeeper != nil {
		// Ensure ValidatorSigningInfo exists even if the validator has never
		// entered the active set yet, so JailUntil / Tombstone cannot fail.
		info, err := k.slashingKeeper.GetValidatorSigningInfo(ctx, consAddr)
		if err != nil {
			initInfo := slashingtypes.NewValidatorSigningInfo(
				consAddr,
				ctx.BlockHeight(),
				0,
				jailUntil,
				false,
				0,
			)
			if err := k.slashingKeeper.SetValidatorSigningInfo(ctx, consAddr, initInfo); err != nil {
				return nil, err
			}
		} else if info.JailedUntil.After(jailUntil) {
			// Never let a validator out earlier than it already would be.
			jailUntil = info.JailedUntil
		}

		if err := k.slashingKeeper.JailUntil(ctx, consAddr, jailUntil); err != nil {
			return nil, err
		}
		if msg.Tombstone && !k.slashingKeeper.IsTombstoned(ctx, consAddr) {
			if err := k.slashingKeeper.Tombstone(ctx, consAddr); err != nil {
				return nil, err
			}
		}
	}

	k.Logger(ctx).Info(
		"governance force-jailed validator",
		"validator", msg.ValidatorAddress,
		"cons_addr", consAddr.String(),
		"jail_until", jailUntil.UTC().Format(time.RFC3339),
		"tombstone", msg.Tombstone,
		"reason", msg.Reason,
	)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeForceJail,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyValidator, msg.ValidatorAddress),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyConsAddr, consAddr.String()),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyJailUntil, jailUntil.UTC().Format(time.RFC3339)),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyTombstone, strconv.FormatBool(msg.Tombstone)),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyReason, msg.Reason),
	))

	return &tokenomicstypes.MsgForceJailResponse{}, nil
}

// migrationLeafHash computes the canonical Merkle leaf for a migration claim.
// Encoding (length-prefixed, double-hashed; OpenZeppelin-style):
//
//	payload  = uvarint(len(claimer)) || claimer || uvarint(len(amountBytes)) || amountBytes
//	inner    = sha256(payload)
//	leaf     = sha256(inner)
//
// Length prefixes prevent boundary ambiguity (e.g. ("a","b1") vs ("ab","1")).
// Double-hashing prevents second-preimage attacks where a crafted leaf could
// collide with an internal node hash.
func migrationLeafHash(claimer string, amount math.Int) []byte {
	amountBytes := []byte(amount.String())
	var buf []byte
	var lenBuf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(lenBuf[:], uint64(len(claimer)))
	buf = append(buf, lenBuf[:n]...)
	buf = append(buf, claimer...)
	n = binary.PutUvarint(lenBuf[:], uint64(len(amountBytes)))
	buf = append(buf, lenBuf[:n]...)
	buf = append(buf, amountBytes...)
	inner := sha256.Sum256(buf)
	leaf := sha256.Sum256(inner[:])
	return leaf[:]
}

func verifyMerkleClaim(claimer string, amount math.Int, proof [][]byte, rootHex string) bool {
	root, err := hex.DecodeString(rootHex)
	if err != nil || len(root) == 0 {
		return false
	}

	current := migrationLeafHash(claimer, amount)
	for _, sibling := range proof {
		if len(sibling) != sha256.Size {
			return false
		}
		combined := make([]byte, 0, len(current)+len(sibling))
		// Sort the pair so the proof is direction-agnostic (OpenZeppelin convention).
		if bytes.Compare(current, sibling) <= 0 {
			combined = append(combined, current...)
			combined = append(combined, sibling...)
		} else {
			combined = append(combined, sibling...)
			combined = append(combined, current...)
		}
		h := sha256.Sum256(combined)
		current = h[:]
	}
	return bytes.Equal(current, root)
}
