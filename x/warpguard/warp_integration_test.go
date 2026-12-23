package warpguard_test

import (
	"fmt"
	"math/big"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/bcp-innovations/hyperlane-cosmos/util"
	hlcoretypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/types"
	hlismtypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/01_interchain_security/types"
	hlpdtypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/02_post_dispatch/types"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	erc20keeper "github.com/atoshi-chain/atoshi/v20/x/erc20/keeper"
	"github.com/atoshi-chain/atoshi/v20/x/warpguard"
)

// setupMailbox creates a noop ISM + noop post-dispatch hook + mailbox in the
// test network so Warp tests can exercise real Hyperlane dispatch & handle.
func setupMailbox(t *testing.T, nw *network.UnitTestNetwork, owner string) (util.HexAddress, util.HexAddress) {
	t.Helper()
	ctx := nw.GetContext()
	app := nw.App

	ismServer := app.HyperlaneKeeper.IsmKeeper
	_ = ismServer

	ismHandler := app.MsgServiceRouter().Handler(&hlismtypes.MsgCreateNoopIsm{})
	require.NotNil(t, ismHandler)
	ismRes, err := ismHandler(ctx, &hlismtypes.MsgCreateNoopIsm{Creator: owner})
	require.NoError(t, err)
	var ismResp hlismtypes.MsgCreateNoopIsmResponse
	require.NoError(t, app.AppCodec().Unmarshal(ismRes.Data, &ismResp))

	hookHandler := app.MsgServiceRouter().Handler(&hlpdtypes.MsgCreateNoopHook{})
	require.NotNil(t, hookHandler)
	hookRes, err := hookHandler(ctx, &hlpdtypes.MsgCreateNoopHook{Owner: owner})
	require.NoError(t, err)
	var hookResp hlpdtypes.MsgCreateNoopHookResponse
	require.NoError(t, app.AppCodec().Unmarshal(hookRes.Data, &hookResp))

	mbHandler := app.MsgServiceRouter().Handler(&hlcoretypes.MsgCreateMailbox{})
	require.NotNil(t, mbHandler)
	mbRes, err := mbHandler(ctx, &hlcoretypes.MsgCreateMailbox{
		Owner:        owner,
		LocalDomain:  20260001,
		DefaultIsm:   ismResp.Id,
		DefaultHook:  &hookResp.Id,
		RequiredHook: &hookResp.Id,
	})
	require.NoError(t, err)
	var mbResp hlcoretypes.MsgCreateMailboxResponse
	require.NoError(t, app.AppCodec().Unmarshal(mbRes.Data, &mbResp))

	return mbResp.Id, ismResp.Id
}

func TestWarpGuard_SecurityAndRoundtrip(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App

	govAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	alice := kr.GetAccAddr(0)
	aliceHex := kr.GetAddr(0)

	mailboxID, ismID := setupMailbox(t, nw, alice.String())

	// Grab the registered MsgServer through the app's MsgServiceRouter so we
	// test the exact production wiring (warpguard.AppModule).
	createSynthHandler := app.MsgServiceRouter().Handler(&hlwarptypes.MsgCreateSyntheticToken{})
	createCollatHandler := app.MsgServiceRouter().Handler(&hlwarptypes.MsgCreateCollateralToken{})
	setTokenHandler := app.MsgServiceRouter().Handler(&hlwarptypes.MsgSetToken{})
	enrollHandler := app.MsgServiceRouter().Handler(&hlwarptypes.MsgEnrollRemoteRouter{})
	transferHandler := app.MsgServiceRouter().Handler(&hlwarptypes.MsgRemoteTransfer{})
	require.NotNil(t, createSynthHandler)
	require.NotNil(t, createCollatHandler)
	require.NotNil(t, setTokenHandler)
	require.NotNil(t, enrollHandler)
	require.NotNil(t, transferHandler)

	// 1. Non-governance account cannot create synthetic or collateral Warp tokens.
	_, err := createSynthHandler(ctx, &hlwarptypes.MsgCreateSyntheticToken{
		Owner:         alice.String(),
		OriginMailbox: mailboxID,
	})
	require.ErrorContains(t, err, "only governance authority")

	_, err = createCollatHandler(ctx, &hlwarptypes.MsgCreateCollateralToken{
		Owner:         alice.String(),
		OriginMailbox: mailboxID,
		OriginDenom:   "erc20/0x1111111111111111111111111111111111111111",
	})
	require.ErrorContains(t, err, "only governance authority")

	// 2. Even governance is strictly forbidden from registering ATOS (liao /
	// active EVM denom) or ATOX (aatox) as Warp collateral.
	for _, banned := range []string{atoshitypes.BaseDenom, atoshitypes.AtoxBaseDenom, nw.GetBaseDenom()} {
		_, err = createCollatHandler(ctx, &hlwarptypes.MsgCreateCollateralToken{
			Owner:         govAddr,
			OriginMailbox: mailboxID,
			OriginDenom:   banned,
		})
		require.ErrorContains(t, err, "forbidden in x/warp", "denom %s must be blocked", banned)
	}

	// 3. Governance CAN create a Synthetic token (Legacy Meme ATOSM) and
	// warpguard automatically registers its x/erc20 dynamic precompile!
	synthRes, err := createSynthHandler(ctx, &hlwarptypes.MsgCreateSyntheticToken{
		Owner:         govAddr,
		OriginMailbox: mailboxID,
	})
	require.NoError(t, err)
	var synthResp hlwarptypes.MsgCreateSyntheticTokenResponse
	require.NoError(t, app.AppCodec().Unmarshal(synthRes.Data, &synthResp))
	tokenID := synthResp.Id
	synthDenom := fmt.Sprintf("hyperlane/%s", tokenID.String())

	// Verify x/erc20 automatically exposed the synthetic token as a dynamic precompile.
	expectedERC20Addr := erc20keeper.WarpDenomAddress(synthDenom)
	require.True(t, app.Erc20Keeper.IsDenomRegistered(ctx, synthDenom))
	require.True(t, app.Erc20Keeper.IsERC20Registered(ctx, expectedERC20Addr))
	erc20Params := app.Erc20Keeper.GetParams(ctx)
	require.True(t, erc20Params.IsDynamicPrecompile(expectedERC20Addr))

	// Default 18-decimal bank metadata is written so the ERC-20 precompile's
	// name()/symbol()/decimals() do not revert for wallets and DEXes.
	md, found := app.BankKeeper.GetDenomMetaData(ctx, synthDenom)
	require.True(t, found, "warp synthetic denom must get bank metadata")
	require.NoError(t, md.Validate())
	var displayExp uint32
	for _, u := range md.DenomUnits {
		if u.Denom == md.Display {
			displayExp = u.Exponent
		}
	}
	require.EqualValues(t, 18, displayExp)

	// 4. Renouncing ownership and zero ISM are blocked.
	_, err = setTokenHandler(ctx, &hlwarptypes.MsgSetToken{
		Owner:             govAddr,
		TokenId:           tokenID,
		RenounceOwnership: true,
	})
	require.ErrorContains(t, err, "renouncing warp token ownership is disabled")

	zeroHex := util.HexAddress{}
	_, err = setTokenHandler(ctx, &hlwarptypes.MsgSetToken{
		Owner:   govAddr,
		TokenId: tokenID,
		IsmId:   &zeroHex,
	})
	require.ErrorContains(t, err, "ism_id cannot be zero")

	// Set explicit ISM cleanly.
	_, err = setTokenHandler(ctx, &hlwarptypes.MsgSetToken{
		Owner:   govAddr,
		TokenId: tokenID,
		IsmId:   &ismID,
	})
	require.NoError(t, err)

	// 5. Enrolling zero receiver contract is blocked.
	_, err = enrollHandler(ctx, &hlwarptypes.MsgEnrollRemoteRouter{
		Owner:   govAddr,
		TokenId: tokenID,
		RemoteRouter: &hlwarptypes.RemoteRouter{
			ReceiverDomain:   1,
			ReceiverContract: zeroHex.String(),
			Gas:              math.NewInt(200_000),
		},
	})
	require.ErrorContains(t, err, "non-zero 32-byte hex address")

	// Enroll Ethereum LegacyMemeCollateral contract (domain 1).
	ethLegacyVault := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	var remoteVaultHex util.HexAddress
	copy(remoteVaultHex[12:], ethLegacyVault.Bytes())

	_, err = enrollHandler(ctx, &hlwarptypes.MsgEnrollRemoteRouter{
		Owner:   govAddr,
		TokenId: tokenID,
		RemoteRouter: &hlwarptypes.RemoteRouter{
			ReceiverDomain:   1,
			ReceiverContract: remoteVaultHex.String(),
			Gas:              math.NewInt(200_000),
		},
	})
	require.NoError(t, err)

	// 6. Inbound 64-byte WarpPayload (identical to LegacyMemeCollateral.sol)
	// mints synthetic Meme tokens directly to Alice.
	amount := math.NewIntWithDecimal(1_000, 18)
	var aliceRecipient32 [32]byte
	copy(aliceRecipient32[12:], aliceHex.Bytes())
	payload, err := hlwarptypes.NewWarpPayload(aliceRecipient32[:], *new(big.Int).Set(amount.BigInt()))
	require.NoError(t, err)
	require.Len(t, payload.Bytes(), 64)

	inboundMsg := util.HyperlaneMessage{
		Version:   3,
		Nonce:     1,
		Origin:    1,
		Sender:    remoteVaultHex,
		Recipient: tokenID,
		Body:      payload.Bytes(),
	}
	require.NoError(t, app.WarpKeeper.Handle(ctx, mailboxID, inboundMsg))

	bal := app.BankKeeper.GetBalance(ctx, alice, synthDenom)
	require.Equal(t, amount, bal.Amount, "inbound Warp message must mint synthetic Meme tokens to Alice")

	// 7. Zero-amount and zero-recipient RemoteTransfer are rejected.
	_, err = transferHandler(ctx, &hlwarptypes.MsgRemoteTransfer{
		Sender:            alice.String(),
		TokenId:           tokenID,
		DestinationDomain: 1,
		Recipient:         util.HexAddress(aliceRecipient32),
		Amount:            math.ZeroInt(),
		MaxFee:            sdk.NewCoin(nw.GetBaseDenom(), math.ZeroInt()),
	})
	require.ErrorContains(t, err, "must be positive")

	_, err = transferHandler(ctx, &hlwarptypes.MsgRemoteTransfer{
		Sender:            alice.String(),
		TokenId:           tokenID,
		DestinationDomain: 1,
		Recipient:         zeroHex,
		Amount:            math.NewInt(100),
		MaxFee:            sdk.NewCoin(nw.GetBaseDenom(), math.ZeroInt()),
	})
	require.ErrorContains(t, err, "cannot be zero")

	// 8. Outbound RemoteTransfer burns Alice's synthetic Meme tokens and dispatches to Ethereum.
	burnAmt := math.NewIntWithDecimal(400, 18)
	_, err = transferHandler(ctx, &hlwarptypes.MsgRemoteTransfer{
		Sender:            alice.String(),
		TokenId:           tokenID,
		DestinationDomain: 1,
		Recipient:         util.HexAddress(aliceRecipient32),
		Amount:            burnAmt,
		GasLimit:          math.NewInt(200_000),
		MaxFee:            sdk.NewCoin(nw.GetBaseDenom(), math.ZeroInt()),
	})
	require.NoError(t, err)

	afterBal := app.BankKeeper.GetBalance(ctx, alice, synthDenom)
	require.Equal(t, amount.Sub(burnAmt), afterBal.Amount, "outbound RemoteTransfer must burn transferred synthetic tokens")

	// 9. Governance CAN register an arbitrary non-ATOS/non-ATOX chain ERC-20 as Warp collateral.
	memeDenom := "erc20/0xabcdefabcdefabcdefabcdefabcdefabcdefabcd"
	collatRes, err := createCollatHandler(ctx, &hlwarptypes.MsgCreateCollateralToken{
		Owner:         govAddr,
		OriginMailbox: mailboxID,
		OriginDenom:   memeDenom,
	})
	require.NoError(t, err)
	require.NotEmpty(t, collatRes.Data)

	_ = warpguard.NewMsgServer // compile-time reference check
}
