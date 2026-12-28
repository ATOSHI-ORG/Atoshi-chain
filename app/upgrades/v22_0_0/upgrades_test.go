package v22_0_0_test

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
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func TestV22_0_0UpgradeHandler(t *testing.T) {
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

		// The genesis validators have no stake of their own, so none of them
		// would have power after the upgrade.
		addr, err := sdk.ValAddressFromBech32(v.OperatorAddress)
		require.NoError(t, err)
		self := sdk.NewCoin(nw.GetBaseDenom(), math.NewIntWithDecimal(100, 18))
		require.NoError(t, nw.FundAccount(sdk.AccAddress(addr), sdk.NewCoins(self)))
		_, err = stakingkeeper.NewMsgServerImpl(&app.StakingKeeper).Delegate(ctx,
			stakingtypes.NewMsgDelegate(sdk.AccAddress(addr).String(), v.OperatorAddress, self))
		require.NoError(t, err)
	}
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)

	// Trigger the registered v22.0.0 upgrade handler directly via UpgradeKeeper.
	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, app.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.NoError(t, app.UpgradeKeeper.ApplyUpgrade(ctx, plan))

	// Verify every V2 invariant flipped atomically.
	require.NotNil(t, app.AccountKeeper.GetModuleAccount(ctx, tokenomicstypes.SlashPoolName))
	require.True(t, app.EvmKeeper.IsAtoxContractTransferRestricted(ctx))
	require.False(t, app.EvmKeeper.IsNativeContractTransferRestricted(ctx), "ATOS may enter contracts")
	require.True(t, app.StakingKeeper.IsSelfBondPowerEnabled(ctx))
	require.True(t, app.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))
	require.True(t, app.StakingKeeper.IsSelfStakePolicyEnabled(ctx))

	sp, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, v22_0_0.MaxValidatorsV2, sp.MaxValidators)

	slp, err := app.SlashingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, v22_0_0.V2DoubleSignSlashFraction, slp.SlashFractionDoubleSign)

	bp := app.BridgeAdapterKeeper.GetParams(ctx)
	require.Equal(t, v22_0_0.V2AtosPerErc20, bp.AtosPerErc20)
	require.False(t, bp.Enabled)
	require.False(t, bp.BridgeEnabled)
	require.True(t, app.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(ctx))
	require.Equal(t, v22_0_0.V2InitialLegacyReleaseCap, app.BridgeAdapterKeeper.GetGlobalLegacyReleaseCap(ctx))

	tp := app.TokenomicsKeeper.GetParams(ctx)
	require.Equal(t, v22_0_0.V2PriceBase, tp.PriceBase)
}
