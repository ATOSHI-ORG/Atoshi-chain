package keeper

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

type msgServer struct {
	Keeper
}

func NewMsgServerImpl(k Keeper) types.MsgServer {
	return msgServer{Keeper: k}
}

func (m msgServer) SetValidatorAdmissions(goCtx context.Context, msg *types.MsgSetValidatorAdmissions) (*types.MsgSetValidatorAdmissionsResponse, error) {
	if msg.Authority != m.authority.String() {
		return nil, fmt.Errorf("invalid authority; expected %s, got %s", m.authority.String(), msg.Authority)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)

	for _, operator := range msg.Approve {
		addr, err := sdk.ValAddressFromBech32(operator)
		if err != nil {
			return nil, err
		}
		m.SetAdmission(ctx, addr, ctx.BlockHeight())
	}
	for _, operator := range msg.Revoke {
		addr, err := sdk.ValAddressFromBech32(operator)
		if err != nil {
			return nil, err
		}
		m.RemoveAdmission(ctx, addr)
		validator, err := m.staking.GetValidator(ctx, addr)
		if err == nil && !validator.Jailed {
			consAddr, consErr := validator.GetConsAddr()
			if consErr != nil {
				return nil, consErr
			}
			if err := m.staking.Jail(ctx, consAddr); err != nil {
				return nil, err
			}
		}
	}

	maxValidators, err := m.staking.MaxValidators(ctx)
	if err != nil {
		return nil, err
	}
	if uint32(m.AdmissionCount(ctx)) > maxValidators {
		return nil, fmt.Errorf("admission count exceeds max_validators %d", maxValidators)
	}
	if err := m.requireEffectiveValidator(ctx); err != nil {
		return nil, err
	}
	_ = govtypes.ModuleName
	_ = stakingtypes.ErrNoValidatorFound
	return &types.MsgSetValidatorAdmissionsResponse{}, nil
}

func (m msgServer) requireEffectiveValidator(ctx context.Context) error {
	validators, err := m.staking.GetAllValidators(ctx)
	if err != nil {
		return err
	}
	for _, validator := range validators {
		if validator.Jailed || !validator.IsBonded() {
			continue
		}
		addr, err := sdk.ValAddressFromBech32(validator.GetOperator())
		if err != nil {
			return err
		}
		if m.IsAdmitted(ctx, addr) {
			return nil
		}
	}
	return fmt.Errorf("revocation would leave no effective validator")
}
