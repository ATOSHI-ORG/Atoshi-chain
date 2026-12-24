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

// Slash confiscates a penalty strictly from the validator's own self-stake
// (including any self-stake undelegated or redelegated at or after
// infractionHeight) and transfers it to slash_pool without diluting any
// third-party delegators.
//
// Key V2.1.3 / Audit guarantees:
//  1. Penalty is calculated directly on the validator's actual self-stake
//     (active self-delegation + immature self-unbonding + immature
//     self-redelegation created at/after infractionHeight), never touching
//     third-party delegators.
//  2. Unbonding/redelegating self-stake after an infraction cannot evade
//     slashing during the unbonding window.
//  3. Already-unbonded validators never return a BeginBlock-halting error.
//  4. Active confiscation uses Unbond (removing shares and tokens in equal
//     ratio), so validator.Tokens / validator.DelegatorShares stays constant
//     and every third-party delegator's staked balance is bit-for-bit unchanged.
//  5. Confiscated ATOS moves into slash_pool (no Minter/Burner permissions) so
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

	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return math.ZeroInt(), err
	}
	selfDelegator := sdk.AccAddress(valAddr)

	totalPenalty := math.ZeroInt()
	bondedConfiscated := math.ZeroInt()
	notBondedConfiscated := math.ZeroInt()

	// 1. Confiscate from the validator's own immature unbonding entries created
	// at or after infractionHeight so undelegating after an infraction cannot
	// evade slashing.
	ubdPenalty, ubdTaken, err := k.confiscateSelfUnbonding(ctx, selfDelegator, valAddr, infractionHeight, slashFactor)
	if err != nil {
		return math.ZeroInt(), err
	}
	totalPenalty = totalPenalty.Add(ubdPenalty)
	notBondedConfiscated = notBondedConfiscated.Add(ubdTaken)

	// 2. Confiscate from the validator's own immature redelegations out of this
	// validator created at or after infractionHeight.
	redPenalty, redBonded, redNotBonded, err := k.confiscateSelfRedelegations(ctx, selfDelegator, valAddr, infractionHeight, slashFactor)
	if err != nil {
		return math.ZeroInt(), err
	}
	totalPenalty = totalPenalty.Add(redPenalty)
	bondedConfiscated = bondedConfiscated.Add(redBonded)
	notBondedConfiscated = notBondedConfiscated.Add(redNotBonded)

	// 3. Confiscate from any remaining active self-delegation on this validator
	// (skipped if the validator is already unbonded so BeginBlock can never halt).
	if !validator.IsUnbonded() {
		// Re-read validator in case earlier operations touched state.
		validator, err = k.GetValidator(ctx, valAddr)
		if err != nil && !errors.Is(err, types.ErrNoValidatorFound) {
			return math.ZeroInt(), err
		}
		if err == nil && !validator.IsUnbonded() {
			wasBonded := validator.IsBonded()
			activePenalty, activeTaken, err := k.confiscateActiveSelfStake(ctx, validator, selfDelegator, valAddr, slashFactor)
			if err != nil {
				return math.ZeroInt(), err
			}
			totalPenalty = totalPenalty.Add(activePenalty)
			if wasBonded {
				bondedConfiscated = bondedConfiscated.Add(activeTaken)
			} else {
				notBondedConfiscated = notBondedConfiscated.Add(activeTaken)
			}
		}
	}

	confiscated := bondedConfiscated.Add(notBondedConfiscated)
	if !confiscated.IsPositive() {
		if validator.IsUnbonded() {
			logger.Error(
				"WARNING: skipped slash for already-unbonded validator with no slashable self-stake",
				"validator", validator.GetOperator(),
				"infraction_height", infractionHeight,
			)
		} else {
			logger.Info(
				"no validator slashing because slashable self-stake amount is zero",
				"validator", validator.GetOperator(),
				"slash_factor", slashFactor.String(),
			)
		}
		return math.ZeroInt(), nil
	}

	bondDenom, err := k.BondDenom(ctx)
	if err != nil {
		return math.ZeroInt(), err
	}
	sourcePool := types.BondedPoolName
	if bondedConfiscated.IsPositive() {
		coins := sdk.NewCoins(sdk.NewCoin(bondDenom, bondedConfiscated))
		if err := k.bk.SendCoinsFromModuleToModule(
			ctx, types.BondedPoolName, tokenomicstypes.SlashPoolName, coins,
		); err != nil {
			return math.ZeroInt(), err
		}
	}
	if notBondedConfiscated.IsPositive() {
		if !bondedConfiscated.IsPositive() {
			sourcePool = types.NotBondedPoolName
		} else {
			sourcePool = types.BondedPoolName + "+" + types.NotBondedPoolName
		}
		coins := sdk.NewCoins(sdk.NewCoin(bondDenom, notBondedConfiscated))
		if err := k.bk.SendCoinsFromModuleToModule(
			ctx, types.NotBondedPoolName, tokenomicstypes.SlashPoolName, coins,
		); err != nil {
			return math.ZeroInt(), err
		}
	}

	logger.Info(
		"validator self-stake confiscated to slash pool",
		"validator", validator.GetOperator(),
		"slash_factor", slashFactor.String(),
		"penalty", totalPenalty.String(),
		"confiscated", confiscated.String(),
		"source_pool", sourcePool,
	)
	sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
		EventTypeSlashConfiscated,
		sdk.NewAttribute(AttributeKeyValidator, validator.GetOperator()),
		sdk.NewAttribute(AttributeKeyPenalty, totalPenalty.String()),
		sdk.NewAttribute(AttributeKeyAmount, confiscated.String()),
		sdk.NewAttribute(AttributeKeySourcePool, sourcePool),
	))

	return confiscated, nil
}

// confiscateActiveSelfStake unbonds slashFactor of the validator's current
// self-delegation without diluting any third-party delegators.
func (k Keeper) confiscateActiveSelfStake(
	ctx context.Context,
	validator types.Validator,
	selfDelegator sdk.AccAddress,
	valAddr sdk.ValAddress,
	slashFactor math.LegacyDec,
) (penalty, confiscated math.Int, err error) {
	delegation, err := k.GetDelegation(ctx, selfDelegator, valAddr)
	if errors.Is(err, types.ErrNoDelegation) {
		return math.ZeroInt(), math.ZeroInt(), nil
	} else if err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}

	selfStake := validator.TokensFromShares(delegation.Shares).TruncateInt()
	if !selfStake.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), nil
	}
	penalty = math.LegacyNewDecFromInt(selfStake).Mul(slashFactor).TruncateInt()
	confiscate := math.MinInt(penalty, selfStake)
	if !confiscate.IsPositive() {
		return penalty, math.ZeroInt(), nil
	}

	shares, err := k.ValidateUnbondAmount(ctx, selfDelegator, valAddr, confiscate)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}
	taken, err := k.Unbond(ctx, selfDelegator, valAddr, shares)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}
	return penalty, taken, nil
}

// confiscateSelfUnbonding slashes any immature unbonding entries of the
// validator's own self-stake created at or after infractionHeight.
// Tokens remain in NotBondedPool until the caller transfers taken to slash_pool.
func (k Keeper) confiscateSelfUnbonding(
	ctx context.Context,
	selfDelegator sdk.AccAddress,
	valAddr sdk.ValAddress,
	infractionHeight int64,
	slashFactor math.LegacyDec,
) (totalPenalty, taken math.Int, err error) {
	totalPenalty = math.ZeroInt()
	taken = math.ZeroInt()

	ubd, err := k.GetUnbondingDelegation(ctx, selfDelegator, valAddr)
	if errors.Is(err, types.ErrNoUnbondingDelegation) {
		return totalPenalty, taken, nil
	} else if err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}

	now := sdk.UnwrapSDKContext(ctx).BlockHeader().Time
	modified := false
	for i, entry := range ubd.Entries {
		if entry.CreationHeight < infractionHeight {
			continue
		}
		if entry.IsMature(now) && !entry.OnHold() {
			continue
		}

		slashAmt := slashFactor.MulInt(entry.InitialBalance).TruncateInt()
		totalPenalty = totalPenalty.Add(slashAmt)
		cut := math.MinInt(slashAmt, entry.Balance)
		if !cut.IsPositive() {
			continue
		}

		entry.Balance = entry.Balance.Sub(cut)
		ubd.Entries[i] = entry
		taken = taken.Add(cut)
		modified = true
	}

	if modified {
		if err := k.SetUnbondingDelegation(ctx, ubd); err != nil {
			return math.ZeroInt(), math.ZeroInt(), err
		}
	}
	return totalPenalty, taken, nil
}

// confiscateSelfRedelegations slashes any immature redelegations of the
// validator's own self-stake moved to another validator at or after
// infractionHeight (including if subsequently undelegated from the destination
// validator). Third-party delegators on both validators lose zero tokens.
func (k Keeper) confiscateSelfRedelegations(
	ctx context.Context,
	selfDelegator sdk.AccAddress,
	srcValAddr sdk.ValAddress,
	infractionHeight int64,
	slashFactor math.LegacyDec,
) (totalPenalty, bondedTaken, notBondedTaken math.Int, err error) {
	totalPenalty = math.ZeroInt()
	bondedTaken = math.ZeroInt()
	notBondedTaken = math.ZeroInt()

	reds, err := k.GetRedelegationsFromSrcValidator(ctx, srcValAddr)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), err
	}

	now := sdk.UnwrapSDKContext(ctx).BlockHeader().Time
	selfDelStr := selfDelegator.String()

	for _, red := range reds {
		if red.DelegatorAddress != selfDelStr {
			continue
		}
		valDstAddr, err := k.ValidatorAddressCodec().StringToBytes(red.ValidatorDstAddress)
		if err != nil {
			return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), err
		}

		for _, entry := range red.Entries {
			if entry.CreationHeight < infractionHeight {
				continue
			}
			if entry.IsMature(now) && !entry.OnHold() {
				continue
			}

			slashAmt := slashFactor.MulInt(entry.InitialBalance).TruncateInt()
			totalPenalty = totalPenalty.Add(slashAmt)
			if !slashAmt.IsPositive() {
				continue
			}

			// First check if selfDelegator already undelegated from the destination validator.
			dstUbd, ubdErr := k.GetUnbondingDelegation(ctx, selfDelegator, valDstAddr)
			if ubdErr == nil {
				ubdModified := false
				for i, uEntry := range dstUbd.Entries {
					if !slashAmt.IsPositive() {
						break
					}
					if uEntry.CreationHeight < infractionHeight || (uEntry.IsMature(now) && !uEntry.OnHold()) {
						continue
					}
					cut := math.MinInt(slashAmt, uEntry.Balance)
					if !cut.IsPositive() {
						continue
					}
					slashAmt = slashAmt.Sub(cut)
					notBondedTaken = notBondedTaken.Add(cut)
					uEntry.Balance = uEntry.Balance.Sub(cut)
					dstUbd.Entries[i] = uEntry
					ubdModified = true
				}
				if ubdModified {
					if err := k.SetUnbondingDelegation(ctx, dstUbd); err != nil {
						return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), err
					}
				}
			}

			if !slashAmt.IsPositive() {
				continue
			}

			// Confiscate the remaining penalty from the moved delegation on dstValidator.
			del, delErr := k.GetDelegation(ctx, selfDelegator, valDstAddr)
			if delErr != nil {
				continue
			}
			dstVal, valErr := k.GetValidator(ctx, valDstAddr)
			if valErr != nil {
				continue
			}
			wasBonded := dstVal.IsBonded()

			sharesToUnbond, err := dstVal.SharesFromTokens(slashAmt)
			if err != nil {
				continue
			}
			maxShares := entry.SharesDst
			if del.Shares.LT(maxShares) {
				maxShares = del.Shares
			}
			if sharesToUnbond.GT(maxShares) {
				sharesToUnbond = maxShares
			}
			if !sharesToUnbond.IsPositive() {
				continue
			}

			tokensTaken, err := k.Unbond(ctx, selfDelegator, valDstAddr, sharesToUnbond)
			if err != nil {
				return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), err
			}
			if wasBonded {
				bondedTaken = bondedTaken.Add(tokensTaken)
			} else {
				notBondedTaken = notBondedTaken.Add(tokensTaken)
			}
		}
	}

	return totalPenalty, bondedTaken, notBondedTaken, nil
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
