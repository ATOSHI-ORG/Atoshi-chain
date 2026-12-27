package keeper_test

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	"github.com/atoshi-chain/atoshi/v20/x/tokenomics/keeper"
	"github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

func TestGovernance_V2Controls(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	gov := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	nonGov := kr.GetAccAddr(0).String()
	ms := keeper.NewMsgServerImpl(app.TokenomicsKeeper)

	// ---- MsgSetBridgeOutQuota ----
	cap20k := math.NewIntWithDecimal(20_000, 18)
	_, err := ms.SetBridgeOutQuota(ctx, &types.MsgSetBridgeOutQuota{Authority: nonGov, Enabled: true, GlobalLegacyReleaseCap: cap20k})
	require.ErrorContains(t, err, "unauthorized")
	_, err = ms.SetBridgeOutQuota(ctx, &types.MsgSetBridgeOutQuota{Authority: gov, Enabled: true, GlobalLegacyReleaseCap: cap20k})
	require.NoError(t, err)
	require.True(t, app.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(ctx))
	require.Equal(t, cap20k, app.BridgeAdapterKeeper.GetGlobalLegacyReleaseCap(ctx))

	// ---- MsgSeedLegacyDebts ----
	u1, u2 := kr.GetAccAddr(1).String(), kr.GetAccAddr(2).String()
	debt1, debt2 := math.NewIntWithDecimal(100_000, 18), math.NewIntWithDecimal(3_500, 18)
	_, err = ms.SeedLegacyDebts(ctx, &types.MsgSeedLegacyDebts{Authority: gov, Entries: []types.LegacyDebtEntry{
		{Address: u1, SnapshotDebt: debt1}, {Address: u1, SnapshotDebt: debt2},
	}})
	require.ErrorContains(t, err, "duplicate address")
	_, err = ms.SeedLegacyDebts(ctx, &types.MsgSeedLegacyDebts{Authority: gov, Entries: []types.LegacyDebtEntry{
		{Address: "not-an-address", SnapshotDebt: debt1},
	}})
	require.ErrorContains(t, err, "invalid address")
	_, err = ms.SeedLegacyDebts(ctx, &types.MsgSeedLegacyDebts{Authority: gov, Entries: []types.LegacyDebtEntry{
		{Address: u1, SnapshotDebt: debt1}, {Address: u2, SnapshotDebt: debt2},
	}})
	require.NoError(t, err)
	total1, _, legacy1 := app.BridgeAdapterKeeper.AvailableBridgeOutQuota(ctx, u1)
	require.Equal(t, cap20k, total1, "u1 capped by the 20k global cap")
	require.Equal(t, cap20k, legacy1)
	total2, _, _ := app.BridgeAdapterKeeper.AvailableBridgeOutQuota(ctx, u2)
	require.Equal(t, debt2, total2, "u2 capped by its own 3,500 debt")

	// ---- MsgSetNativeContractGuard ----
	official := "0x1111111111111111111111111111111111111111"
	_, err = ms.SetNativeContractGuard(ctx, &types.MsgSetNativeContractGuard{Authority: gov, Enabled: true, AddWhitelist: []string{"0xzz"}})
	require.ErrorContains(t, err, "not a valid 0x address")
	_, err = ms.SetNativeContractGuard(ctx, &types.MsgSetNativeContractGuard{Authority: gov, Enabled: true, AddWhitelist: []string{official}})
	require.NoError(t, err)
	require.True(t, app.EvmKeeper.IsNativeContractTransferRestricted(ctx))
	require.True(t, app.EvmKeeper.IsAtoxContractTransferRestricted(ctx))
	require.True(t, app.EvmKeeper.IsNativeContractWhitelisted(ctx, common.HexToAddress(official)))
	_, err = ms.SetNativeContractGuard(ctx, &types.MsgSetNativeContractGuard{Authority: gov, Enabled: true, RemoveWhitelist: []string{official}})
	require.NoError(t, err)
	require.False(t, app.EvmKeeper.IsNativeContractWhitelisted(ctx, common.HexToAddress(official)))

	// ---- MsgSetWarpTokenMetadata ----
	memeDenom := "hyperlane/0x726f757465725f61707000000000000000000000000000020000000000000001"
	good := banktypes.Metadata{
		Description: "Legacy ATOS Meme token (1:1 with old ERC-20 ATOS)",
		Base:        memeDenom,
		DenomUnits:  []*banktypes.DenomUnit{{Denom: memeDenom, Exponent: 0}, {Denom: "atosm", Exponent: 18}},
		Display:     "atosm",
		Name:        "ATOS Meme",
		Symbol:      "ATOSM",
	}
	// Cannot relabel ATOS.
	bad := good
	bad.Base = nw.GetBaseDenom()
	bad.DenomUnits = []*banktypes.DenomUnit{{Denom: bad.Base, Exponent: 0}, {Denom: "atosm", Exponent: 18}}
	_, err = ms.SetWarpTokenMetadata(ctx, &types.MsgSetWarpTokenMetadata{Authority: gov, Metadata: bad})
	require.ErrorContains(t, err, "warp denom")
	// Wrong decimals rejected.
	wrongExp := good
	wrongExp.DenomUnits = []*banktypes.DenomUnit{{Denom: memeDenom, Exponent: 0}, {Denom: "atosm", Exponent: 6}}
	_, err = ms.SetWarpTokenMetadata(ctx, &types.MsgSetWarpTokenMetadata{Authority: gov, Metadata: wrongExp})
	require.ErrorContains(t, err, "exponent 18")
	_, err = ms.SetWarpTokenMetadata(ctx, &types.MsgSetWarpTokenMetadata{Authority: nonGov, Metadata: good})
	require.ErrorContains(t, err, "unauthorized")
	_, err = ms.SetWarpTokenMetadata(ctx, &types.MsgSetWarpTokenMetadata{Authority: gov, Metadata: good})
	require.NoError(t, err)
	md, found := app.BankKeeper.GetDenomMetaData(ctx, memeDenom)
	require.True(t, found)
	require.Equal(t, "ATOSM", md.Symbol)

	_ = sdk.AccAddress{}
}
