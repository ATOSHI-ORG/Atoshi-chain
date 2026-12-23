package keeper_test

import (
	"math/big"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	"github.com/atoshi-chain/atoshi/v20/x/evm/statedb"
	"github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// minimalRuntimeInitCode is EVM init bytecode that deploys a 1-byte STOP (0x00)
// runtime contract (payable: accepts any msg.value without reverting).
// PUSH1 0x01; PUSH1 0x0c; PUSH1 0x00; CODECOPY; PUSH1 0x01; PUSH1 0x00; RETURN; STOP
var minimalRuntimeInitCode = common.FromHex("6001600c60003960016000f300")

func TestNativeContractGuard_AllVectors(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App

	alice := kr.GetAccAddr(0)
	aliceEth := kr.GetAddr(0)
	bob := kr.GetAccAddr(1)
	bobEth := kr.GetAddr(1)
	nativeDenom := nw.GetBaseDenom()

	// Enable the protocol-level native ATOS contract restriction.
	app.EvmKeeper.SetNativeContractTransferRestricted(ctx, true)
	require.True(t, app.EvmKeeper.IsNativeContractTransferRestricted(ctx))

	// 1. EOA -> EOA transfers (both Cosmos bank and EVM) MUST stay allowed.
	oneCoin := sdk.NewCoins(sdk.NewCoin(nativeDenom, math.NewInt(1_000)))
	require.NoError(t, app.BankKeeper.SendCoins(ctx, alice, bob, oneCoin))

	eoaMsg := ethtypes.NewMessage(
		aliceEth,
		&bobEth,
		app.EvmKeeper.GetNonce(ctx, aliceEth),
		big.NewInt(500),
		100_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		nil,
		nil,
		false,
	)
	res, err := app.EvmKeeper.ApplyMessage(ctx, eoaMsg, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed())

	// 2. Deploying a normal contract (e.g. Meme ERC-20 / Uniswap Pair) with
	// msg.value == 0 MUST succeed!
	nonce := app.EvmKeeper.GetNonce(ctx, aliceEth)
	contractAddr := crypto.CreateAddress(aliceEth, nonce)
	deployZeroMsg := ethtypes.NewMessage(
		aliceEth,
		nil,
		nonce,
		big.NewInt(0),
		200_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		minimalRuntimeInitCode,
		nil,
		false,
	)
	res, err = app.EvmKeeper.ApplyMessage(ctx, deployZeroMsg, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed())
	require.True(t, app.EvmKeeper.IsContract(ctx, contractAddr))

	// 3. Calling that contract with msg.value == 0 (e.g. ERC-20 swap) MUST succeed!
	callZeroMsg := ethtypes.NewMessage(
		aliceEth,
		&contractAddr,
		app.EvmKeeper.GetNonce(ctx, aliceEth),
		big.NewInt(0),
		100_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		nil,
		nil,
		false,
	)
	res, err = app.EvmKeeper.ApplyMessage(ctx, callZeroMsg, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed())

	// 4. EVM CALL{value > 0} into a non-whitelisted contract (WATOS / Uniswap
	// addLiquidityETH) MUST be rejected!
	callValueMsg := ethtypes.NewMessage(
		aliceEth,
		&contractAddr,
		app.EvmKeeper.GetNonce(ctx, aliceEth),
		big.NewInt(1_000_000),
		100_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		nil,
		nil,
		false,
	)
	_, err = app.EvmKeeper.ApplyMessage(ctx, callValueMsg, nil, true)
	require.ErrorIs(t, err, types.ErrNativeContractTransferForbidden)
	require.Equal(t, int64(0), app.EvmKeeper.GetBalance(ctx, contractAddr).Int64())

	// 5. EVM CREATE{value > 0} MUST be rejected!
	deployValueMsg := ethtypes.NewMessage(
		aliceEth,
		nil,
		app.EvmKeeper.GetNonce(ctx, aliceEth),
		big.NewInt(1_000_000),
		200_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		minimalRuntimeInitCode,
		nil,
		false,
	)
	_, err = app.EvmKeeper.ApplyMessage(ctx, deployValueMsg, nil, true)
	require.ErrorIs(t, err, types.ErrNativeContractTransferForbidden)

	// 6. Counterfactual CREATE2 pre-funding (funding an address BEFORE
	// deploying bytecode at it) MUST be rejected!
	preFundedAddr := common.HexToAddress("0x000000000000000000000000000000000000c2c2")
	require.NoError(t, app.BankKeeper.SendCoins(ctx, alice, sdk.AccAddress(preFundedAddr.Bytes()), oneCoin))
	err = app.EvmKeeper.SetAccount(ctx, preFundedAddr, statedb.Account{
		Nonce:    1,
		Balance:  big.NewInt(1_000),
		CodeHash: crypto.Keccak256([]byte{0x00}),
	})
	require.ErrorIs(t, err, types.ErrNativeContractTransferForbidden)

	// 7. Cosmos bank SendCoins of native ATOS to the non-whitelisted contract
	// (covers MsgSend & WEVMOS/WATOS ERC-20 precompile transfer) MUST be rejected!
	err = app.BankKeeper.SendCoins(ctx, alice, sdk.AccAddress(contractAddr.Bytes()), oneCoin)
	require.ErrorIs(t, err, types.ErrNativeContractTransferForbidden)

	// 8. Sending a Meme / Warp synthetic token (non-ATOS denom) to that EXACT
	// SAME Uniswap/DEX contract MUST be 100% ALLOWED!
	memeDenom := "hyperlane/0x726f757465725f61707000000000000000000000000000020000000000000001"
	memeCoins := sdk.NewCoins(sdk.NewCoin(memeDenom, math.NewInt(50_000)))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, types.ModuleName, memeCoins))
	require.NoError(t, app.BankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, alice, memeCoins))
	require.NoError(t, app.BankKeeper.SendCoins(ctx, alice, sdk.AccAddress(contractAddr.Bytes()), memeCoins))
	require.Equal(t, math.NewInt(50_000), app.BankKeeper.GetBalance(ctx, sdk.AccAddress(contractAddr.Bytes()), memeDenom).Amount)

	// 8b. ATOX (aatox) into the same non-whitelisted contract MUST be rejected
	// (covers the ATOX ERC-20 precompile transfer path into a DEX pool).
	atoxCoins := sdk.NewCoins(sdk.NewCoin(atoshitypes.AtoxBaseDenom, math.NewInt(7_000)))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, types.ModuleName, atoxCoins))
	require.NoError(t, app.BankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, alice, atoxCoins))
	atoxBal := app.BankKeeper.GetBalance(ctx, alice, atoshitypes.AtoxBaseDenom).Amount
	require.True(t, atoxBal.IsPositive(), "alice must hold ATOX, got %s", atoxBal)
	// Run the rejected send on a branch: a failed tx discards all its writes.
	cacheCtx, _ := ctx.CacheContext()
	err = app.BankKeeper.SendCoins(cacheCtx, alice, sdk.AccAddress(contractAddr.Bytes()),
		sdk.NewCoins(sdk.NewCoin(atoshitypes.AtoxBaseDenom, atoxBal)))
	require.ErrorIs(t, err, types.ErrNativeContractTransferForbidden)
	// ATOX between EOAs stays allowed.
	require.NoError(t, app.BankKeeper.SendCoins(ctx, alice, bob, sdk.NewCoins(sdk.NewCoin(atoshitypes.AtoxBaseDenom, atoxBal))))

	// 9. Whitelisting an official protocol contract unlocks native ATOS for it.
	app.EvmKeeper.SetNativeContractWhitelist(ctx, contractAddr, true)
	require.True(t, app.EvmKeeper.IsNativeContractWhitelisted(ctx, contractAddr))

	require.NoError(t, app.BankKeeper.SendCoins(ctx, alice, sdk.AccAddress(contractAddr.Bytes()), oneCoin))
	callWhitelistedMsg := ethtypes.NewMessage(
		aliceEth,
		&contractAddr,
		app.EvmKeeper.GetNonce(ctx, aliceEth),
		big.NewInt(2_000),
		100_000,
		big.NewInt(1),
		big.NewInt(1),
		big.NewInt(1),
		nil,
		nil,
		false,
	)
	res, err = app.EvmKeeper.ApplyMessage(ctx, callWhitelistedMsg, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed())
	require.Equal(t, int64(3_000), app.EvmKeeper.GetBalance(ctx, contractAddr).Int64())
}
