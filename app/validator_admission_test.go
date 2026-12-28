package app_test

import (
	"testing"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v22_0_0"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func TestUpgrade_EmptyAdmissionListAborts(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App

	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), nil)

	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, app.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	require.Error(t, app.UpgradeKeeper.ApplyUpgrade(ctx, plan))
	require.False(t, app.ValidatorPolicyKeeper.IsAdmissionEnabled(ctx))
}
