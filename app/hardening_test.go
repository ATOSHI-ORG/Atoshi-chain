package app_test

import (
	"math/big"
	"testing"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app"
	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v22_0_0"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	atoxtypes "github.com/atoshi-chain/atoshi/v20/x/atox/types"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func atoxCoins(amt math.Int) sdk.Coins {
	return sdk.NewCoins(sdk.NewCoin(atoshitypes.AtoxBaseDenom, amt))
}

// deploy puts a one-byte payable contract on chain, optionally sending it ATOS
// in the same step, and returns its address.
func deploy(t *testing.T, a *app.Atoshi, ctx sdk.Context, from common.Address, value *big.Int) common.Address {
	t.Helper()
	nonce := a.EvmKeeper.GetNonce(ctx, from)
	one := big.NewInt(1)
	msg := ethtypes.NewMessage(from, nil, nonce, value, 300_000, one, one, one,
		common.FromHex("6001600c60003960016000f300"), nil, false)
	res, err := a.EvmKeeper.ApplyMessage(ctx, msg, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed(), res.VmError)
	return crypto.CreateAddress(from, nonce)
}

// selfBondAll gives every validator 100 ATOS of its own stake, which the genesis
// validators of the test network lack. Without it none has power after the upgrade.
func selfBondAll(t *testing.T, a *app.Atoshi, ctx sdk.Context, denom string) {
	t.Helper()
	vals, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range vals {
		addr, err := sdk.ValAddressFromBech32(v.OperatorAddress)
		require.NoError(t, err)
		coin := sdk.NewCoin(denom, atos(100))
		require.NoError(t, a.BankKeeper.MintCoins(ctx, evmtypes.ModuleName, sdk.NewCoins(coin)))
		require.NoError(t, a.BankKeeper.SendCoinsFromModuleToAccount(ctx, evmtypes.ModuleName, sdk.AccAddress(addr), sdk.NewCoins(coin)))
		require.NoError(t, runMsg(a, ctx, stakingtypes.NewMsgDelegate(sdk.AccAddress(addr).String(), v.OperatorAddress, coin)))
	}
}

// ATOS may enter contracts by every route once the upgrade has run, a funded
// CREATE address included. ATOX still may not.
func TestAtosMayEnterContractsButAtoxMayNot(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	a.EvmKeeper.SetAtoxContractTransferRestricted(ctx, true)
	from, eth := kr.GetAccAddr(0), kr.GetAddr(0)

	// One unit sent ahead to the future address used to block the deployment.
	next := crypto.CreateAddress(eth, a.EvmKeeper.GetNonce(ctx, eth))
	oneCoin := sdk.NewCoins(sdk.NewCoin(denom, math.OneInt()))
	require.NoError(t, a.BankKeeper.SendCoins(ctx, from, next.Bytes(), oneCoin))
	contract := deploy(t, a, ctx, eth, big.NewInt(1000))
	require.Equal(t, next, contract)

	require.NoError(t, runMsg(a, ctx, banktypes.NewMsgSend(from, contract.Bytes(), oneCoin)))
	one := big.NewInt(1)
	call := ethtypes.NewMessage(eth, &contract, a.EvmKeeper.GetNonce(ctx, eth), big.NewInt(500), 100_000, one, one, one, nil, nil, false)
	res, err := a.EvmKeeper.ApplyMessage(ctx, call, nil, true)
	require.NoError(t, err)
	require.False(t, res.Failed(), res.VmError)
	require.Equal(t, int64(1502), a.EvmKeeper.GetBalance(ctx, contract).Int64())

	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(10)))
	branch, _ := ctx.CacheContext()
	require.ErrorContains(t, runMsg(a, branch, banktypes.NewMsgSend(from, contract.Bytes(), atoxCoins(atos(1)))), "non-whitelisted contract")
}

// An output listing ATOX twice used to pay the fee on only one of the entries.
func TestMultiSendRejectsDuplicateAtox(t *testing.T) {
	a, ctx, kr, _ := securitySetup(t)
	from, to := kr.GetAccAddr(0), kr.GetAccAddr(1)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(200)))

	total := atos(100)
	send := &banktypes.MsgMultiSend{
		Inputs: []banktypes.Input{{Address: from.String(), Coins: atoxCoins(total)}},
		Outputs: []banktypes.Output{{Address: to.String(), Coins: sdk.Coins{
			{Denom: atoshitypes.AtoxBaseDenom, Amount: total.SubRaw(10)},
			{Denom: atoshitypes.AtoxBaseDenom, Amount: math.NewInt(10)},
		}}},
	}
	require.Error(t, runMsg(a, ctx, send))
	require.True(t, a.AtoxKeeper.AtoxBalance(ctx, to).IsZero())

	send.Outputs[0].Coins = atoxCoins(total)
	require.NoError(t, runMsg(a, ctx, send))
	require.Equal(t, atos(90).String(), a.AtoxKeeper.AtoxBalance(ctx, to).String())
}

// A payout the recipient refuses happens in EndBlock, where nothing rolls it
// back. It must leave the pool, the claim and the coins as they were.
func TestSweepKeepsCoinsWhenPayoutIsRefused(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	// The full guard, which governance can still turn on, refuses ATOS as well.
	a.EvmKeeper.SetNativeContractTransferRestricted(ctx, true)
	from, eth := kr.GetAccAddr(0), kr.GetAddr(0)

	holder := sdk.AccAddress(crypto.CreateAddress(eth, a.EvmKeeper.GetNonce(ctx, eth)).Bytes())
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(1_000_000)))
	require.NoError(t, a.BankKeeper.SendCoins(ctx, from, holder, atoxCoins(atos(500_000))))
	deploy(t, a, ctx, eth, big.NewInt(0))

	held := func() math.Int {
		sum := math.ZeroInt()
		a.BankKeeper.IterateAllBalances(ctx, func(_ sdk.AccAddress, c sdk.Coin) bool {
			if c.Denom == denom {
				sum = sum.Add(c.Amount)
			}
			return false
		})
		return sum
	}

	require.NoError(t, a.AtoxKeeper.AddToExchangePool(ctx, tokenomicstypes.MinerPoolName, atos(1_000_000_000)))
	before := held()
	for i := 0; i < 5; i++ {
		require.NoError(t, a.AtoxKeeper.EndBlocker(ctx))
	}
	require.Equal(t, before.String(), held().String(), "no ATOS may disappear")
	require.Equal(t, a.BankKeeper.GetSupply(ctx, denom).Amount.String(), held().String())
	require.True(t, a.BankKeeper.GetBalance(ctx, holder, denom).IsZero())
	pending, unsettled := a.AtoxKeeper.Claimable(ctx, holder)
	require.True(t, pending.Add(unsettled).IsPositive(), "the claim stays")
}

// The cost of an ATOX transfer must not grow with the number of IBC channels,
// which anyone can open.
func TestAtoxTransferGasIgnoresChannels(t *testing.T) {
	a, ctx, kr, _ := securitySetup(t)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, kr.GetAccAddr(0), atos(100)))
	gas := func() uint64 {
		branch, _ := ctx.CacheContext()
		branch = branch.WithGasMeter(storetypes.NewInfiniteGasMeter())
		require.NoError(t, runMsg(a, branch, banktypes.NewMsgSend(kr.GetAccAddr(0), kr.GetAccAddr(1), atoxCoins(atos(1)))))
		return branch.GasMeter().GasConsumed()
	}
	before := gas()
	for i := uint64(0); i < 200; i++ {
		a.IBCKeeper.ChannelKeeper.SetChannel(ctx, transfertypes.PortID, channeltypes.FormatChannelIdentifier(i), channeltypes.NewChannel(
			channeltypes.INIT, channeltypes.UNORDERED, channeltypes.NewCounterparty(transfertypes.PortID, ""), []string{"connection-0"}, transfertypes.Version))
	}
	require.Equal(t, before, gas())
}

// Lowering the limit to 27 with more validators active used to panic in the
// BeginBlock of the upgrade block, which stops the chain.
func TestUpgradeWithMoreActiveValidatorsThanTheNewLimit(t *testing.T) {
	const extra = 30
	kr := testkeyring.New(extra)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	disableFloor(t, nw)
	fund(t, nw, kr, extra, 1000)
	ctx, sk := nw.GetContext(), nw.App.StakingKeeper
	selfBondAll(t, nw.App, ctx, nw.GetBaseDenom())
	genesis, err := sk.GetAllValidators(ctx)
	require.NoError(t, err)
	for i := 0; i < extra; i++ {
		createJointValidator(t, nw, kr.GetAccAddr(i), atosAmt(100))
	}
	_, err = sk.EndBlocker(ctx)
	require.NoError(t, err)
	last, err := sk.GetLastValidators(ctx)
	require.NoError(t, err)
	require.Greater(t, len(last), int(v22_0_0.MaxValidatorsV2))

	var operators []string
	for _, v := range genesis {
		operators = append(operators, v.OperatorAddress)
	}
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)
	plan := upgradetypes.Plan{Name: v22_0_0.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, nw.App.UpgradeKeeper.ApplyUpgrade(ctx, plan))

	_, err = nw.App.BeginBlocker(ctx)
	require.NoError(t, err)
	limit, err := sk.MaxValidators(ctx)
	require.NoError(t, err)
	require.Equal(t, v22_0_0.MaxValidatorsV2, limit)

	_, err = sk.EndBlocker(ctx)
	require.NoError(t, err)
	last, err = sk.GetLastValidators(ctx)
	require.NoError(t, err)
	require.Len(t, last, len(genesis))
}

// A list that leaves nobody to produce blocks, or names someone twice, must stop
// the upgrade with a clear error.
func TestUpgradeRejectsUnusableAdmissionLists(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	selfBondAll(t, nw.App, ctx, nw.GetBaseDenom())
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	apply := func(ctx sdk.Context, ops ...string) error {
		validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), ops)
		return nw.App.ValidatorPolicyKeeper.ApplyUpgradeAdmissions(ctx, ctx.ChainID())
	}

	branch, _ := ctx.CacheContext()
	require.NoError(t, apply(branch, vals[0].OperatorAddress))
	branch, _ = ctx.CacheContext()
	require.ErrorContains(t, apply(branch, vals[0].OperatorAddress, vals[0].OperatorAddress), "listed twice")

	cons, err := vals[0].GetConsAddr()
	require.NoError(t, err)
	require.NoError(t, nw.App.StakingKeeper.Jail(ctx, cons))
	require.ErrorContains(t, apply(ctx, vals[0].OperatorAddress), "no block producer")
}

// ATOS paid out for ATOX is backed by ERC20 already released on Ethereum, so it
// may be bridged out in full by an address with no legacy allowance.
func TestAtoxPayoutCreditsBridgeOutQuota(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	holder := kr.GetAccAddr(0)
	a.BridgeAdapterKeeper.SetBridgeOutQuotaEnabled(ctx, true)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, holder, atos(1_000_000)))
	quota := func() math.Int {
		total, _, _ := a.BridgeAdapterKeeper.AvailableBridgeOutQuota(ctx, holder.String())
		return total
	}

	// Through the sweep, as most holders are paid.
	require.NoError(t, a.AtoxKeeper.AddToExchangePool(ctx, tokenomicstypes.MinerPoolName, atos(1_000_000_000)))
	before := a.BankKeeper.GetBalance(ctx, holder, denom).Amount
	require.NoError(t, a.AtoxKeeper.EndBlocker(ctx))
	paid := a.BankKeeper.GetBalance(ctx, holder, denom).Amount.Sub(before)
	require.True(t, paid.IsPositive())
	require.Equal(t, paid.String(), quota().String())

	// With enforcement off nothing is consumed, so nothing may be credited.
	a.BridgeAdapterKeeper.SetBridgeOutQuotaEnabled(ctx, false)
	require.NoError(t, a.AtoxKeeper.AddToExchangePool(ctx, tokenomicstypes.MinerPoolName, atos(1_000_000_000)))
	second, err := a.AtoxKeeper.PayoutPending(ctx, holder, math.ZeroInt(), "test")
	require.NoError(t, err)
	require.True(t, second.IsPositive())
	require.Equal(t, paid.String(), quota().String())
}

// Coins sent ahead of a deployment got ATOX into a contract past the guard. The
// deployment has to go through, or anybody could block it with one unit, but
// the contract must not be able to pay the ATOX out.
func TestPrefundedAtoxIsLockedInTheContract(t *testing.T) {
	a, ctx, kr, _ := securitySetup(t)
	from, eth := kr.GetAccAddr(0), kr.GetAddr(0)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(100)))
	prefund := func() common.Address {
		next := crypto.CreateAddress(eth, a.EvmKeeper.GetNonce(ctx, eth))
		require.NoError(t, a.BankKeeper.SendCoins(ctx, from, next.Bytes(), atoxCoins(atos(10))))
		require.Equal(t, next, deploy(t, a, ctx, eth, big.NewInt(0)))
		return next
	}
	send := func(c common.Address) error {
		branch, _ := ctx.CacheContext()
		return a.BankKeeper.SendCoins(branch, c.Bytes(), from, atoxCoins(atos(1)))
	}

	old := prefund() // before the upgrade
	a.EvmKeeper.SetAtoxContractTransferRestricted(ctx, true)
	require.NoError(t, send(old), "contracts that already held ATOX may still pay it out")

	locked := prefund()
	require.ErrorContains(t, send(locked), "cannot send it")
	require.NoError(t, send(old))

	// Conversion still works: it burns the ATOX.
	require.NoError(t, a.AtoxKeeper.AddToExchangePool(ctx, tokenomicstypes.MinerPoolName, atos(1_000_000_000)))
	paid, err := a.AtoxKeeper.PayoutPending(ctx, locked.Bytes(), math.ZeroInt(), "test")
	require.NoError(t, err)
	require.True(t, paid.IsPositive())

	a.EvmKeeper.SetNativeContractWhitelist(ctx, locked, true)
	require.NoError(t, send(locked))
}

// A deposit into a validator's rewards pool comes back to its delegators, and
// neither leg pays the ATOX transfer fee.
func TestRewardsPoolRefusesAtox(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	from := kr.GetAccAddr(0)
	val, _ := createValidator(t, a, ctx, kr.GetAccAddr(1), denom)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(100)))

	deposit := func(c sdk.Coins) error {
		return runMsg(a, ctx, distrtypes.NewMsgDepositValidatorRewardsPool(from.String(), val.String(), c))
	}
	require.ErrorIs(t, deposit(atoxCoins(atos(1))), atoxtypes.ErrAtoxNotAccepted)
	require.ErrorIs(t, deposit(atoxCoins(atos(1)).Add(sdk.NewCoin(denom, atos(1)))), atoxtypes.ErrAtoxNotAccepted)
	require.NoError(t, deposit(sdk.NewCoins(sdk.NewCoin(denom, atos(1)))))
}

// A minimum above the validator's own stake would let it top up past the 20%
// limit later, so the upgrade lowers it.
func TestUpgradeLowersUnbackedMinSelfDelegation(t *testing.T) {
	kr := testkeyring.New(1)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	disableFloor(t, nw)
	ctx := nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	vals[0].MinSelfDelegation = atos(5000)
	require.NoError(t, nw.App.StakingKeeper.SetValidator(ctx, vals[0]))

	upgradeWithCurrentValidators(t, nw) // gives each validator 100 of its own stake
	addr, err := sdk.ValAddressFromBech32(vals[0].OperatorAddress)
	require.NoError(t, err)
	after, err := nw.App.StakingKeeper.GetValidator(ctx, addr)
	require.NoError(t, err)
	require.Equal(t, atos(100).String(), after.MinSelfDelegation.String())
}
