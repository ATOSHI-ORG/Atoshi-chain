package app_test

import (
	"fmt"
	"math/big"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/stretchr/testify/require"

	"github.com/bcp-innovations/hyperlane-cosmos/util"
	hlismtypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/01_interchain_security/types"
	hlpdtypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/02_post_dispatch/types"
	hlcoretypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/types"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	batypes "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
)

const ethDomainE2E = uint32(1)

// deliverMsg routes one message through the app's real Msg router and decodes
// the response into resp (if non-nil).
func deliverMsg(t *testing.T, nw *network.UnitTestNetwork, ctx sdk.Context, msg sdk.Msg, resp interface{ Unmarshal([]byte) error }) error {
	t.Helper()
	h := nw.App.MsgServiceRouter().Handler(msg)
	require.NotNil(t, h, "no handler for %s", sdk.MsgTypeURL(msg))
	res, err := h(ctx, msg)
	if err != nil {
		return err
	}
	if resp != nil {
		require.NoError(t, resp.Unmarshal(res.Data))
	}
	return nil
}

// TestIGP_UserPaysBridgeFee_EndToEnd exercises the real hyperlane-cosmos
// interchain gas paymaster against our bridge paths. It is the on-chain half of
// docs/IGP_TESTNET_TEST_PLAN.md groups 2-5: the testnet run still has to prove
// the relayer and Ethereum legs, but every chain-side rule is pinned here.
func TestIGP_UserPaysBridgeFee_EndToEnd(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	owner := kr.GetAccAddr(0) // mailbox + IGP owner (production: the ops multisig)
	user := kr.GetAccAddr(1)
	stranger := kr.GetAccAddr(2)
	gov := authtypes.NewModuleAddress(govtypes.ModuleName).String()

	// ---------- Hyperlane plumbing: ISM, mailbox, merkle hook, IGP ----------
	var ismResp hlismtypes.MsgCreateNoopIsmResponse
	require.NoError(t, deliverMsg(t, nw, ctx, &hlismtypes.MsgCreateNoopIsm{Creator: owner.String()}, &ismResp))

	var mbResp hlcoretypes.MsgCreateMailboxResponse
	require.NoError(t, deliverMsg(t, nw, ctx, &hlcoretypes.MsgCreateMailbox{
		Owner: owner.String(), LocalDomain: 88188, DefaultIsm: ismResp.Id,
	}, &mbResp))
	mailbox := mbResp.Id

	var merkleResp hlpdtypes.MsgCreateMerkleTreeHookResponse
	require.NoError(t, deliverMsg(t, nw, ctx, &hlpdtypes.MsgCreateMerkleTreeHook{
		Owner: owner.String(), MailboxId: mailbox,
	}, &merkleResp))
	merkle := merkleResp.Id

	var igpResp hlpdtypes.MsgCreateIgpResponse
	require.NoError(t, deliverMsg(t, nw, ctx, &hlpdtypes.MsgCreateIgp{Owner: owner.String(), Denom: denom}, &igpResp))
	igp := igpResp.Id

	// Price: rate 1e10 (= 1.0 after the 1e10 scale), gas price 1 gwei,
	// overhead 50k. Quote for the 200k destination gas = 250k * 1e9 liao.
	gasPrice := math.NewInt(1_000_000_000)
	overhead := math.NewInt(50_000)
	require.NoError(t, deliverMsg(t, nw, ctx, &hlpdtypes.MsgSetDestinationGasConfig{
		Owner: owner.String(), IgpId: igp,
		DestinationGasConfig: &hlpdtypes.DestinationGasConfig{
			RemoteDomain: ethDomainE2E,
			GasOracle:    &hlpdtypes.GasOracle{TokenExchangeRate: math.NewInt(10_000_000_000), GasPrice: gasPrice},
			GasOverhead:  overhead,
		},
	}, nil))
	expectedQuote := math.NewInt(200_000).Add(overhead).Mul(gasPrice) // 2.5e14 liao

	// Charge at the mandatory exit: IGP as required hook, merkle as default.
	require.NoError(t, deliverMsg(t, nw, ctx, &hlcoretypes.MsgSetMailbox{
		Owner: owner.String(), MailboxId: mailbox, DefaultHook: &merkle, RequiredHook: &igp,
	}, nil))

	// ---------- bridgeadapter pointed at this mailbox ----------
	p := app.BridgeAdapterKeeper.GetParams(ctx)
	p.Enabled = true
	p.BridgeEnabled = true
	p.EthereumDomain = ethDomainE2E
	p.MailboxId = mailbox[:]
	ism := ismResp.Id
	p.IsmId = ism[:]
	var vault util.HexAddress
	copy(vault[12:], []byte("eth-atos-collateral-"))
	p.RemoteBridgeVault = vault[:]
	p.TierReleaseVault = vault[:]
	p.RateLimitsDisabled = true
	p.DestinationGas = 200_000
	p.TierDispatchMaxFee = expectedQuote.MulRaw(10)
	require.NoError(t, app.BridgeAdapterKeeper.SetParams(ctx, p))

	amount := math.NewIntWithDecimal(2_000, 18) // multiple of the 100 peg, above the 1,000 ATOS minimum
	recipient := make([]byte, 32)
	copy(recipient[12:], []byte("eth-user-address----"))
	bal := func(a sdk.AccAddress) math.Int { return app.BankKeeper.GetBalance(ctx, a, denom).Amount }
	claimable := func() math.Int {
		g, err := app.HyperlaneKeeper.PostDispatchKeeper.Igps.Get(ctx, igp.GetInternalId())
		require.NoError(t, err)
		return g.ClaimableFees.AmountOf(denom)
	}

	// ---------- Group 2: user bridge-out ----------
	// 2.5 old App: maxFee empty -> refused. Failure cases run on a branch: a
	// failed tx discards every write, which a direct keeper call does not.
	before := bal(user)
	fctx, _ := ctx.CacheContext()
	_, _, err := app.BridgeAdapterKeeper.ExecuteBridgeOut(fctx, user, recipient, amount, sdk.NewCoins())
	require.ErrorContains(t, err, "maxFee is required")
	require.Equal(t, before, bal(user))

	// 2.4 budget too small -> refused.
	cctx, _ := ctx.CacheContext()
	_, _, err = app.BridgeAdapterKeeper.ExecuteBridgeOut(cctx, user, recipient, amount,
		sdk.NewCoins(sdk.NewCoin(denom, expectedQuote.QuoRaw(2))))
	require.ErrorContains(t, err, "required payment exceeds max hyperlane fee")

	// 2.1/2.2/2.6 generous budget -> charged exactly the quote, never maxFee.
	_, _, err = app.BridgeAdapterKeeper.ExecuteBridgeOut(ctx, user, recipient, amount,
		sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(100, 18))))
	require.NoError(t, err)
	require.Equal(t, before.Sub(amount).Sub(expectedQuote), bal(user), "user pays amount + exact quote only")
	require.Equal(t, expectedQuote, claimable(), "fee lands in the IGP pool")

	// ---------- Group 3: chain-initiated tier release pays from the module ----------
	payer := authtypes.NewModuleAddress(batypes.ModuleName)
	fctx2, _ := ctx.CacheContext()
	_, err = app.BridgeAdapterKeeper.DispatchTierRelease(fctx2, math.NewInt(1), math.NewInt(1))
	require.ErrorIs(t, err, batypes.ErrInsufficientDispatchFee, "unfunded payer must fail loudly, not silently")

	require.NoError(t, app.BankKeeper.SendCoins(ctx, owner, payer, sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(1, 18)))))
	payerBefore := bal(payer)
	_, err = app.BridgeAdapterKeeper.DispatchTierRelease(ctx, math.NewInt(1), math.NewInt(1))
	require.NoError(t, err)
	require.Equal(t, payerBefore.Sub(expectedQuote), bal(payer), "tier release pays exactly the quote")
	require.Equal(t, expectedQuote.MulRaw(2), claimable())

	// ---------- Warp transfers pay the same IGP ----------
	var synth hlwarptypes.MsgCreateSyntheticTokenResponse
	require.NoError(t, deliverMsg(t, nw, ctx, &hlwarptypes.MsgCreateSyntheticToken{Owner: gov, OriginMailbox: mailbox}, &synth))
	var routerAddr util.HexAddress
	copy(routerAddr[12:], []byte("eth-legacy-meme-vlt-"))
	// Enrolling before an explicit ISM is refused (mailbox default not trusted).
	err = deliverMsg(t, nw, ctx, &hlwarptypes.MsgEnrollRemoteRouter{Owner: gov, TokenId: synth.Id,
		RemoteRouter: &hlwarptypes.RemoteRouter{ReceiverDomain: ethDomainE2E, ReceiverContract: routerAddr.String(), Gas: math.NewInt(200_000)}}, nil)
	require.ErrorContains(t, err, "explicit token ism_id")
	require.NoError(t, deliverMsg(t, nw, ctx, &hlwarptypes.MsgSetToken{Owner: gov, TokenId: synth.Id, IsmId: &ism}, nil))
	require.NoError(t, deliverMsg(t, nw, ctx, &hlwarptypes.MsgEnrollRemoteRouter{Owner: gov, TokenId: synth.Id,
		RemoteRouter: &hlwarptypes.RemoteRouter{ReceiverDomain: ethDomainE2E, ReceiverContract: routerAddr.String(), Gas: math.NewInt(200_000)}}, nil))

	// Mint the user some Meme via an inbound message.
	var userRecipient [32]byte
	copy(userRecipient[12:], user.Bytes())
	memeAmt := math.NewIntWithDecimal(500, 18)
	payload, err := hlwarptypes.NewWarpPayload(userRecipient[:], *new(big.Int).Set(memeAmt.BigInt()))
	require.NoError(t, err)
	require.NoError(t, app.WarpKeeper.Handle(ctx, mailbox, util.HyperlaneMessage{
		Version: 3, Nonce: 1, Origin: ethDomainE2E, Sender: routerAddr, Recipient: synth.Id, Body: payload.Bytes(),
	}))
	memeDenom := fmt.Sprintf("hyperlane/%s", synth.Id.String())
	require.Equal(t, memeAmt, app.BankKeeper.GetBalance(ctx, user, memeDenom).Amount)

	// Custom hook is refused (it would drop the message from the merkle tree).
	err = deliverMsg(t, nw, ctx, &hlwarptypes.MsgRemoteTransfer{Sender: user.String(), TokenId: synth.Id,
		DestinationDomain: ethDomainE2E, Recipient: util.HexAddress(userRecipient), Amount: memeAmt,
		CustomHookId: &merkle, MaxFee: sdk.NewCoin(denom, math.NewIntWithDecimal(100, 18))}, nil)
	require.ErrorContains(t, err, "custom_hook_id is not allowed")

	// Warp with a fee budget: pays the quote (warp router gas 200k -> same quote).
	userBefore := bal(user)
	require.NoError(t, deliverMsg(t, nw, ctx, &hlwarptypes.MsgRemoteTransfer{Sender: user.String(), TokenId: synth.Id,
		DestinationDomain: ethDomainE2E, Recipient: util.HexAddress(userRecipient), Amount: memeAmt,
		MaxFee: sdk.NewCoin(denom, math.NewIntWithDecimal(100, 18))}, nil))
	require.Equal(t, userBefore.Sub(expectedQuote), bal(user), "warp transfer pays exactly the quote in ATOS")
	require.True(t, app.BankKeeper.GetBalance(ctx, user, memeDenom).IsZero(), "meme burned on the way out")
	require.Equal(t, expectedQuote.MulRaw(3), claimable())

	// ---------- Group 4: only the owner can claim ----------
	err = deliverMsg(t, nw, ctx, &hlpdtypes.MsgClaim{Sender: stranger.String(), IgpId: igp}, nil)
	require.Error(t, err, "non-owner must not claim")
	ownerBefore := bal(owner)
	require.NoError(t, deliverMsg(t, nw, ctx, &hlpdtypes.MsgClaim{Sender: owner.String(), IgpId: igp}, nil))
	require.Equal(t, ownerBefore.Add(expectedQuote.MulRaw(3)), bal(owner))
	require.True(t, claimable().IsZero())

	// ---------- Group 5: rollback is one ordinary tx ----------
	require.NoError(t, deliverMsg(t, nw, ctx, &hlcoretypes.MsgSetMailbox{
		Owner: owner.String(), MailboxId: mailbox, RequiredHook: &merkle,
	}, nil))
	before = bal(user)
	_, _, err = app.BridgeAdapterKeeper.ExecuteBridgeOut(ctx, user, recipient, amount, sdk.NewCoins())
	require.NoError(t, err, "after rollback bridge-out is free again")
	require.Equal(t, before.Sub(amount), bal(user))
}
