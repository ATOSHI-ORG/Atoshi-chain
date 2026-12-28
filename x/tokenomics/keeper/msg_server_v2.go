package keeper

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

// Upper bound on entries per MsgSeedLegacyDebts so one proposal cannot carry
// an unbounded state write. 34,737 snapshot addresses fit in 7 proposals.
const maxLegacyDebtEntriesPerMsg = 5000

const warpDenomPrefix = "hyperlane/"

func (k msgServer) requireAuthority(authority string) error {
	if k.GetAuthority() != authority {
		return fmt.Errorf("unauthorized: expected %s, got %s", k.GetAuthority(), authority)
	}
	return nil
}

// SetBridgeOutQuota toggles bridge-out quota enforcement and sets the global
// per-address legacy release cap (an O(1) write unlocking the next round for
// every snapshot address).
func (k msgServer) SetBridgeOutQuota(goCtx context.Context, msg *tokenomicstypes.MsgSetBridgeOutQuota) (*tokenomicstypes.MsgSetBridgeOutQuotaResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := k.requireAuthority(msg.Authority); err != nil {
		return nil, err
	}
	if k.bridgeQuota == nil {
		return nil, fmt.Errorf("bridge quota controller is not wired")
	}
	if msg.GlobalLegacyReleaseCap.IsNil() || msg.GlobalLegacyReleaseCap.IsNegative() {
		return nil, fmt.Errorf("global_legacy_release_cap must be non-negative")
	}

	k.bridgeQuota.SetBridgeOutQuotaEnabled(ctx, msg.Enabled)
	if err := k.bridgeQuota.SetGlobalLegacyReleaseCap(ctx, msg.GlobalLegacyReleaseCap); err != nil {
		return nil, err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeSetBridgeOutQuota,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyEnabled, strconv.FormatBool(msg.Enabled)),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyAmount, msg.GlobalLegacyReleaseCap.String()),
	))
	return &tokenomicstypes.MsgSetBridgeOutQuotaResponse{}, nil
}

// SeedLegacyDebts records (or overwrites) snapshot users' historical legacy
// debt. Existing FreeQuota and LegacyClaimed are preserved by the keeper.
func (k msgServer) SeedLegacyDebts(goCtx context.Context, msg *tokenomicstypes.MsgSeedLegacyDebts) (*tokenomicstypes.MsgSeedLegacyDebtsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := k.requireAuthority(msg.Authority); err != nil {
		return nil, err
	}
	if k.bridgeQuota == nil {
		return nil, fmt.Errorf("bridge quota controller is not wired")
	}
	if len(msg.Entries) == 0 {
		return nil, fmt.Errorf("entries must not be empty")
	}
	if len(msg.Entries) > maxLegacyDebtEntriesPerMsg {
		return nil, fmt.Errorf("too many entries: %d > %d", len(msg.Entries), maxLegacyDebtEntriesPerMsg)
	}

	seen := make(map[string]struct{}, len(msg.Entries))
	for i, e := range msg.Entries {
		addr, err := sdk.AccAddressFromBech32(e.Address)
		if err != nil {
			return nil, fmt.Errorf("entry %d: invalid address %q: %w", i, e.Address, err)
		}
		key := addr.String() // canonical bech32, same key ExecuteBridgeOut uses
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("entry %d: duplicate address %s", i, key)
		}
		seen[key] = struct{}{}
		if e.SnapshotDebt.IsNil() || e.SnapshotDebt.IsNegative() {
			return nil, fmt.Errorf("entry %d: snapshot_debt must be non-negative", i)
		}
		if err := k.bridgeQuota.SeedLegacyDebt(ctx, key, e.SnapshotDebt); err != nil {
			return nil, fmt.Errorf("entry %d: %w", i, err)
		}
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeSeedLegacyDebts,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyCount, strconv.Itoa(len(msg.Entries))),
	))
	return &tokenomicstypes.MsgSeedLegacyDebtsResponse{}, nil
}

// SetNativeContractGuard toggles the ATOS/ATOX smart-contract guard and edits
// the whitelist of official contracts allowed to hold them. Enabled covers both
// coins: true also bans ATOS, which v22.0.0 leaves open, and false also lifts the
// ATOX ban v22.0.0 sets.
func (k msgServer) SetNativeContractGuard(goCtx context.Context, msg *tokenomicstypes.MsgSetNativeContractGuard) (*tokenomicstypes.MsgSetNativeContractGuardResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := k.requireAuthority(msg.Authority); err != nil {
		return nil, err
	}
	if k.contractGuard == nil {
		return nil, fmt.Errorf("native contract guard controller is not wired")
	}

	parse := func(list []string, field string) ([]common.Address, error) {
		out := make([]common.Address, 0, len(list))
		for _, s := range list {
			if !common.IsHexAddress(s) {
				return nil, fmt.Errorf("%s: %q is not a valid 0x address", field, s)
			}
			a := common.HexToAddress(s)
			if a == (common.Address{}) {
				return nil, fmt.Errorf("%s: zero address not allowed", field)
			}
			out = append(out, a)
		}
		return out, nil
	}
	adds, err := parse(msg.AddWhitelist, "add_whitelist")
	if err != nil {
		return nil, err
	}
	removes, err := parse(msg.RemoveWhitelist, "remove_whitelist")
	if err != nil {
		return nil, err
	}

	k.contractGuard.SetNativeContractTransferRestricted(ctx, msg.Enabled)
	k.contractGuard.SetAtoxContractTransferRestricted(ctx, msg.Enabled)
	for _, a := range removes {
		k.contractGuard.SetNativeContractWhitelist(ctx, a, false)
	}
	for _, a := range adds {
		k.contractGuard.SetNativeContractWhitelist(ctx, a, true)
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeSetNativeContractGuard,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyEnabled, strconv.FormatBool(msg.Enabled)),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyAdded, strings.Join(msg.AddWhitelist, ",")),
		sdk.NewAttribute(tokenomicstypes.AttributeKeyRemoved, strings.Join(msg.RemoveWhitelist, ",")),
	))
	return &tokenomicstypes.MsgSetNativeContractGuardResponse{}, nil
}

// SetWarpTokenMetadata sets bank denom metadata for a Hyperlane Warp denom so
// the ERC-20 precompile reports the right name/symbol/decimals. Restricted to
// hyperlane/* denoms: governance cannot relabel ATOS, ATOX or other coins here.
func (k msgServer) SetWarpTokenMetadata(goCtx context.Context, msg *tokenomicstypes.MsgSetWarpTokenMetadata) (*tokenomicstypes.MsgSetWarpTokenMetadataResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := k.requireAuthority(msg.Authority); err != nil {
		return nil, err
	}
	if k.metadataSetter == nil {
		return nil, fmt.Errorf("denom metadata setter is not wired")
	}
	md := msg.Metadata
	if !strings.HasPrefix(md.Base, warpDenomPrefix) {
		return nil, fmt.Errorf("metadata base %q must be a %s* warp denom", md.Base, warpDenomPrefix)
	}
	if err := md.Validate(); err != nil {
		return nil, fmt.Errorf("invalid metadata: %w", err)
	}
	// The WarpPayload carries raw 18-decimal amounts on both chains, so the
	// display unit must keep exponent 18 or wallets would misreport balances.
	for _, u := range md.DenomUnits {
		if u.Denom == md.Display && u.Exponent != 18 {
			return nil, fmt.Errorf("display unit %q must have exponent 18, got %d", md.Display, u.Exponent)
		}
	}

	k.metadataSetter.SetDenomMetaData(ctx, md)

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		tokenomicstypes.EventTypeSetWarpTokenMetadata,
		sdk.NewAttribute(tokenomicstypes.AttributeKeyDenom, md.Base),
		sdk.NewAttribute(tokenomicstypes.AttributeKeySymbol, md.Symbol),
	))
	return &tokenomicstypes.MsgSetWarpTokenMetadataResponse{}, nil
}
