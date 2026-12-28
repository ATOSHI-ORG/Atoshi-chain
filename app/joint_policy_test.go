package app_test

import (
	"encoding/base64"
	"encoding/json"
	"math/big"
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtencoding "github.com/cometbft/cometbft/crypto/encoding"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	simutils "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/atoshi-chain/atoshi/v20/app"
	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v22_0_0"
	stakingprecompile "github.com/atoshi-chain/atoshi/v20/precompiles/staking"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/factory"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/grpc"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func TestJoint_UnadmittedPathsRejected(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	disableFloor(t, nw)
	fund(t, nw, kr, 3, 1_000)
	upgradeWithCurrentValidators(t, nw)

	outsider := kr.GetKey(1)
	_, err := stakingkeeper.NewMsgServerImpl(&app.StakingKeeper).CreateValidator(ctx, newCreateValidatorMsg(t, outsider.AccAddr, nw.GetBaseDenom(), atosAmt(100)))
	require.Error(t, err)

	_, err = stakingkeeper.NewMsgServerImpl(&app.StakingKeeper).Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: outsider.AccAddr.String(),
		ValidatorAddress: sdk.ValAddress(outsider.AccAddr).String(),
		Amount:           sdk.NewCoin(nw.GetBaseDenom(), atosAmt(10)),
	})
	require.Error(t, err)

	vals, err := app.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, vals)
	_, err = stakingkeeper.NewMsgServerImpl(&app.StakingKeeper).BeginRedelegate(ctx, &stakingtypes.MsgBeginRedelegate{
		DelegatorAddress:    outsider.AccAddr.String(),
		ValidatorSrcAddress: vals[0].OperatorAddress,
		ValidatorDstAddress: sdk.ValAddress(outsider.AccAddr).String(),
		Amount:              sdk.NewCoin(nw.GetBaseDenom(), atosAmt(1)),
	})
	require.Error(t, err)

	createMsg := newCreateValidatorMsg(t, outsider.AccAddr, nw.GetBaseDenom(), atosAmt(100))
	authorization := authz.NewGenericAuthorization(sdk.MsgTypeURL(createMsg))
	require.NoError(t, app.AuthzKeeper.SaveGrant(ctx, kr.GetAccAddr(2), outsider.AccAddr, authorization, nil))
	exec := authz.NewMsgExec(kr.GetAccAddr(2), []sdk.Msg{createMsg})
	_, err = app.AuthzKeeper.Exec(ctx, &exec)
	require.Error(t, err)

	handler := grpc.NewIntegrationHandler(nw)
	txFactory := factory.New(nw, handler)
	abi, err := stakingprecompile.LoadABI()
	require.NoError(t, err)
	to := common.HexToAddress(evmtypes.StakingPrecompileAddress)
	pub := base64.StdEncoding.EncodeToString(ed25519.GenPrivKey().PubKey().Bytes())
	_, err = txFactory.ExecuteContractCall(outsider.Priv, evmtypes.EvmTxArgs{To: &to}, factory.CallArgs{
		ContractABI: abi,
		MethodName:  stakingprecompile.CreateValidatorMethod,
		Args: []interface{}{
			stakingprecompile.Description{Moniker: "outsider"},
			stakingprecompile.Commission{
				Rate:          big.NewInt(1e16),
				MaxRate:       big.NewInt(2e17),
				MaxChangeRate: big.NewInt(1e16),
			},
			big.NewInt(1),
			common.BytesToAddress(outsider.AccAddr.Bytes()),
			pub,
			big.NewInt(1e18),
		},
	})
	require.Error(t, err)
}

func TestJoint_DelegatorYesVoteCannotPassAdmissionProposal(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	dapp := nw.App
	disableFloor(t, nw)
	fund(t, nw, kr, 3, 10_000)

	valAddr := createJointValidator(t, nw, kr.GetAccAddr(0), atosAmt(100))
	_, err := stakingkeeper.NewMsgServerImpl(&dapp.StakingKeeper).Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(1).String(),
		ValidatorAddress: valAddr.String(),
		Amount:           sdk.NewCoin(nw.GetBaseDenom(), atosAmt(9_000)),
	})
	require.NoError(t, err)
	_, err = dapp.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	upgradeWithCurrentValidators(t, nw)

	bonded, err := dapp.StakingKeeper.TotalBondedTokens(ctx)
	require.NoError(t, err)
	userDel, err := dapp.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(1), valAddr)
	require.NoError(t, err)
	val, err := dapp.StakingKeeper.GetValidator(ctx, valAddr)
	require.NoError(t, err)
	userTokens := val.TokensFromShares(userDel.Shares).TruncateInt()
	require.True(t, userTokens.MulRaw(10).GTE(bonded.MulRaw(7)), "delegator stake %s should be at least 70%% of %s", userTokens, bonded)

	proposal := jointVotingProposal(t, dapp, ctx, kr.GetAccAddr(2))
	require.NoError(t, dapp.GovKeeper.AddVote(ctx, proposal.Id, kr.GetAccAddr(1), govv1.NewNonSplitVoteOption(govv1.OptionYes), ""))
	passes, _, tally, err := dapp.GovKeeper.Tally(ctx, proposal)
	require.NoError(t, err)
	require.False(t, passes)
	require.Equal(t, "0", tally.YesCount)
}

func TestJoint_ExportImportAndFirstBlock(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	disableFloor(t, nw)
	fund(t, nw, kr, 1, 10)
	createJointValidator(t, nw, kr.GetAccAddr(0), atosAmt(2))
	upgradeWithCurrentValidators(t, nw)
	ctx := nw.GetContext()
	updates, err := nw.App.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, updates)
	if writer, ok := ctx.MultiStore().(interface{ Write() }); ok {
		writer.Write()
	}
	require.True(t, nw.App.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))

	for _, zeroHeight := range []bool{false, true} {
		exported, err := nw.App.ExportAppStateAndValidators(zeroHeight, nil, nil)
		require.NoError(t, err)
		require.NotEmpty(t, exported.Validators)

		restarted := app.NewAtoshi(
			log.NewNopLogger(), dbm.NewMemDB(), nil, true, map[int64]bool{},
			app.DefaultNodeHome, 0, simutils.NewAppOptionsWithFlagHome(app.DefaultNodeHome), app.AtoshiAppOptions,
			baseapp.SetChainID(nw.GetContext().ChainID()),
		)
		updates := make([]abci.ValidatorUpdate, len(exported.Validators))
		for i, v := range exported.Validators {
			pk, err := cmtencoding.PubKeyToProto(v.PubKey)
			require.NoError(t, err)
			updates[i] = abci.ValidatorUpdate{PubKey: pk, Power: v.Power}
		}
		_, err = restarted.InitChain(&abci.RequestInitChain{
			ChainId:         nw.GetContext().ChainID(),
			Validators:      updates,
			ConsensusParams: &exported.ConsensusParams,
			AppStateBytes:   exported.AppState,
			InitialHeight:   1,
		})
		require.NoError(t, err, "zeroHeight=%v", zeroHeight)
		_, err = restarted.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1})
		require.NoError(t, err, "zeroHeight=%v", zeroHeight)
		_, err = restarted.Commit()
		require.NoError(t, err, "zeroHeight=%v", zeroHeight)
		require.True(t, restarted.ValidatorPolicyKeeper.IsAdmissionEnabled(restarted.NewContextLegacy(true, cmtproto.Header{Height: 2})))
	}
}

func TestJoint_UpgradeBlockPublishesSelfBondPower(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	disableFloor(t, nw)
	fund(t, nw, kr, 3, 10_000)

	vals, err := nw.App.StakingKeeper.GetAllValidators(nw.GetContext())
	require.NoError(t, err)
	require.NotEmpty(t, vals)
	bonded := vals[0]

	_, err = stakingkeeper.NewMsgServerImpl(&nw.App.StakingKeeper).Delegate(nw.GetContext(), &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(1).String(),
		ValidatorAddress: bonded.OperatorAddress,
		Amount:           sdk.NewCoin(nw.GetBaseDenom(), atosAmt(100)),
	})
	require.NoError(t, err)

	outsider := createJointValidator(t, nw, kr.GetAccAddr(2), atosAmt(100))
	ctx := nw.GetContext()
	_, err = nw.App.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	outsiderPower, err := nw.App.StakingKeeper.GetLastValidatorPower(ctx, outsider)
	require.NoError(t, err)
	require.Positive(t, outsiderPower, "the outsider must be active before the upgrade")
	bondedAddr, err := sdk.ValAddressFromBech32(bonded.OperatorAddress)
	require.NoError(t, err)
	validator, err := nw.App.StakingKeeper.GetValidator(ctx, bondedAddr)
	require.NoError(t, err)
	selfPower, err := nw.App.StakingKeeper.SelfBondConsensusPower(ctx, validator)
	require.NoError(t, err)
	totalPower := sdk.TokensToConsensusPower(validator.Tokens, nw.App.StakingKeeper.PowerReduction(ctx))
	require.Greater(t, totalPower, selfPower)

	upgradeWithCurrentValidatorsExcept(t, nw, outsider)
	ctx = nw.GetContext()
	updates, err := nw.App.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, updates)

	validator, err = nw.App.StakingKeeper.GetValidator(ctx, bondedAddr)
	require.NoError(t, err)
	selfPower, err = nw.App.StakingKeeper.SelfBondConsensusPower(ctx, validator)
	require.NoError(t, err)

	foundSelfBond := false
	foundRemoval := false
	for _, update := range updates {
		if update.Power == selfPower {
			foundSelfBond = true
		}
		if update.Power == 0 {
			foundRemoval = true
		}
		require.NotEqual(t, totalPower, update.Power)
	}
	require.True(t, foundSelfBond)
	require.True(t, foundRemoval)

	lastPower, err := nw.App.StakingKeeper.GetLastValidatorPower(ctx, bondedAddr)
	require.NoError(t, err)
	require.Equal(t, selfPower, lastPower)
}

func upgradeWithCurrentValidatorsExcept(t *testing.T, nw *network.UnitTestNetwork, excluded sdk.ValAddress) {
	t.Helper()
	ctx := nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	operators := make([]string, 0, len(vals))
	for _, v := range vals {
		if v.OperatorAddress != excluded.String() {
			operators = append(operators, v.OperatorAddress)
		}
	}
	selfBondAll(t, nw.App, ctx, nw.GetBaseDenom())
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)
	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, nw.App.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.NoError(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, plan))
}

func TestJoint_JailedListedValidatorDoesNotAbortUpgrade(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, vals)
	cons, err := vals[0].GetConsAddr()
	require.NoError(t, err)
	require.NoError(t, nw.App.StakingKeeper.Jail(ctx, cons))

	upgradeWithCurrentValidators(t, nw)
	require.True(t, nw.App.ValidatorPolicyKeeper.IsAdmissionEnabled(nw.GetContext()))
	afterAddr, err := sdk.ValAddressFromBech32(vals[0].OperatorAddress)
	require.NoError(t, err)
	after, err := nw.App.StakingKeeper.GetValidator(nw.GetContext(), afterAddr)
	require.NoError(t, err)
	require.True(t, after.Jailed)
}

func TestJoint_UpgradeAbortsOnMissingValidatorAndOversizedList(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()

	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), []string{sdk.ValAddress(kr.GetAccAddr(0)).String()})
	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, nw.App.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.Error(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, plan))
	require.False(t, nw.App.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))

	nw = network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx = nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	operators := make([]string, 0, 28)
	for _, v := range vals {
		operators = append(operators, v.OperatorAddress)
	}
	for len(operators) < 28 {
		operators = append(operators, sdk.ValAddress(ed25519.GenPrivKey().PubKey().Address()).String())
	}
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)
	plan = upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, nw.App.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.Error(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, plan))
}

func upgradeWithCurrentValidators(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	ctx := nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	operators := make([]string, 0, len(vals))
	for _, v := range vals {
		operators = append(operators, v.OperatorAddress)
	}
	selfBondAll(t, nw.App, ctx, nw.GetBaseDenom())
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)
	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, nw.App.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.NoError(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, plan))
}

func disableFloor(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	ctx := nw.GetContext()
	tp := nw.App.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, nw.App.TokenomicsKeeper.SetParams(ctx, tp))
}

func fund(t *testing.T, nw *network.UnitTestNetwork, kr testkeyring.Keyring, n int, amount int64) {
	t.Helper()
	for i := 0; i < n; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(nw.GetBaseDenom(), atosAmt(amount)))))
	}
}

func atosAmt(n int64) math.Int { return math.NewIntWithDecimal(n, 18) }

func newCreateValidatorMsg(t *testing.T, acc sdk.AccAddress, denom string, self math.Int) *stakingtypes.MsgCreateValidator {
	t.Helper()
	msg, err := stakingtypes.NewMsgCreateValidator(
		sdk.ValAddress(acc).String(),
		ed25519.GenPrivKey().PubKey(),
		sdk.NewCoin(denom, self),
		stakingtypes.Description{Moniker: "outsider"},
		stakingtypes.NewCommissionRates(math.LegacyNewDecWithPrec(5, 2), math.LegacyNewDecWithPrec(20, 2), math.LegacyNewDecWithPrec(1, 2)),
		math.OneInt(),
	)
	require.NoError(t, err)
	return msg
}

func createJointValidator(t *testing.T, nw *network.UnitTestNetwork, acc sdk.AccAddress, self math.Int) sdk.ValAddress {
	t.Helper()
	msg := newCreateValidatorMsg(t, acc, nw.GetBaseDenom(), self)
	_, err := stakingkeeper.NewMsgServerImpl(&nw.App.StakingKeeper).CreateValidator(nw.GetContext(), msg)
	require.NoError(t, err)
	return sdk.ValAddress(acc)
}

func jointVotingProposal(t *testing.T, dapp *app.Atoshi, ctx sdk.Context, proposer sdk.AccAddress) govv1.Proposal {
	t.Helper()
	id, err := dapp.GovKeeper.ProposalID.Next(ctx)
	require.NoError(t, err)
	msg := &validatorpolicytypes.MsgSetValidatorAdmissions{
		Authority: dapp.GovKeeper.GetGovernanceAccount(ctx).GetAddress().String(),
		Approve:   []string{sdk.ValAddress(proposer).String()},
	}
	proposal, err := govv1.NewProposal([]sdk.Msg{msg}, id, ctx.BlockTime(), ctx.BlockTime().Add(time.Hour), "", "admit", "admit outsider", proposer, false)
	require.NoError(t, err)
	proposal.Status = govv1.StatusVotingPeriod
	end := ctx.BlockTime().Add(time.Hour)
	proposal.VotingEndTime = &end
	require.NoError(t, dapp.GovKeeper.SetProposal(ctx, proposal))
	return proposal
}

var _ = json.Marshal
