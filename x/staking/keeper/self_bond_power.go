package keeper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"

	abci "github.com/cometbft/cometbft/abci/types"
	gogotypes "github.com/cosmos/gogoproto/types"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/staking/types"
)

// keySelfBondPowerEnabled lives in x/staking's KVStore under a high prefix
// byte (0xF1) well outside the SDK's reserved 0x00..0x73 range.
var (
	keySelfBondPowerEnabled = []byte{0xF1}
	selfBondFlagTrue        = []byte{0x01}
)

// IsSelfBondPowerEnabled reports whether consensus voting power and active
// validator ranking (top MaxValidators) are computed strictly from each
// validator's own self-delegated stake rather than total delegated tokens.
func (k Keeper) IsSelfBondPowerEnabled(ctx context.Context) bool {
	if k.storeService == nil {
		return false
	}
	store := k.storeService.OpenKVStore(ctx)
	bz, err := store.Get(keySelfBondPowerEnabled)
	if err != nil {
		panic(err)
	}
	return len(bz) > 0 && bz[0] == 1
}

// SetSelfBondPowerEnabled enables or disables self-bond-only consensus power.
func (k Keeper) SetSelfBondPowerEnabled(ctx context.Context, enabled bool) error {
	store := k.storeService.OpenKVStore(ctx)
	if enabled {
		return store.Set(keySelfBondPowerEnabled, selfBondFlagTrue)
	}
	return store.Delete(keySelfBondPowerEnabled)
}

// SelfBondTokens returns a validator's current self-delegated token amount
// (zero if the validator has no self-delegation).
func (k Keeper) SelfBondTokens(ctx context.Context, validator types.Validator) (math.Int, error) {
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return math.ZeroInt(), err
	}
	selfDelegator := sdk.AccAddress(valAddr)
	del, err := k.GetDelegation(ctx, selfDelegator, valAddr)
	if errors.Is(err, types.ErrNoDelegation) {
		return math.ZeroInt(), nil
	}
	if err != nil {
		return math.ZeroInt(), err
	}
	if !del.Shares.IsPositive() || !validator.DelegatorShares.IsPositive() {
		return math.ZeroInt(), nil
	}
	return validator.TokensFromShares(del.Shares).TruncateInt(), nil
}

// SelfBondConsensusPower returns the CometBFT consensus voting power derived
// solely from the validator's own self-delegated stake.
func (k Keeper) SelfBondConsensusPower(ctx context.Context, validator types.Validator) (int64, error) {
	selfTokens, err := k.SelfBondTokens(ctx, validator)
	if err != nil {
		return 0, err
	}
	if !selfTokens.IsPositive() {
		return 0, nil
	}
	return sdk.TokensToConsensusPower(selfTokens, k.PowerReduction(ctx)), nil
}

// BeginBlocker records historical info like the SDK does, but survives an upgrade
// that lowered max_validators below the number of active validators earlier in
// the same block. The set only shrinks in EndBlock, and until then the SDK panics
// on finding more validators than the limit. The limit is raised for this read.
func (k Keeper) BeginBlocker(ctx context.Context) error {
	params, err := k.GetParams(ctx)
	if err != nil {
		return err
	}
	active := uint32(0)
	if err := k.IterateLastValidatorPowers(ctx, func(sdk.ValAddress, int64) bool {
		active++
		return false
	}); err != nil {
		return err
	}
	if active <= params.MaxValidators {
		return k.Keeper.BeginBlocker(ctx)
	}

	raised := params
	raised.MaxValidators = active
	if err := k.SetParams(ctx, raised); err != nil {
		return err
	}
	if err := k.Keeper.BeginBlocker(ctx); err != nil {
		return err
	}
	return k.SetParams(ctx, params)
}

// EndBlocker runs at the end of every block. When self-bond consensus power is
// enabled it executes Atoshi's self-bond validator-set selection; otherwise it
// delegates directly to the stock Cosmos SDK EndBlocker.
func (k Keeper) EndBlocker(ctx context.Context) ([]abci.ValidatorUpdate, error) {
	if !k.IsSelfBondPowerEnabled(ctx) {
		return k.Keeper.EndBlocker(ctx)
	}
	return k.BlockValidatorUpdates(ctx)
}

// BlockValidatorUpdates mirrors the Cosmos SDK staking BlockValidatorUpdates
// pipeline, replacing ApplyAndReturnValidatorSetUpdates with the self-bond
// ranking implementation while keeping all mature unbonding & redelegation
// queues identical.
func (k Keeper) BlockValidatorUpdates(ctx context.Context) ([]abci.ValidatorUpdate, error) {
	validatorUpdates, err := k.ApplyAndReturnValidatorSetUpdates(ctx)
	if err != nil {
		return nil, err
	}

	if err = k.UnbondAllMatureValidators(ctx); err != nil {
		return nil, err
	}

	sdkCtx := sdk.UnwrapSDKContext(ctx)
	matureUnbonds, err := k.DequeueAllMatureUBDQueue(ctx, sdkCtx.BlockHeader().Time)
	if err != nil {
		return nil, err
	}
	for _, dvPair := range matureUnbonds {
		addr, err := k.ValidatorAddressCodec().StringToBytes(dvPair.ValidatorAddress)
		if err != nil {
			return nil, err
		}
		delegatorAddress, err := k.ak.AddressCodec().StringToBytes(dvPair.DelegatorAddress)
		if err != nil {
			return nil, err
		}
		balances, err := k.CompleteUnbonding(ctx, delegatorAddress, addr)
		if err != nil {
			continue
		}
		sdkCtx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeCompleteUnbonding,
				sdk.NewAttribute(sdk.AttributeKeyAmount, balances.String()),
				sdk.NewAttribute(types.AttributeKeyValidator, dvPair.ValidatorAddress),
				sdk.NewAttribute(types.AttributeKeyDelegator, dvPair.DelegatorAddress),
			),
		)
	}

	matureRedelegations, err := k.DequeueAllMatureRedelegationQueue(ctx, sdkCtx.BlockHeader().Time)
	if err != nil {
		return nil, err
	}
	for _, dvvTriplet := range matureRedelegations {
		valSrcAddr, err := k.ValidatorAddressCodec().StringToBytes(dvvTriplet.ValidatorSrcAddress)
		if err != nil {
			return nil, err
		}
		valDstAddr, err := k.ValidatorAddressCodec().StringToBytes(dvvTriplet.ValidatorDstAddress)
		if err != nil {
			return nil, err
		}
		delegatorAddress, err := k.ak.AddressCodec().StringToBytes(dvvTriplet.DelegatorAddress)
		if err != nil {
			return nil, err
		}
		balances, err := k.CompleteRedelegation(ctx, delegatorAddress, valSrcAddr, valDstAddr)
		if err != nil {
			continue
		}
		sdkCtx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeCompleteRedelegation,
				sdk.NewAttribute(sdk.AttributeKeyAmount, balances.String()),
				sdk.NewAttribute(types.AttributeKeyDelegator, dvvTriplet.DelegatorAddress),
				sdk.NewAttribute(types.AttributeKeySrcValidator, dvvTriplet.ValidatorSrcAddress),
				sdk.NewAttribute(types.AttributeKeyDstValidator, dvvTriplet.ValidatorDstAddress),
			),
		)
	}

	return validatorUpdates, nil
}

type selfBondCandidate struct {
	validator types.Validator
	valAddr   sdk.ValAddress
	power     int64
}

// ApplyAndReturnValidatorSetUpdates ranks all non-jailed validators strictly
// by their own self-bond consensus power, selects the top params.MaxValidators
// (27 after V2 upgrade), updates CometBFT powers to self-bond power, and moves
// full validator token pools cleanly between NotBondedPool and BondedPool so
// every staking/distribution invariant stays intact.
func (k Keeper) ApplyAndReturnValidatorSetUpdates(ctx context.Context) (updates []abci.ValidatorUpdate, err error) {
	if !k.IsSelfBondPowerEnabled(ctx) {
		return k.Keeper.ApplyAndReturnValidatorSetUpdates(ctx)
	}

	params, err := k.GetParams(ctx)
	if err != nil {
		return nil, err
	}
	maxValidators := int(params.MaxValidators)
	totalPower := math.ZeroInt()
	amtFromBondedToNotBonded, amtFromNotBondedToBonded := math.ZeroInt(), math.ZeroInt()

	// Load last bonded validator powers keyed by valoper bech32.
	last, err := k.lastValidatorsByAddr(ctx)
	if err != nil {
		return nil, err
	}

	allValidators, err := k.GetAllValidators(ctx)
	if err != nil {
		return nil, err
	}

	candidates := make([]selfBondCandidate, 0, len(allValidators))
	for _, val := range allValidators {
		if val.Jailed {
			continue
		}
		selfPower, err := k.SelfBondConsensusPower(ctx, val)
		if err != nil {
			return nil, err
		}
		if selfPower <= 0 {
			continue
		}
		valAddr, err := k.ValidatorAddressCodec().StringToBytes(val.GetOperator())
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, selfBondCandidate{
			validator: val,
			valAddr:   valAddr,
			power:     selfPower,
		})
	}

	// Deterministic descending rank by self-bond power, tie-broken by operator address bytes.
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].power != candidates[j].power {
			return candidates[i].power > candidates[j].power
		}
		return bytes.Compare(candidates[i].valAddr, candidates[j].valAddr) < 0
	})

	if len(candidates) > maxValidators {
		candidates = candidates[:maxValidators]
	}

	for _, cand := range candidates {
		validator := cand.validator
		valAddr := cand.valAddr

		switch {
		case validator.IsUnbonded(), validator.IsUnbonding():
			validator, err = k.bondValidatorRecord(ctx, validator, valAddr)
			if err != nil {
				return nil, err
			}
			amtFromNotBondedToBonded = amtFromNotBondedToBonded.Add(validator.GetTokens())
		case validator.IsBonded():
			// already bonded
		default:
			panic("unexpected validator status")
		}

		valAddrStr := validator.GetOperator()
		oldPowerBytes, found := last[valAddrStr]
		newPower := cand.power
		newPowerBytes := k.cdc.MustMarshal(&gogotypes.Int64Value{Value: newPower})

		if !found || !bytes.Equal(oldPowerBytes, newPowerBytes) {
			tmPk, err := validator.TmConsPublicKey()
			if err != nil {
				return nil, err
			}
			updates = append(updates, abci.ValidatorUpdate{
				PubKey: tmPk,
				Power:  newPower,
			})
			if err = k.SetLastValidatorPower(ctx, valAddr, newPower); err != nil {
				return nil, err
			}
		}

		delete(last, valAddrStr)
		totalPower = totalPower.Add(math.NewInt(newPower))
	}

	// Any validator still in `last` was either jailed, dropped below top
	// MaxValidators by self-bond power, or lost all self-bond power.
	noLongerBonded := make([][]byte, 0, len(last))
	for valAddrStr := range last {
		bz, err := k.ValidatorAddressCodec().StringToBytes(valAddrStr)
		if err != nil {
			return nil, err
		}
		noLongerBonded = append(noLongerBonded, bz)
	}
	sort.SliceStable(noLongerBonded, func(i, j int) bool {
		return bytes.Compare(noLongerBonded[i], noLongerBonded[j]) < 0
	})

	for _, valAddrBytes := range noLongerBonded {
		validator, err := k.GetValidator(ctx, valAddrBytes)
		if err != nil {
			return nil, err
		}
		if validator.IsBonded() {
			validator, err = k.BeginUnbondingValidator(ctx, validator)
			if err != nil {
				return nil, err
			}
			amtFromBondedToNotBonded = amtFromBondedToNotBonded.Add(validator.GetTokens())
		}
		if err = k.DeleteLastValidatorPower(ctx, valAddrBytes); err != nil {
			return nil, err
		}
		updates = append(updates, validator.ABCIValidatorUpdateZero())
	}

	// Rebalance BondedPool <-> NotBondedPool in a single net transfer.
	bondDenom, err := k.BondDenom(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case amtFromNotBondedToBonded.GT(amtFromBondedToNotBonded):
		diff := amtFromNotBondedToBonded.Sub(amtFromBondedToNotBonded)
		coins := sdk.NewCoins(sdk.NewCoin(bondDenom, diff))
		if err = k.bk.SendCoinsFromModuleToModule(ctx, types.NotBondedPoolName, types.BondedPoolName, coins); err != nil {
			return nil, err
		}
	case amtFromNotBondedToBonded.LT(amtFromBondedToNotBonded):
		diff := amtFromBondedToNotBonded.Sub(amtFromNotBondedToBonded)
		coins := sdk.NewCoins(sdk.NewCoin(bondDenom, diff))
		if err = k.bk.SendCoinsFromModuleToModule(ctx, types.BondedPoolName, types.NotBondedPoolName, coins); err != nil {
			return nil, err
		}
	}

	if len(updates) > 0 {
		if err = k.SetLastTotalPower(ctx, totalPower); err != nil {
			return nil, err
		}
	}
	if err = k.SetValidatorUpdates(ctx, updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func (k Keeper) bondValidatorRecord(ctx context.Context, validator types.Validator, valAddr sdk.ValAddress) (types.Validator, error) {
	if err := k.DeleteValidatorByPowerIndex(ctx, validator); err != nil {
		return validator, err
	}
	validator = validator.UpdateStatus(types.Bonded)
	if err := k.SetValidator(ctx, validator); err != nil {
		return validator, err
	}
	if err := k.SetValidatorByPowerIndex(ctx, validator); err != nil {
		return validator, err
	}
	if err := k.DeleteValidatorQueue(ctx, validator); err != nil {
		return validator, err
	}
	consAddr, err := validator.GetConsAddr()
	if err != nil {
		return validator, err
	}
	if err := k.Hooks().AfterValidatorBonded(ctx, consAddr, valAddr); err != nil {
		return validator, err
	}
	return validator, nil
}

func (k Keeper) lastValidatorsByAddr(ctx context.Context) (map[string][]byte, error) {
	last := make(map[string][]byte)
	iter, err := k.LastValidatorsIterator(ctx)
	if err != nil {
		return nil, err
	}
	defer iter.Close()

	for ; iter.Valid(); iter.Next() {
		valAddr := types.AddressFromLastValidatorPowerKey(iter.Key())
		valAddrStr, err := k.ValidatorAddressCodec().BytesToString(valAddr)
		if err != nil {
			return nil, err
		}
		bz := make([]byte, len(iter.Value()))
		copy(bz, iter.Value())
		last[valAddrStr] = bz
	}
	return last, nil
}

// Keep fmt imported cleanly if needed for diagnostics.
var _ = fmt.Errorf
