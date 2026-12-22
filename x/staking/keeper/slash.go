package keeper

import (
	"context"
	"errors"
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/staking/types"

	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

// Event emitted when a validator self-stake penalty is confiscated into slash_pool.
const (
	EventTypeSlashConfiscated = "slash_confiscated"

	AttributeKeyValidator  = "validator"
	AttributeKeyPenalty    = "penalty"
	AttributeKeyAmount     = "amount"
	AttributeKeySourcePool = "source_pool"
)

// Slash confiscates a penalty strictly from the validator's own self-stake and
// transfers it to slash_pool without diluting any third-party delegators.
//
// Key V2.1.3 / Audit improvements over earlier drafts:
//  1. Penalty is calculated directly on the validator's actual self-stake
//     (selfStake * slashFactor), not total delegated power — delegators lose 0.
//  2. Unbonded validators log a warning and return (0, nil) instead of
//     returning an error in BeginBlock (preventing a consensus chain halt on
//     delayed slashing/evidence calls).
//  3. Confiscation uses Unbond (which removes tokens and shares in equal ratio),
//     keeping validator.Tokens / validator.DelegatorShares constant so every
//     delegator's staked balance is bit-for-bit unchanged.
//  4. Confiscated ATOS moves into slash_pool (no Minter/Burner permissions) so
//     circulating/pegged supply stays intact and governance controls payouts
//     via MsgSpendSlashPool.
func (k Keeper) Slash(
	ctx context.Context,
	consAddr sdk.ConsAddress,
	infractionHeight, _ int64,
	slashFactor math.LegacyDec,
) (math.Int, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	logger := k.Logger(ctx)

	if slashFactor.IsNegative() {
		return math.ZeroInt(), fmt.Errorf("attempted to slash with a negative slash factor: %v", slashFactor)
	}
	if infractionHeight > sdkCtx.BlockHeight() {
		return math.ZeroInt(), fmt.Errorf(
			"impossible attempt to slash future infraction at height %d but we are at height %d",
			infractionHeight, sdkCtx.BlockHeight())
	}

	validator, err := k.GetValidatorByConsAddr(ctx, consAddr)
	if errors.Is(err, types.ErrNoValidatorFound) {
		logger.Error(
			"WARNING: ignored attempt to slash a nonexistent validator",
			"cons_addr", consAddr.String(),
		)
		return math.ZeroInt(), nil
	} else if err != nil {
		return math.ZeroInt(), err
	}

	// Never fail BeginBlock on an already-unbonded validator: log and skip so
	// delayed evidence/slashing cannot halt the chain.
	if validator.IsUnbonded() {
		logger.Error(
			"WARNING: skipped slash for already-unbonded validator",
			"validator", validator.GetOperator(),
			"infraction_height", infractionHeight,
		)
		return math.ZeroInt(), nil
	}

	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return math.ZeroInt(), err
	}
	selfDelegator := sdk.AccAddress(valAddr)

	sourcePool := types.BondedPoolName
	if validator.IsUnbonding() {
		sourcePool = types.NotBondedPoolName
	}

	delegation, err := k.GetDelegation(ctx, selfDelegator, valAddr)
	if errors.Is(err, types.ErrNoDelegation) {
		logger.Error(
			"validator has no self-delegation to slash; penalty not applied",
			"validator", validator.GetOperator(),
		)
		return math.ZeroInt(), nil
	} else if err != nil {
		return math.ZeroInt(), err
	}

	// Compute penalty strictly from actual self-stake (v21.3 spec #3).
	selfStake := validator.TokensFromShares(delegation.Shares).TruncateInt()
	if !selfStake.IsPositive() {
		return math.ZeroInt(), nil
	}
	penalty := math.LegacyNewDecFromInt(selfStake).Mul(slashFactor).TruncateInt()
	confiscate := math.MinInt(penalty, selfStake)
	if !confiscate.IsPositive() {
		logger.Info(
			"no validator slashing because self-stake slash amount is zero",
			"validator", validator.GetOperator(),
			"slash_factor", slashFactor.String(),
		)
		return math.ZeroInt(), nil
	}

	shares, err := k.ValidateUnbondAmount(ctx, selfDelegator, valAddr, confiscate)
	if err != nil {
		return math.ZeroInt(), err
	}
	confiscated, err := k.Unbond(ctx, selfDelegator, valAddr, shares)
	if err != nil {
		return math.ZeroInt(), err
	}
	if !confiscated.IsPositive() {
		return math.ZeroInt(), nil
	}

	bondDenom, err := k.BondDenom(ctx)
	if err != nil {
		return math.ZeroInt(), err
	}
	coins := sdk.NewCoins(sdk.NewCoin(bondDenom, confiscated))
	if err := k.bk.SendCoinsFromModuleToModule(
		ctx, sourcePool, tokenomicstypes.SlashPoolName, coins,
	); err != nil {
		return math.ZeroInt(), err
	}

	logger.Info(
		"validator self-stake confiscated to slash pool",
		"validator", validator.GetOperator(),
		"slash_factor", slashFactor.String(),
		"self_stake", selfStake.String(),
		"confiscated", confiscated.String(),
		"source_pool", sourcePool,
	)
	sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
		EventTypeSlashConfiscated,
		sdk.NewAttribute(AttributeKeyValidator, validator.GetOperator()),
		sdk.NewAttribute(AttributeKeyPenalty, penalty.String()),
		sdk.NewAttribute(AttributeKeyAmount, confiscated.String()),
		sdk.NewAttribute(AttributeKeySourcePool, sourcePool),
	))

	return confiscated, nil
}

// SlashWithInfractionReason overrides the embedded SDK keeper's entry point
// (used by x/evidence and x/slashing) so both downtime and double-sign slashes
// route through Atoshi's self-stake confiscation path.
func (k Keeper) SlashWithInfractionReason(
	ctx context.Context,
	consAddr sdk.ConsAddress,
	infractionHeight, power int64,
	slashFactor math.LegacyDec,
	_ types.Infraction,
) (math.Int, error) {
	return k.Slash(ctx, consAddr, infractionHeight, power, slashFactor)
}
