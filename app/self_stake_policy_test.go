package app_test

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	inflationtypes "github.com/atoshi-chain/atoshi/v20/x/inflation/v1/types"
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
)

func atos(n int64) math.Int { return math.NewIntWithDecimal(n, 18) }

func disableSelfStakeFloor(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	ctx := nw.GetContext()
	tp := nw.App.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, nw.App.TokenomicsKeeper.SetParams(ctx, tp))
}

func createVal(t *testing.T, nw *network.UnitTestNetwork, acc sdk.AccAddress, self math.Int) sdk.ValAddress {
	t.Helper()
	valAddr := sdk.ValAddress(acc)
	msg, err := stakingtypes.NewMsgCreateValidator(
		valAddr.String(),
		ed25519.GenPrivKey().PubKey(),
		sdk.NewCoin(nw.GetBaseDenom(), self),
		stakingtypes.Description{Moniker: "val"},
		stakingtypes.NewCommissionRates(
			math.LegacyNewDecWithPrec(10, 2),
			math.LegacyNewDecWithPrec(20, 2),
			math.LegacyNewDecWithPrec(1, 2),
		),
		math.OneInt(),
	)
	require.NoError(t, err)
	_, err = stakingkeeper.NewMsgServerImpl(&nw.App.StakingKeeper).CreateValidator(nw.GetContext(), msg)
	require.NoError(t, err)
	return valAddr
}

func TestGovSelfStake_DelegatorVoteHasZeroWeight(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	dapp := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	require.NoError(t, nw.FundAccount(kr.GetAccAddr(0), sdk.NewCoins(sdk.NewCoin(denom, atos(1_000)))))
	require.NoError(t, nw.FundAccount(kr.GetAccAddr(1), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	valAddr := createVal(t, nw, kr.GetAccAddr(0), atos(100))
	_, err := stakingkeeper.NewMsgServerImpl(&dapp.StakingKeeper).Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(1).String(),
		ValidatorAddress: valAddr.String(),
		Amount:           sdk.NewCoin(denom, atos(9_000)),
	})
	require.NoError(t, err)
	_, err = dapp.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	vals, err := dapp.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range vals {
		addr, err := sdk.ValAddressFromBech32(v.OperatorAddress)
		require.NoError(t, err)
		dapp.ValidatorPolicyKeeper.SetAdmission(ctx, addr, ctx.BlockHeight())
	}
	require.NoError(t, dapp.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))

	proposal := votingProposal(t, dapp, ctx, kr.GetAccAddr(2))
	require.NoError(t, dapp.GovKeeper.AddVote(ctx, proposal.Id, kr.GetAccAddr(1), govv1.NewNonSplitVoteOption(govv1.OptionYes), ""))
	_, _, tally, err := dapp.GovKeeper.Tally(ctx, proposal)
	require.NoError(t, err)
	require.Equal(t, "0", tally.YesCount)

	proposal = votingProposal(t, dapp, ctx, kr.GetAccAddr(2))
	require.NoError(t, dapp.GovKeeper.AddVote(ctx, proposal.Id, sdk.AccAddress(valAddr), govv1.NewNonSplitVoteOption(govv1.OptionYes), ""))
	_, _, tally, err = dapp.GovKeeper.Tally(ctx, proposal)
	require.NoError(t, err)
	require.Equal(t, atos(100).String(), tally.YesCount)

	realBonded, err := dapp.StakingKeeper.TotalBondedTokens(ctx)
	require.NoError(t, err)
	require.True(t, realBonded.GT(atos(100)))
}

func TestRewardByTotalStake_SplitsByTokensNotSelfStake(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	dapp := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	for i := 0; i < 3; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(20_000)))))
	}
	valA := createVal(t, nw, kr.GetAccAddr(0), atos(100))
	valB := createVal(t, nw, kr.GetAccAddr(1), atos(100))
	_, err := stakingkeeper.NewMsgServerImpl(&dapp.StakingKeeper).Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(2).String(),
		ValidatorAddress: valB.String(),
		Amount:           sdk.NewCoin(denom, atos(900)),
	})
	require.NoError(t, err)

	vals, err := dapp.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range vals {
		if v.OperatorAddress != valA.String() && v.OperatorAddress != valB.String() {
			cons, err := v.GetConsAddr()
			require.NoError(t, err)
			require.NoError(t, dapp.StakingKeeper.Jail(ctx, cons))
		}
	}
	sp, err := dapp.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	sp.MaxValidators = 2
	require.NoError(t, dapp.StakingKeeper.SetParams(ctx, sp))
	require.NoError(t, dapp.StakingKeeper.SetSelfBondPowerEnabled(ctx, true))
	_, err = dapp.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)

	va, err := dapp.StakingKeeper.GetValidator(ctx, valA)
	require.NoError(t, err)
	vb, err := dapp.StakingKeeper.GetValidator(ctx, valB)
	require.NoError(t, err)
	require.True(t, va.IsBonded())
	require.True(t, vb.IsBonded())

	consA, err := va.GetConsAddr()
	require.NoError(t, err)
	consB, err := vb.GetConsAddr()
	require.NoError(t, err)

	fee := sdk.NewCoins(sdk.NewCoin(denom, atos(1_100)))
	require.NoError(t, dapp.BankKeeper.MintCoins(ctx, inflationtypes.ModuleName, fee))
	require.NoError(t, dapp.BankKeeper.SendCoinsFromModuleToModule(ctx, inflationtypes.ModuleName, authtypes.FeeCollectorName, fee))

	original := []abci.VoteInfo{
		{Validator: abci.Validator{Address: consA, Power: 100}},
		{Validator: abci.Validator{Address: consB, Power: 100}},
	}
	ctx = ctx.WithBlockHeight(2).WithVoteInfos(original)
	_, err = dapp.BeginBlocker(ctx)
	require.NoError(t, err)

	require.Equal(t, int64(100), original[0].Validator.Power)
	require.Equal(t, int64(100), original[1].Validator.Power)

	rewardsA, err := dapp.DistrKeeper.GetValidatorOutstandingRewardsCoins(ctx, valA)
	require.NoError(t, err)
	rewardsB, err := dapp.DistrKeeper.GetValidatorOutstandingRewardsCoins(ctx, valB)
	require.NoError(t, err)
	require.True(t, rewardsA.AmountOf(denom).IsPositive())
	ratio := rewardsB.AmountOf(denom).Quo(rewardsA.AmountOf(denom))
	require.True(t, ratio.GT(math.LegacyNewDec(9)) && ratio.LT(math.LegacyNewDec(11)), "reward ratio %s", ratio)
}

func votingProposal(t *testing.T, dapp *app.Atoshi, ctx sdk.Context, proposer sdk.AccAddress) govv1.Proposal {
	t.Helper()
	id, err := dapp.GovKeeper.ProposalID.Next(ctx)
	require.NoError(t, err)
	period := 3 * time.Hour
	proposal, err := govv1.NewProposal(nil, id, ctx.BlockTime(), ctx.BlockTime().Add(period), "test", "test", "test", proposer, false)
	require.NoError(t, err)
	proposal.Status = govv1.StatusVotingPeriod
	end := ctx.BlockTime().Add(period)
	proposal.VotingEndTime = &end
	require.NoError(t, dapp.GovKeeper.SetProposal(ctx, proposal))
	return proposal
}
