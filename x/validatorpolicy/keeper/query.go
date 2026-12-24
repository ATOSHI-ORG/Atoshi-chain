package keeper

import (
	"context"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

type queryServer struct {
	Keeper
}

func NewQueryServerImpl(k Keeper) types.QueryServer {
	return queryServer{Keeper: k}
}

func (q queryServer) Params(ctx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	return &types.QueryParamsResponse{Params: q.GetParams(ctx)}, nil
}

func (q queryServer) Admissions(ctx context.Context, _ *types.QueryAdmissionsRequest) (*types.QueryAdmissionsResponse, error) {
	return &types.QueryAdmissionsResponse{Admissions: q.GetAdmissions(ctx)}, nil
}

func (q queryServer) ValidatorPowers(ctx context.Context, _ *types.QueryValidatorPowersRequest) (*types.QueryValidatorPowersResponse, error) {
	validators, err := q.staking.GetAllValidators(ctx)
	if err != nil {
		return nil, err
	}

	totalSelf := math.ZeroInt()
	selfByOperator := make(map[string]math.Int, len(validators))
	for _, validator := range validators {
		self, err := q.selfBond.SelfBondTokens(ctx, validator)
		if err != nil {
			return nil, err
		}
		selfByOperator[validator.GetOperator()] = self
		addr, err := sdk.ValAddressFromBech32(validator.GetOperator())
		if err != nil {
			return nil, err
		}
		if !validator.Jailed && validator.IsBonded() && q.IsAdmitted(ctx, addr) {
			totalSelf = totalSelf.Add(self)
		}
	}

	out := make([]types.ValidatorPower, 0, len(validators))
	for _, validator := range validators {
		self := selfByOperator[validator.GetOperator()]
		power, err := q.selfBond.SelfBondConsensusPower(ctx, validator)
		if err != nil {
			return nil, err
		}
		addr, err := sdk.ValAddressFromBech32(validator.GetOperator())
		if err != nil {
			return nil, err
		}
		share := math.LegacyZeroDec()
		exceeds := false
		if totalSelf.IsPositive() {
			share = math.LegacyNewDecFromInt(self).QuoInt(totalSelf)
			exceeds = self.MulRaw(5).GT(totalSelf)
		}
		delegated := validator.Tokens.Sub(self)
		if delegated.IsNegative() {
			delegated = math.ZeroInt()
		}
		out = append(out, types.ValidatorPower{
			Operator:             validator.GetOperator(),
			Admitted:             q.IsAdmitted(ctx, addr),
			Status:               validator.GetStatus().String(),
			Jailed:               validator.Jailed,
			SelfStake:            self.String(),
			DelegatedStake:       delegated.String(),
			TotalStake:           validator.Tokens.String(),
			SelfBondPower:        power,
			SelfStakeShare:       share.String(),
			ExceedsTwentyPercent: exceeds,
		})
	}
	return &types.QueryValidatorPowersResponse{Validators: out}, nil
}
