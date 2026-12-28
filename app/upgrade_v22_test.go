package app_test

import (
	"testing"

	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v22_0_0"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	bridgeadaptertypes "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// The public testnet already ran a different upgrade called v21.2, and a chain
// refuses to schedule the same name twice.
func TestUpgradeNameIsUnused(t *testing.T) {
	nw := network.NewUnitTestNetwork()
	require.Equal(t, "v22.0.0", v22_0_0.UpgradeName)
	require.True(t, nw.App.UpgradeKeeper.HasHandler("v22.0.0"))
	require.False(t, nw.App.UpgradeKeeper.HasHandler("v21.2"))
}

func runV22(t *testing.T, nw *network.UnitTestNetwork, ctx sdk.Context) {
	t.Helper()
	selfBondAll(t, nw.App, ctx, nw.GetBaseDenom())
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	var operators []string
	for _, v := range vals {
		operators = append(operators, v.OperatorAddress)
	}
	previous, _ := validatorpolicytypes.AdmissionsForChain(ctx.ChainID())
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)
	defer validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), previous)
	require.NoError(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}))
}

func TestUpgradeV22_CommissionCeiling(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx, a := nw.GetContext(), nw.App

	// v20.5.0 has no such parameter, and mainnet's validators may go to 100%.
	tp := a.TokenomicsKeeper.GetParams(ctx)
	tp.MaxCommissionRate = math.LegacyDec{}
	require.NoError(t, a.TokenomicsKeeper.SetParams(ctx, tp))
	require.True(t, a.StakingKeeper.MaxCommissionRate(ctx).IsZero())
	vals, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	val := vals[0]
	val.Commission = stakingtypes.NewCommission(math.LegacyNewDecWithPrec(1, 1), math.LegacyOneDec(), math.LegacyOneDec())
	require.NoError(t, a.StakingKeeper.SetValidator(ctx, val))

	runV22(t, nw, ctx)
	require.Equal(t, "0.300000000000000000", a.StakingKeeper.MaxCommissionRate(ctx).String())

	srv := stakingkeeper.NewMsgServerImpl(&a.StakingKeeper)
	edit := func(percent int64) error {
		rate := math.LegacyNewDecWithPrec(percent, 2)
		_, err := srv.EditValidator(ctx, stakingtypes.NewMsgEditValidator(val.OperatorAddress, stakingtypes.NewDescription("x", "", "", "", ""), &rate, nil))
		return err
	}
	require.ErrorContains(t, edit(31), "exceeds the chain maximum commission rate")
	require.NoError(t, edit(30))
}

func TestUpgradeV22_KeepsCommissionCeilingSetByGovernance(t *testing.T) {
	nw := network.NewUnitTestNetwork()
	ctx, a := nw.GetContext(), nw.App
	tp := a.TokenomicsKeeper.GetParams(ctx)
	tp.MaxCommissionRate = math.LegacyNewDecWithPrec(20, 2)
	require.NoError(t, a.TokenomicsKeeper.SetParams(ctx, tp))
	runV22(t, nw, ctx)
	require.Equal(t, "0.200000000000000000", a.StakingKeeper.MaxCommissionRate(ctx).String())
}

// The inbound counter is corrected on mainnet alone, and a counter too small to
// hold the correction does not stop the upgrade.
func TestUpgradeV22_TotalBridgedIn(t *testing.T) {
	for _, tc := range []struct {
		name, chainID string
		was, want     int64
	}{
		{"mainnet", validatorpolicytypes.MainnetChainID, 50_000_000, 6_000_000},
		{"mainnet, too small", validatorpolicytypes.MainnetChainID, 1_000, 1_000},
		{"testnet", "atoshi_88288-2", 50_000_000, 50_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nw := network.NewUnitTestNetwork()
			ctx, a := nw.GetContext().WithChainID(tc.chainID), nw.App
			st := a.BridgeAdapterKeeper.GetReceiptState(ctx)
			st.TotalBridgedIn = atos(tc.was)
			require.NoError(t, a.BridgeAdapterKeeper.SetReceiptState(ctx, st))
			runV22(t, nw, ctx)
			require.Equal(t, atos(tc.want).String(), a.BridgeAdapterKeeper.GetReceiptState(ctx).TotalBridgedIn.String())
		})
	}
}

// Parameters stored before the inbound-ceiling rule existed must not stop the
// upgrade: the per-transfer ceiling comes down to the per-address allowance.
func TestUpgradeV22_RepairsStrandableInboundCeiling(t *testing.T) {
	nw := network.NewUnitTestNetwork()
	ctx, a := nw.GetContext(), nw.App
	bp := a.BridgeAdapterKeeper.GetParams(ctx)
	bp.InboundDailyCap = atos(2_500_000_000)
	bp.InboundPerAddressDailyBps = 1000
	bp.MaxTransferIn = atos(300_000_000)
	require.Error(t, a.BridgeAdapterKeeper.SetParams(ctx, bp))
	bz, err := a.AppCodec().Marshal(&bp)
	require.NoError(t, err)
	ctx.KVStore(a.GetKey(bridgeadaptertypes.StoreKey)).Set(bridgeadaptertypes.KeyParams, bz)
	require.Equal(t, atos(300_000_000).String(), a.BridgeAdapterKeeper.GetParams(ctx).MaxTransferIn.String())

	runV22(t, nw, ctx)
	require.Equal(t, atos(250_000_000).String(), a.BridgeAdapterKeeper.GetParams(ctx).MaxTransferIn.String())
}
