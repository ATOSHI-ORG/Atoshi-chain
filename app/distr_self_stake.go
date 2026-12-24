package app

import (
	"context"
	"errors"
	"fmt"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/telemetry"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/distribution"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
)

// distrSelfStakeModule wraps the SDK distribution module so block rewards are
// split by total stake once consensus power is computed from self-stake.
// The original BeginBlocker is not called on that path, otherwise rewards
// would be allocated twice.
type distrSelfStakeModule struct {
	distribution.AppModule
	keeper        distrkeeper.Keeper
	stakingKeeper stakingkeeper.Keeper
}

func newDistrSelfStakeModule(inner distribution.AppModule, k distrkeeper.Keeper, sk stakingkeeper.Keeper) distrSelfStakeModule {
	return distrSelfStakeModule{AppModule: inner, keeper: k, stakingKeeper: sk}
}

func (am distrSelfStakeModule) BeginBlock(ctx context.Context) error {
	c := sdk.UnwrapSDKContext(ctx)
	if !am.stakingKeeper.IsSelfBondPowerEnabled(c) {
		return distribution.BeginBlocker(c, am.keeper)
	}
	return beginBlockByTotalStake(c, am.keeper, am.stakingKeeper)
}

func beginBlockByTotalStake(ctx sdk.Context, k distrkeeper.Keeper, sk stakingkeeper.Keeper) error {
	defer telemetry.ModuleMeasureSince(distrtypes.ModuleName, telemetry.Now(), telemetry.MetricKeyBeginBlocker)

	if ctx.BlockHeight() > 1 {
		votes, totalPower, err := rewardVotesByTotalStake(ctx, sk)
		if err != nil {
			return err
		}
		if totalPower > 0 {
			if err := k.AllocateTokens(ctx, totalPower, votes); err != nil {
				return err
			}
		}
	}

	consAddr := sdk.ConsAddress(ctx.BlockHeader().ProposerAddress)
	return k.SetPreviousProposerConsAddr(ctx, consAddr)
}

// rewardVotesByTotalStake builds a new vote list whose power is
// R_i = floor(T_i / Q). The slice returned by ctx.VoteInfos is not modified,
// so slashing still sees consensus power.
func rewardVotesByTotalStake(ctx sdk.Context, sk stakingkeeper.Keeper) ([]abci.VoteInfo, int64, error) {
	powerReduction := sk.PowerReduction(ctx)
	if !powerReduction.IsPositive() {
		return nil, 0, fmt.Errorf("invalid power reduction %s", powerReduction)
	}

	src := ctx.VoteInfos()
	votes := make([]abci.VoteInfo, 0, len(src))
	var total int64
	for _, vote := range src {
		validator, err := sk.GetValidatorByConsAddr(ctx, vote.Validator.Address)
		if errors.Is(err, stakingtypes.ErrNoValidatorFound) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}

		rewardPower := validator.GetTokens().Quo(powerReduction)
		if !rewardPower.IsPositive() {
			continue
		}
		if !rewardPower.IsInt64() {
			return nil, 0, fmt.Errorf("reward power %s for validator %s overflows int64", rewardPower, validator.GetOperator())
		}
		power := rewardPower.Int64()
		if total > (1<<63-1)-power {
			return nil, 0, fmt.Errorf("total reward power overflows int64")
		}
		total += power

		rewritten := vote
		rewritten.Validator.Power = power
		votes = append(votes, rewritten)
	}
	return votes, total, nil
}
