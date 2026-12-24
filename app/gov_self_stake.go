package app

import (
	"context"
	"errors"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
)

// govSelfStakeKeeper is the staking view handed only to the gov keeper.
// While the shared policy switch is off it forwards every call unchanged.
// While the switch is on, voting power is each effective validator's self-stake:
// the operator votes with weight S_i, and every other delegator has weight 0.
type govSelfStakeKeeper struct {
	stakingkeeper.Keeper
}

func newGovSelfStakeKeeper(sk stakingkeeper.Keeper) govSelfStakeKeeper {
	return govSelfStakeKeeper{Keeper: sk}
}

func (k govSelfStakeKeeper) IterateBondedValidatorsByPower(
	ctx context.Context,
	fn func(index int64, validator stakingtypes.ValidatorI) (stop bool),
) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return k.Keeper.IterateBondedValidatorsByPower(ctx, fn)
	}

	var (
		index int64
		err   error
	)
	walkErr := k.Keeper.IterateBondedValidatorsByPower(ctx, func(_ int64, validator stakingtypes.ValidatorI) bool {
		view, include, viewErr := k.selfStakeView(ctx, validator)
		if viewErr != nil {
			err = viewErr
			return true
		}
		if !include {
			return false
		}
		if fn(index, view) {
			return true
		}
		index++
		return false
	})
	if err != nil {
		return err
	}
	return walkErr
}

func (k govSelfStakeKeeper) IterateDelegations(
	ctx context.Context,
	delegator sdk.AccAddress,
	fn func(index int64, delegation stakingtypes.DelegationI) (stop bool),
) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return k.Keeper.IterateDelegations(ctx, delegator, fn)
	}

	valAddr := sdk.ValAddress(delegator)
	validator, err := k.GetValidator(ctx, valAddr)
	if errors.Is(err, stakingtypes.ErrNoValidatorFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, include, err := k.selfStakeView(ctx, validator)
	if err != nil {
		return err
	}
	if !include {
		return nil
	}

	del, err := k.GetDelegation(ctx, delegator, valAddr)
	if err != nil {
		return err
	}
	fn(0, del)
	return nil
}

func (k govSelfStakeKeeper) TotalBondedTokens(ctx context.Context) (math.Int, error) {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return k.Keeper.TotalBondedTokens(ctx)
	}

	effective, err := k.EffectiveSelfStakes(ctx)
	if err != nil {
		return math.ZeroInt(), err
	}
	total := math.ZeroInt()
	for _, item := range effective {
		if item.Self.IsPositive() {
			total = total.Add(item.Self)
		}
	}
	return total, nil
}

func (k govSelfStakeKeeper) selfStakeView(ctx context.Context, validator stakingtypes.ValidatorI) (stakingtypes.Validator, bool, error) {
	val, ok := validator.(stakingtypes.Validator)
	if !ok {
		return stakingtypes.Validator{}, false, stakingtypes.ErrNoValidatorFound
	}

	effective, err := k.IsEffectiveValidator(ctx, val)
	if err != nil {
		return stakingtypes.Validator{}, false, err
	}
	if !effective {
		return stakingtypes.Validator{}, false, nil
	}

	self, err := k.SelfBondTokens(ctx, val)
	if err != nil {
		return stakingtypes.Validator{}, false, err
	}
	if !self.IsPositive() {
		return stakingtypes.Validator{}, false, nil
	}
	shares, err := k.SelfDelegationShares(ctx, val)
	if err != nil {
		return stakingtypes.Validator{}, false, err
	}
	if !shares.IsPositive() {
		return stakingtypes.Validator{}, false, nil
	}

	// Copy so the store record is unchanged. Tally computes
	// shares * BondedTokens / DelegatorShares, so the operator's self-shares
	// recover exactly S_i.
	view := val
	view.Tokens = self
	view.DelegatorShares = shares
	return view, true, nil
}
