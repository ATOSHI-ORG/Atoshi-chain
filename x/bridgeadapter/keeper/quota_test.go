package keeper_test

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/bcp-innovations/hyperlane-cosmos/util"

	"github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/keeper"
	"github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
)

func setupV2Bridge(t *testing.T) (keeper.Keeper, sdk.Context) {
	t.Helper()
	k, ctx, _, _ := setup(t, math.ZeroInt(), math.ZeroInt())

	// Enable V2 1:1 peg asset bridge.
	p := k.GetParams(ctx)
	p.AtosPerErc20 = 1
	p.BridgeEnabled = true
	rv := vaultAddr()
	p.RemoteBridgeVault = rv[:]
	p.MinTransferOut = math.NewInt(1) // allow small test amounts
	require.NoError(t, k.SetParams(ctx, p))

	st := k.GetReceiptState(ctx)
	assetApp := make([]byte, types.HexAddressLen)
	copy(assetApp, []byte("atoshi-asset-bridge-app--------"))
	st.AssetAppId = assetApp
	require.NoError(t, k.SetReceiptState(ctx, st))

	// Turn on V2 bridge-out quota with R0 = 10,000 ATOS cap.
	k.SetBridgeOutQuotaEnabled(ctx, true)
	require.NoError(t, k.SetGlobalLegacyReleaseCap(ctx, erc20(10_000)))

	return k, ctx
}

func makeRecipient32(addr sdk.AccAddress) []byte {
	out := make([]byte, types.HexAddressLen)
	copy(out[12:], addr.Bytes())
	return out
}

func TestV2Bridge_1to1PegAndQuotaLifecycle(t *testing.T) {
	k, ctx := setupV2Bridge(t)

	alice := sdk.AccAddress([]byte("alice-snapshot-user-"))
	smallUser := sdk.AccAddress([]byte("small-snapshot-user-"))
	sybilBob := sdk.AccAddress([]byte("fresh-sybil-address-"))
	charlie := sdk.AccAddress([]byte("new-money-charlie---"))

	ethDest := makeRecipient32(alice)

	// Seed snapshot debts: Alice = 100,000 ATOS; smallUser = 3,500 ATOS.
	require.NoError(t, k.SeedLegacyDebt(ctx, alice.String(), erc20(100_000)))
	require.NoError(t, k.SeedLegacyDebt(ctx, smallUser.String(), erc20(3_500)))

	// 1. Alice can bridge out up to R0 cap (10,000 ATOS) in 1:1 peg (10,000 ERC-20).
	_, erc20Amt, err := k.ExecuteBridgeOut(ctx, alice, ethDest, erc20(6_000), nil)
	require.NoError(t, err)
	require.Equal(t, erc20(6_000), erc20Amt, "V2 peg must be exact 1:1")

	_, erc20Amt, err = k.ExecuteBridgeOut(ctx, alice, ethDest, erc20(4_000), nil)
	require.NoError(t, err)
	require.Equal(t, erc20(4_000), erc20Amt)

	// 1 wei over R0 cap is rejected.
	_, _, err = k.ExecuteBridgeOut(ctx, alice, ethDest, math.OneInt(), nil)
	require.ErrorIs(t, err, types.ErrBridgeOutQuotaExceeded)

	// 2. Small user is capped at min(SnapshotDebt=3,500, GlobalCap=10,000) = 3,500.
	_, _, err = k.ExecuteBridgeOut(ctx, smallUser, ethDest, erc20(3_501), nil)
	require.ErrorIs(t, err, types.ErrBridgeOutQuotaExceeded)

	_, erc20Amt, err = k.ExecuteBridgeOut(ctx, smallUser, ethDest, erc20(3_500), nil)
	require.NoError(t, err)
	require.Equal(t, erc20(3_500), erc20Amt)

	total, _, legacy := k.AvailableBridgeOutQuota(ctx, smallUser.String())
	require.True(t, total.IsZero())
	require.True(t, legacy.IsZero())

	// 3. Sybil split attack: fresh address with no snapshot debt and no bridge-in
	// has zero quota and cannot bridge out anything.
	_, _, err = k.ExecuteBridgeOut(ctx, sybilBob, ethDest, erc20(1), nil)
	require.ErrorIs(t, err, types.ErrBridgeOutQuotaExceeded)

	// 4. New money: Charlie bridges IN 50,000 V2 ATOS from Ethereum -> receives
	// 1:1 FreeQuota and can bridge OUT all 50,000 freely.
	var assetApp util.HexAddress
	copy(assetApp[:], k.GetReceiptState(ctx).AssetAppId)

	inBody, err := types.BuildAssetPayload(makeRecipient32(charlie), erc20(50_000))
	require.NoError(t, err)
	inMsg := util.HyperlaneMessage{
		Version:   3,
		Nonce:     1,
		Origin:    ethDomain,
		Sender:    vaultAddr(),
		Recipient: assetApp,
		Body:      inBody,
	}
	require.NoError(t, k.Handle(ctx, configuredMailbox(), inMsg))

	total, freePart, legacyPart := k.AvailableBridgeOutQuota(ctx, charlie.String())
	require.Equal(t, erc20(50_000), total)
	require.Equal(t, erc20(50_000), freePart)
	require.True(t, legacyPart.IsZero())

	_, erc20Amt, err = k.ExecuteBridgeOut(ctx, charlie, ethDest, erc20(50_000), nil)
	require.NoError(t, err)
	require.Equal(t, erc20(50_000), erc20Amt)

	// Exceeding FreeQuota by 1 wei is blocked.
	_, _, err = k.ExecuteBridgeOut(ctx, charlie, ethDest, math.OneInt(), nil)
	require.ErrorIs(t, err, types.ErrBridgeOutQuotaExceeded)

	// 5. O(1) Round Upgrade (R0 10,000 -> R1 20,000): Alice immediately unlocks
	// another 10,000 ATOS without touching her account record; smallUser stays
	// at 0 because her full 3,500 SnapshotDebt is already cleared.
	require.NoError(t, k.SetGlobalLegacyReleaseCap(ctx, erc20(20_000)))

	total, _, legacyPart = k.AvailableBridgeOutQuota(ctx, alice.String())
	require.Equal(t, erc20(10_000), total)
	require.Equal(t, erc20(10_000), legacyPart)

	totalSmall, _, _ := k.AvailableBridgeOutQuota(ctx, smallUser.String())
	require.True(t, totalSmall.IsZero(), "already-cleared small user must stay at 0 on R1")

	// 6. FreeQuota is consumed BEFORE LegacyClaimed: Alice bridges in 25,000 new
	// ATOS, then bridges out 25,000 -> her 10,000 R1 legacy quota remains intact!
	aliceInBody, err := types.BuildAssetPayload(makeRecipient32(alice), erc20(25_000))
	require.NoError(t, err)
	require.NoError(t, k.Handle(ctx, configuredMailbox(), util.HyperlaneMessage{
		Version:   3,
		Nonce:     2,
		Origin:    ethDomain,
		Sender:    vaultAddr(),
		Recipient: assetApp,
		Body:      aliceInBody,
	}))

	_, _, err = k.ExecuteBridgeOut(ctx, alice, ethDest, erc20(25_000), nil)
	require.NoError(t, err)

	total, freePart, legacyPart = k.AvailableBridgeOutQuota(ctx, alice.String())
	require.True(t, freePart.IsZero(), "FreeQuota should be spent first")
	require.Equal(t, erc20(10_000), legacyPart, "R1 legacy allowance must remain untouched")
	require.Equal(t, erc20(10_000), total)
}
