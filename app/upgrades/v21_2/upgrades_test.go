package v21_2_test

import (
	"testing"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v21_2"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func TestV21_2UpgradeHandler(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App

	// Before upgrade: native contract guard, self-bond power, and bridge quota are off.
	require.False(t, app.EvmKeeper.IsNativeContractTransferRestricted(ctx))
	require.False(t, app.StakingKeeper.IsSelfBondPowerEnabled(ctx))
	require.False(t, app.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(ctx))
	require.False(t, app.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))

	vals, err := app.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	operators := make([]string, 0, len(vals))
	for _, v := range vals {
		operators = append(operators, v.OperatorAddress)
	}
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)

	// Trigger the registered v21.2 upgrade handler directly via UpgradeKeeper.
	plan := upgradetypes.Plan{Name: v21_2.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, app.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.NoError(t, app.UpgradeKeeper.ApplyUpgrade(ctx, plan))

	// Verify every V2 invariant flipped atomically.
	require.NotNil(t, app.AccountKeeper.GetModuleAccount(ctx, tokenomicstypes.SlashPoolName))
	require.True(t, app.EvmKeeper.IsNativeContractTransferRestricted(ctx))
	require.True(t, app.StakingKeeper.IsSelfBondPowerEnabled(ctx))
	require.True(t, app.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))
	require.True(t, app.StakingKeeper.IsSelfStakePolicyEnabled(ctx))

	sp, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, v21_2.MaxValidatorsV2, sp.MaxValidators)

	slp, err := app.SlashingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, v21_2.V2DoubleSignSlashFraction, slp.SlashFractionDoubleSign)

	bp := app.BridgeAdapterKeeper.GetParams(ctx)
	require.Equal(t, v21_2.V2AtosPerErc20, bp.AtosPerErc20)
	require.False(t, bp.Enabled)
	require.False(t, bp.BridgeEnabled)
	require.True(t, app.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(ctx))
	require.Equal(t, v21_2.V2InitialLegacyReleaseCap, app.BridgeAdapterKeeper.GetGlobalLegacyReleaseCap(ctx))

	tp := app.TokenomicsKeeper.GetParams(ctx)
	require.Equal(t, v21_2.V2PriceBase, tp.PriceBase)
}
