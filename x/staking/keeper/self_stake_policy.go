package keeper

import (
	"context"
	"errors"
	"fmt"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/staking/types"
)

// keySelfStakePolicyEnabled is the shared switch for governance-by-self-stake,
// the 20% self-stake cap, and (once wired) the admission list. It lives next to
// the self-bond consensus flag, outside the SDK staking key range.
//
// The admission-list owner will eventually store this switch. Until that module
// lands, staking holds it so the three features can be tested behind one flag.
// Default is off. There is no governance path to flip it.
var (
	keySelfStakePolicyEnabled = []byte{0xF2}
	selfStakePolicyFlagTrue   = []byte{0x01}
)

// SelfStakeCapNumerator and SelfStakeCapDenominator encode the 20% cap as an
// integer comparison: 4 * S_i' <= O when at least four other active validators
// exist. The constant is not a chain parameter.
const (
	selfStakeCapMultiplier = 4
	selfStakeCapMinOthers  = 4
)

type validatorAdmissionSource struct {
	isEnabled      func(ctx context.Context) bool
	setEnabled     func(ctx context.Context, enabled bool) error
	isAdmitted     func(ctx context.Context, valAddr sdk.ValAddress) (bool, error)
	admissionCount func(ctx context.Context) (int, error)
}

// SetPolicySource wires the admission module's shared switch and admission query.
// The source lives on a pointer so copies of the keeper see the same wiring.
func (k *Keeper) SetPolicySource(
	isEnabled func(ctx context.Context) bool,
	setEnabled func(ctx context.Context, enabled bool) error,
	isAdmitted func(ctx context.Context, valAddr sdk.ValAddress) (bool, error),
	admissionCount func(ctx context.Context) (int, error),
) {
	if k.validatorAdmission == nil {
		k.validatorAdmission = &validatorAdmissionSource{}
	}
	k.validatorAdmission.isEnabled = isEnabled
	k.validatorAdmission.setEnabled = setEnabled
	k.validatorAdmission.isAdmitted = isAdmitted
	k.validatorAdmission.admissionCount = admissionCount
}

// SetValidatorAdmissionChecker wires the admission-list query. A nil checker
// means every validator is admitted.
func (k *Keeper) SetValidatorAdmissionChecker(fn func(ctx context.Context, valAddr sdk.ValAddress) (bool, error)) {
	if k.validatorAdmission == nil {
		k.validatorAdmission = &validatorAdmissionSource{}
	}
	k.validatorAdmission.isAdmitted = fn
}

// IsSelfStakePolicyEnabled reports whether governance voting power, the 20%
// self-stake cap, and admission checks are active. Every call reads the store
// of ctx, so gas does not depend on a process-local cache.
func (k Keeper) IsSelfStakePolicyEnabled(ctx context.Context) bool {
	if k.validatorAdmission != nil && k.validatorAdmission.isEnabled != nil {
		return k.validatorAdmission.isEnabled(ctx)
	}
	if k.storeService == nil {
		return false
	}
	store := k.storeService.OpenKVStore(ctx)
	bz, err := store.Get(keySelfStakePolicyEnabled)
	if err != nil {
		panic(err)
	}
	return len(bz) > 0 && bz[0] == 1
}

// SetSelfStakePolicyEnabled turns the shared policy switch on.
// The admission module rejects turning it off.
func (k Keeper) SetSelfStakePolicyEnabled(ctx context.Context, enabled bool) error {
	if k.validatorAdmission != nil && k.validatorAdmission.setEnabled != nil {
		return k.validatorAdmission.setEnabled(ctx, enabled)
	}
	store := k.storeService.OpenKVStore(ctx)
	if enabled {
		return store.Set(keySelfStakePolicyEnabled, selfStakePolicyFlagTrue)
	}
	return store.Delete(keySelfStakePolicyEnabled)
}

// ValidateAdmissionGenesis enforces the admission invariant at genesis.
func (k Keeper) ValidateAdmissionGenesis(ctx context.Context) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return nil
	}
	if k.validatorAdmission != nil && k.validatorAdmission.admissionCount != nil {
		count, err := k.validatorAdmission.admissionCount(ctx)
		if err != nil {
			return err
		}
		maxValidators, err := k.MaxValidators(ctx)
		if err != nil {
			return err
		}
		if uint32(count) > maxValidators {
			return fmt.Errorf("admission count %d exceeds max_validators %d", count, maxValidators)
		}
	}
	validators, err := k.GetAllValidators(ctx)
	if err != nil {
		return err
	}
	for _, validator := range validators {
		if validator.Jailed {
			continue
		}
		valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
		if err != nil {
			return err
		}
		admitted, err := k.IsValidatorAdmitted(ctx, valAddr)
		if err != nil {
			return err
		}
		if !admitted {
			return fmt.Errorf("unjailed validator %s is not admitted", validator.GetOperator())
		}
	}
	return nil
}

// IsValidatorAdmitted reports whether the admission list allows this validator.
// With no checker wired, every validator is admitted.
func (k Keeper) IsValidatorAdmitted(ctx context.Context, valAddr sdk.ValAddress) (bool, error) {
	if k.validatorAdmission == nil || k.validatorAdmission.isAdmitted == nil {
		return true, nil
	}
	return k.validatorAdmission.isAdmitted(ctx, valAddr)
}

// SelfDelegationShares returns the operator's self-delegation shares.
// Missing delegation is zero shares and a nil error. Any other read error is returned.
func (k Keeper) SelfDelegationShares(ctx context.Context, validator types.Validator) (math.LegacyDec, error) {
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return math.LegacyDec{}, err
	}
	del, err := k.GetDelegation(ctx, sdk.AccAddress(valAddr), valAddr)
	if errors.Is(err, types.ErrNoDelegation) {
		return math.LegacyZeroDec(), nil
	}
	if err != nil {
		return math.LegacyDec{}, err
	}
	return del.Shares, nil
}

// IsEffectiveValidator reports whether a validator currently counts toward
// governance weight and the 20% cap: bonded, not jailed, and admitted.
func (k Keeper) IsEffectiveValidator(ctx context.Context, validator types.Validator) (bool, error) {
	if validator.Jailed || !validator.IsBonded() {
		return false, nil
	}
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return false, err
	}
	return k.IsValidatorAdmitted(ctx, valAddr)
}

// EffectiveSelfStake is one effective validator and its current self-stake.
type EffectiveSelfStake struct {
	Operator string
	Self     math.Int
}

// EffectiveSelfStakes returns every effective validator and its self-stake.
func (k Keeper) EffectiveSelfStakes(ctx context.Context) ([]EffectiveSelfStake, error) {
	validators, err := k.GetAllValidators(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EffectiveSelfStake, 0, len(validators))
	for _, validator := range validators {
		ok, err := k.IsEffectiveValidator(ctx, validator)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		self, err := k.SelfBondTokens(ctx, validator)
		if err != nil {
			return nil, err
		}
		out = append(out, EffectiveSelfStake{Operator: validator.GetOperator(), Self: self})
	}
	return out, nil
}

// CheckSelfStakeCap rejects an increase that would put validator `operator`
// above the 20% self-stake rule. `newSelf` is the self-stake after the increase.
// The check is skipped while the shared policy switch is off.
//
// A jailed validator is still checked: otherwise an operator could jail, add
// self-stake, and unjail. Other jailed or unbonded validators are excluded from
// the comparison set.
func (k Keeper) CheckSelfStakeCap(ctx context.Context, operator string, newSelf math.Int) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return nil
	}
	if newSelf.IsNil() || newSelf.IsNegative() {
		return errorsmod.Wrap(errortypes.ErrInvalidRequest, "self-stake must be non-negative")
	}

	effective, err := k.EffectiveSelfStakes(ctx)
	if err != nil {
		return err
	}

	others := math.ZeroInt()
	maxOther := math.ZeroInt()
	n := 0
	for _, item := range effective {
		if item.Operator == operator {
			continue
		}
		n++
		others = others.Add(item.Self)
		if item.Self.GT(maxOther) {
			maxOther = item.Self
		}
	}

	switch {
	case n == 0:
		return nil
	case n >= selfStakeCapMinOthers:
		if newSelf.MulRaw(selfStakeCapMultiplier).GT(others) {
			return errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"self-stake %s would exceed 20%% of active self-stake (other validators hold %s)",
				newSelf, others)
		}
	default:
		if newSelf.GT(maxOther) {
			return errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"self-stake %s would become the unique maximum while only %d other active validators exist (current maximum %s)",
				newSelf, n, maxOther)
		}
	}
	return nil
}

// CheckSelfStakeIncrease applies the cap when `delegator` is the operator of
// `valAddr` and the operation increases that operator's self-stake to
// current + added.
func (k Keeper) CheckSelfStakeIncrease(ctx context.Context, delegator sdk.AccAddress, valAddr sdk.ValAddress, added math.Int) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return nil
	}
	if !delegator.Equals(sdk.AccAddress(valAddr)) {
		return nil
	}
	if added.IsNil() || !added.IsPositive() {
		return nil
	}

	validator, err := k.GetValidator(ctx, valAddr)
	if err != nil {
		if errors.Is(err, types.ErrNoValidatorFound) {
			return nil
		}
		return err
	}
	current, err := k.SelfBondTokens(ctx, validator)
	if err != nil {
		return err
	}
	// A slashed validator has to get back to its min_self_delegation before it can
	// unjail, and that minimum can never be lowered. EditValidator keeps the
	// minimum at or below the self-stake, so this only restores what was there.
	newSelf := current.Add(added)
	if newSelf.LTE(validator.MinSelfDelegation) {
		return nil
	}
	return k.CheckSelfStakeCap(ctx, validator.GetOperator(), newSelf)
}

// checkMinSelfDelegationBacked rejects a min_self_delegation above the
// validator's own stake. The SDK compares it with the total stake, delegations
// included, and CheckSelfStakeIncrease lets a validator top up to its minimum.
func (k Keeper) checkMinSelfDelegationBacked(ctx context.Context, operator string, minimum math.Int) error {
	if !k.IsSelfStakePolicyEnabled(ctx) {
		return nil
	}
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(operator)
	if err != nil {
		return errorsmod.Wrap(errortypes.ErrInvalidAddress, fmt.Sprintf("invalid validator address. %s", err))
	}
	validator, err := k.GetValidator(ctx, valAddr)
	if err != nil {
		return err
	}
	self, err := k.SelfBondTokens(ctx, validator)
	if err != nil {
		return err
	}
	if minimum.GT(self) {
		return errorsmod.Wrapf(errortypes.ErrInvalidRequest,
			"min_self_delegation %s is above the validator's self-stake %s", minimum, self)
	}
	return nil
}

// LowerUnbackedMinSelfDelegations brings every min_self_delegation down to the
// validator's self-stake, but not below the chain-wide floor. Run once when the
// policy is turned on, for minimums set before EditValidator checked them.
func (k Keeper) LowerUnbackedMinSelfDelegations(ctx sdk.Context) error {
	validators, err := k.GetAllValidators(ctx)
	if err != nil {
		return err
	}
	for _, validator := range validators {
		limit, err := k.SelfBondTokens(ctx, validator)
		if err != nil {
			return err
		}
		if floor := k.minSelfDelegationFloor(ctx); !floor.IsNil() {
			limit = math.MaxInt(limit, floor)
		}
		limit = math.MaxInt(limit, math.OneInt())
		if validator.MinSelfDelegation.LTE(limit) {
			continue
		}
		validator.MinSelfDelegation = limit
		if err := k.SetValidator(ctx, validator); err != nil {
			return err
		}
	}
	return nil
}

// CheckCreateValidatorSelfStake applies the cap to a new validator whose
// initial self-delegation is `self`.
func (k Keeper) CheckCreateValidatorSelfStake(ctx context.Context, operator string, self math.Int) error {
	return k.CheckSelfStakeCap(ctx, operator, self)
}
