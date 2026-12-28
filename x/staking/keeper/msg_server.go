// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)

package keeper

import (
	"context"
	"fmt"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	sdkstakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/cosmos/cosmos-sdk/x/staking/types"

	vestingtypes "github.com/atoshi-chain/atoshi/v20/x/vesting/types"
)

// msgServer is a wrapper around the Cosmos SDK message server.
type msgServer struct {
	types.MsgServer
	*Keeper
}

var _ types.MsgServer = msgServer{}

// NewMsgServerImpl returns an implementation of the staking MsgServer interface
// for the provided Keeper.
func NewMsgServerImpl(keeper *Keeper) types.MsgServer {
	baseMsgServer := sdkstakingkeeper.NewMsgServerImpl(keeper.Keeper)
	return &msgServer{baseMsgServer, keeper}
}

// Delegate defines a method for performing a delegation of coins from a delegator to a validator.
// The method performs some checks if the sender of the tx is a clawback vesting account and then
// relay the message to the Cosmos SDK staking method.
func (k msgServer) Delegate(goCtx context.Context, msg *types.MsgDelegate) (*types.MsgDelegateResponse, error) {
	if err := k.validateDelegationAmountNotUnvested(goCtx, msg.DelegatorAddress, msg.Amount.Amount); err != nil {
		return nil, err
	}

	if err := k.requireAdmittedValidator(goCtx, msg.ValidatorAddress); err != nil {
		return nil, err
	}

	if err := k.checkDelegateSelfStakeCap(goCtx, msg); err != nil {
		return nil, err
	}

	return k.MsgServer.Delegate(goCtx, msg)
}

// CreateValidator defines a method to create a validator. The method performs some checks if the
// sender of the tx is a clawback vesting account and then relay the message to the Cosmos SDK staking
// method.
func (k msgServer) CreateValidator(goCtx context.Context, msg *types.MsgCreateValidator) (*types.MsgCreateValidatorResponse, error) {
	bz, err := k.ValidatorAddressCodec().StringToBytes(msg.ValidatorAddress)
	if err != nil {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidAddress, fmt.Sprintf("invalid validator address. %s", err))
	}

	if err := k.validateDelegationAmountNotUnvested(goCtx, sdk.AccAddress(bz).String(), msg.Value.Amount); err != nil {
		return nil, err
	}

	// The chain-wide self-stake floor. The AnteHandler checks it too, to keep
	// doomed txs out of the mempool, but only Cosmos txs pass through that
	// decorator: the staking precompile reached this msg server directly from
	// an EVM tx, so a validator could be created with 1 wei of self-stake.
	if floor := k.minSelfDelegationFloor(sdk.UnwrapSDKContext(goCtx)); !floor.IsNil() && floor.IsPositive() {
		if msg.MinSelfDelegation.IsNil() || msg.MinSelfDelegation.LT(floor) {
			return nil, errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"validator min_self_delegation must be at least %s, got %s", floor, msg.MinSelfDelegation)
		}
		if msg.Value.Amount.LT(floor) {
			return nil, errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"validator must self-delegate at least %s, got %s", floor, msg.Value.Amount)
		}
	}

	// max_rate is writable exactly once, here. MsgEditValidator carries no such
	// field and UpdateValidatorCommission assigns only Rate and UpdateTime, so
	// whatever is declared now is permanent for the life of the validator. This
	// is the only opportunity to bound it.
	//
	// Only max_rate is checked. The SDK's own Commission.Validate already
	// refuses a rate above max_rate (ErrCommissionGTMaxRate), so bounding the
	// ceiling bounds the rate with it.
	if err := k.checkCommissionCeiling(
		sdk.UnwrapSDKContext(goCtx), msg.Commission.MaxRate, "commission max_rate",
	); err != nil {
		return nil, err
	}

	if err := k.requireAdmittedValidator(goCtx, msg.ValidatorAddress); err != nil {
		return nil, err
	}

	if err := k.CheckCreateValidatorSelfStake(sdk.UnwrapSDKContext(goCtx), msg.ValidatorAddress, msg.Value.Amount); err != nil {
		return nil, err
	}

	return k.MsgServer.CreateValidator(goCtx, msg)
}

// EditValidator refuses to lower min_self_delegation below the chain-wide
// floor and to raise the commission above the chain-wide ceiling, then relays
// to the Cosmos SDK. See CreateValidator for why this is enforced here and not
// only in the AnteHandler.
//
// The ceiling is what holds the seven validators created with max_rate 100%.
// Nothing can lower that field, so the rate they can reach is bounded instead.
func (k msgServer) EditValidator(goCtx context.Context, msg *types.MsgEditValidator) (*types.MsgEditValidatorResponse, error) {
	if msg.MinSelfDelegation != nil {
		if floor := k.minSelfDelegationFloor(sdk.UnwrapSDKContext(goCtx)); !floor.IsNil() && floor.IsPositive() && msg.MinSelfDelegation.LT(floor) {
			return nil, errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"validator min_self_delegation must be at least %s, got %s", floor, *msg.MinSelfDelegation)
		}
		if err := k.checkMinSelfDelegationBacked(goCtx, msg.ValidatorAddress, *msg.MinSelfDelegation); err != nil {
			return nil, err
		}
	}
	if msg.CommissionRate != nil {
		if err := k.checkCommissionIncrease(sdk.UnwrapSDKContext(goCtx), msg.ValidatorAddress, *msg.CommissionRate); err != nil {
			return nil, err
		}
	}
	return k.MsgServer.EditValidator(goCtx, msg)
}

// checkCommissionCeiling refuses a rate above the chain-wide ceiling.
//
// A non-positive ceiling disables the check, which covers both an unset
// parameter and a chain whose keeper has no tokenomics source wired.
func (k msgServer) checkCommissionCeiling(ctx sdk.Context, rate math.LegacyDec, what string) error {
	ceiling := k.MaxCommissionRate(ctx)
	if !ceiling.IsPositive() {
		return nil
	}
	if rate.IsNil() {
		return nil
	}
	if rate.GT(ceiling) {
		return errorsmod.Wrapf(errortypes.ErrInvalidRequest,
			"%s %s exceeds the chain maximum commission rate of %s", what, rate, ceiling)
	}
	return nil
}

// checkCommissionIncrease refuses raising a commission above the ceiling, while
// always allowing a decrease.
//
// The exemption is not a loophole, it is the only way the ceiling stays
// enforceable. Governance can lower max_commission_rate below a validator's
// current rate -- and the validator complying with that is a decrease from above
// the ceiling, which an unconditional check would refuse. The result would be a
// validator permanently unable to obey the rule it is being held to.
//
// A rate that cannot be compared against the validator's current one is treated
// as an increase: if the validator cannot be read, the SDK is about to reject
// the message anyway, and the strict reading is the safe one.
func (k msgServer) checkCommissionIncrease(ctx sdk.Context, valAddr string, newRate math.LegacyDec) error {
	ceiling := k.MaxCommissionRate(ctx)
	if !ceiling.IsPositive() || newRate.IsNil() || newRate.LTE(ceiling) {
		return nil
	}

	bz, err := k.ValidatorAddressCodec().StringToBytes(valAddr)
	if err == nil {
		if validator, vErr := k.GetValidator(ctx, bz); vErr == nil &&
			!validator.Commission.Rate.IsNil() &&
			newRate.LT(validator.Commission.Rate) {
			// Moving towards the ceiling from above it. Allowed.
			return nil
		}
	}

	return errorsmod.Wrapf(errortypes.ErrInvalidRequest,
		"commission rate %s exceeds the chain maximum commission rate of %s; "+
			"lowering a rate is always permitted, raising it above the maximum is not",
		newRate, ceiling)
}

// Undelegate relays to the Cosmos SDK, then reports the unbonding.
func (k msgServer) Undelegate(goCtx context.Context, msg *types.MsgUndelegate) (*types.MsgUndelegateResponse, error) {
	res, err := k.MsgServer.Undelegate(goCtx, msg)
	if err != nil {
		return nil, err
	}
	return res, k.notifyUnbonding(sdk.UnwrapSDKContext(goCtx), msg.DelegatorAddress)
}

// BeginRedelegate applies the self-stake cap when the delegator is the
// destination validator's operator, then relays to the SDK.
func (k msgServer) BeginRedelegate(goCtx context.Context, msg *types.MsgBeginRedelegate) (*types.MsgBeginRedelegateResponse, error) {
	if err := k.requireAdmittedValidator(goCtx, msg.ValidatorDstAddress); err != nil {
		return nil, err
	}
	if err := k.checkSelfStakeIncrease(goCtx, msg.DelegatorAddress, msg.ValidatorDstAddress, msg.Amount.Amount); err != nil {
		return nil, err
	}
	return k.MsgServer.BeginRedelegate(goCtx, msg)
}

// CancelUnbondingDelegation rejects unadmitted validators and applies the
// self-stake cap when the delegator is the validator's operator, then relays
// to the SDK and reports the unbonding.
func (k msgServer) CancelUnbondingDelegation(goCtx context.Context, msg *types.MsgCancelUnbondingDelegation) (*types.MsgCancelUnbondingDelegationResponse, error) {
	if err := k.requireAdmittedValidator(goCtx, msg.ValidatorAddress); err != nil {
		return nil, err
	}
	if err := k.checkSelfStakeIncrease(goCtx, msg.DelegatorAddress, msg.ValidatorAddress, msg.Amount.Amount); err != nil {
		return nil, err
	}
	res, err := k.MsgServer.CancelUnbondingDelegation(goCtx, msg)
	if err != nil {
		return nil, err
	}
	return res, k.notifyUnbonding(sdk.UnwrapSDKContext(goCtx), msg.DelegatorAddress)
}

// UpdateParams rejects lowering max_validators below the admission count while
// the shared policy switch is on.
func (k msgServer) UpdateParams(goCtx context.Context, msg *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if k.IsSelfStakePolicyEnabled(goCtx) && k.validatorAdmission != nil && k.validatorAdmission.admissionCount != nil {
		count, err := k.validatorAdmission.admissionCount(goCtx)
		if err != nil {
			return nil, err
		}
		if msg.Params.MaxValidators < uint32(count) {
			return nil, errorsmod.Wrapf(errortypes.ErrInvalidRequest,
				"max_validators %d is below admission count %d", msg.Params.MaxValidators, count)
		}
	}
	return k.MsgServer.UpdateParams(goCtx, msg)
}

func (k msgServer) requireAdmittedValidator(goCtx context.Context, validatorAddr string) error {
	if !k.IsSelfStakePolicyEnabled(goCtx) {
		return nil
	}
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validatorAddr)
	if err != nil {
		return errorsmod.Wrap(errortypes.ErrInvalidAddress, fmt.Sprintf("invalid validator address. %s", err))
	}
	admitted, err := k.IsValidatorAdmitted(goCtx, valAddr)
	if err != nil {
		return err
	}
	if !admitted {
		return errorsmod.Wrapf(errortypes.ErrUnauthorized, "validator %s is not admitted", validatorAddr)
	}
	return nil
}

func (k msgServer) checkDelegateSelfStakeCap(goCtx context.Context, msg *types.MsgDelegate) error {
	return k.checkSelfStakeIncrease(goCtx, msg.DelegatorAddress, msg.ValidatorAddress, msg.Amount.Amount)
}

func (k msgServer) checkSelfStakeIncrease(goCtx context.Context, delegatorAddr, validatorAddr string, amount math.Int) error {
	if !k.IsSelfStakePolicyEnabled(goCtx) {
		return nil
	}
	delegator, err := sdk.AccAddressFromBech32(delegatorAddr)
	if err != nil {
		return errorsmod.Wrap(errortypes.ErrInvalidAddress, fmt.Sprintf("invalid delegator address. %s", err))
	}
	valAddr, err := k.ValidatorAddressCodec().StringToBytes(validatorAddr)
	if err != nil {
		return errorsmod.Wrap(errortypes.ErrInvalidAddress, fmt.Sprintf("invalid validator address. %s", err))
	}
	return k.CheckSelfStakeIncrease(goCtx, delegator, valAddr, amount)
}

// validateDelegationAmountNotUnvested checks if the delegator is a clawback vesting account.
// In such case, checks that the provided delegation amount is available according
// to the current vesting schedule (unvested coins cannot be delegated).
func (k msgServer) validateDelegationAmountNotUnvested(goCtx context.Context, delegatorAddress string, amount math.Int) error {
	ctx := sdk.UnwrapSDKContext(goCtx)
	addr, err := sdk.AccAddressFromBech32(delegatorAddress)
	if err != nil {
		return err
	}

	acc := k.ak.GetAccount(ctx, addr)
	if acc == nil {
		return errorsmod.Wrap(
			errortypes.ErrUnknownAddress,
			fmt.Sprintf("account %s does not exist", addr),
		)
	}
	// check if delegator address is a clawback vesting account. If not, no check
	// is required.
	clawbackAccount, isClawback := acc.(*vestingtypes.ClawbackVestingAccount)
	if !isClawback {
		return nil
	}

	// vesting account can only delegate
	// if enough free balance (coins not in vesting schedule)
	// plus the vested coins (locked/unlocked)
	bondDenom, err := k.BondDenom(ctx)
	if err != nil {
		return err
	}
	// GetBalance returns entire account balance
	// balance = free coins + all coins in vesting schedule
	balance := k.bk.GetBalance(ctx, addr, bondDenom)
	unvestedOnly := clawbackAccount.GetVestingCoins(ctx.BlockTime())
	// delegatable coins are going to be all the free coins + vested coins
	// Can only delegate bondable coins
	unvestedBondableAmt := unvestedOnly.AmountOf(bondDenom)
	// A ClawbackVestingAccount can delegate coins from the vesting schedule
	// when having vested locked coins or unlocked vested coins.
	// It CANNOT delegate unvested coins
	delegatableAmt := balance.Amount.Sub(unvestedBondableAmt)
	if delegatableAmt.IsNegative() {
		delegatableAmt = math.ZeroInt()
	}

	if delegatableAmt.LT(amount) {
		return errorsmod.Wrapf(
			vestingtypes.ErrInsufficientVestedCoins,
			"cannot delegate unvested coins. coins available for delegation < delegation amount (%s < %s)",
			delegatableAmt, amount,
		)
	}
	return nil
}
