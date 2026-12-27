package app_test

import (
	"encoding/json"
	"testing"

	"cosmossdk.io/math"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
)

// The V2 switches live in other modules' stores outside their genesis schema.
// This pins that an export/import restart carries every one of them over.
func TestV2GuardGenesis_RoundTrip(t *testing.T) {
	kr := testkeyring.New(2)

	// Source chain: set every V2 switch and some quotas.
	src := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	sctx := src.GetContext()
	sapp := src.App

	wl := common.HexToAddress("0x2222222222222222222222222222222222222222")
	sapp.EvmKeeper.SetNativeContractTransferRestricted(sctx, true)
	sapp.EvmKeeper.SetAtoxContractTransferRestricted(sctx, true)
	sapp.EvmKeeper.SetNativeContractWhitelist(sctx, wl, true)
	locked := common.HexToAddress("0x3333333333333333333333333333333333333333")
	sapp.EvmKeeper.SetAtoxLocked(sctx, locked)
	require.NoError(t, sapp.StakingKeeper.SetSelfBondPowerEnabled(sctx, true))
	sapp.BridgeAdapterKeeper.SetBridgeOutQuotaEnabled(sctx, true)
	require.NoError(t, sapp.BridgeAdapterKeeper.SetGlobalLegacyReleaseCap(sctx, math.NewIntWithDecimal(35_000, 18)))
	u := kr.GetAccAddr(1).String()
	require.NoError(t, sapp.BridgeAdapterKeeper.SeedLegacyDebt(sctx, u, math.NewIntWithDecimal(90_000, 18)))
	require.NoError(t, sapp.BridgeAdapterKeeper.CreditFreeQuota(sctx, u, math.NewIntWithDecimal(5, 18)))

	exported := sapp.ExportV2GuardGenesis(sctx)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)

	// Destination chain: a fresh node importing the exported section.
	dst := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	dctx := dst.GetContext()
	dapp := dst.App
	require.False(t, dapp.EvmKeeper.IsNativeContractTransferRestricted(dctx))

	var gs app.V2GuardGenesis
	require.NoError(t, json.Unmarshal(raw, &gs))
	require.NoError(t, dapp.InitV2GuardGenesis(dctx, gs))

	require.True(t, dapp.EvmKeeper.IsNativeContractTransferRestricted(dctx))
	require.True(t, dapp.EvmKeeper.IsAtoxContractTransferRestricted(dctx))
	require.True(t, dapp.EvmKeeper.IsNativeContractWhitelisted(dctx, wl))
	require.True(t, dapp.EvmKeeper.IsAtoxLocked(dctx, locked))
	require.True(t, dapp.StakingKeeper.IsSelfBondPowerEnabled(dctx))
	require.True(t, dapp.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(dctx))
	require.Equal(t, math.NewIntWithDecimal(35_000, 18), dapp.BridgeAdapterKeeper.GetGlobalLegacyReleaseCap(dctx))

	srcQ := sapp.BridgeAdapterKeeper.GetAddressQuota(sctx, u)
	dstQ := dapp.BridgeAdapterKeeper.GetAddressQuota(dctx, u)
	require.Equal(t, srcQ, dstQ)
	require.Equal(t, math.NewIntWithDecimal(90_000, 18), dstQ.SnapshotDebt)
	require.Equal(t, math.NewIntWithDecimal(5, 18), dstQ.FreeQuota)

	// Full export path includes the section.
	exp, err := sapp.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	var appState map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(exp.AppState, &appState))
	_, ok := appState[app.V2GuardGenesisKey]
	require.True(t, ok, "exported app state must carry %s", app.V2GuardGenesisKey)
}
