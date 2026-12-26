package app_test

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	hlpdtypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/02_post_dispatch/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/app"
	"github.com/atoshi-chain/atoshi/v20/app/upgrades/v21_2"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	"github.com/atoshi-chain/atoshi/v20/x/evm/statedb"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func securitySetup(t *testing.T) (*app.Atoshi, sdk.Context, testkeyring.Keyring, string) {
	t.Helper()
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	for i := 0; i < 3; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(nw.GetBaseDenom(), atos(50_000)))))
	}
	tp := nw.App.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, nw.App.TokenomicsKeeper.SetParams(ctx, tp))
	return nw.App, ctx, kr, nw.GetBaseDenom()
}

func runMsg(a *app.Atoshi, ctx sdk.Context, msg sdk.Msg) error {
	_, err := a.MsgServiceRouter().Handler(msg)(ctx, msg)
	return err
}

func createValidator(t *testing.T, a *app.Atoshi, ctx sdk.Context, op sdk.AccAddress, denom string) (sdk.ValAddress, sdk.ConsAddress) {
	t.Helper()
	pk := ed25519.GenPrivKey().PubKey()
	msg, err := stakingtypes.NewMsgCreateValidator(sdk.ValAddress(op).String(), pk,
		sdk.NewCoin(denom, atos(1000)), stakingtypes.Description{Moniker: "v"},
		stakingtypes.NewCommissionRates(math.LegacyNewDecWithPrec(5, 2), math.LegacyNewDecWithPrec(20, 2), math.LegacyNewDecWithPrec(1, 2)), math.OneInt())
	require.NoError(t, err)
	require.NoError(t, runMsg(a, ctx, msg))
	return sdk.ValAddress(op), sdk.ConsAddress(pk.Address())
}

// A validator operator whose withdraw address cannot be paid must not make
// slashing fail: an error there is an error in BeginBlock, which halts the chain.
func TestSlashingSurvivesUnpayableWithdrawAddress(t *testing.T) {
	escrow := transfertypes.GetEscrowAddress(transfertypes.PortID, "channel-0")
	contract := sdk.AccAddress(common.HexToAddress("0x00000000000000000000000000000000000c0de1").Bytes())

	for name, withdrawTo := range map[string]sdk.AccAddress{
		"IBC escrow refuses ATOX":               escrow,
		"contract refuses ATOX under the guard": contract,
	} {
		t.Run(name, func(t *testing.T) {
			a, ctx, kr, denom := securitySetup(t)
			op, del := kr.GetAccAddr(0), kr.GetAccAddr(2)
			valAddr, consAddr := createValidator(t, a, ctx, op, denom)
			_, err := a.StakingKeeper.EndBlocker(ctx)
			require.NoError(t, err)
			require.NoError(t, runMsg(a, ctx, stakingtypes.NewMsgDelegate(del.String(), valAddr.String(), sdk.NewCoin(denom, atos(100)))))

			a.IBCKeeper.ChannelKeeper.SetChannel(ctx, transfertypes.PortID, "channel-0", channeltypes.Channel{
				State: channeltypes.OPEN, Ordering: channeltypes.UNORDERED,
				Counterparty: channeltypes.NewCounterparty(transfertypes.PortID, "channel-0"), ConnectionHops: []string{"connection-0"}, Version: transfertypes.Version,
			})
			code := []byte{0x60, 0x00}
			acct := statedb.NewEmptyAccount()
			acct.CodeHash = crypto.Keccak256(code)
			require.NoError(t, a.EvmKeeper.SetAccount(ctx, common.BytesToAddress(contract), *acct))
			a.EvmKeeper.SetCode(ctx, acct.CodeHash, code)
			a.EvmKeeper.SetNativeContractTransferRestricted(ctx, true)
			require.NoError(t, runMsg(a, ctx, distrtypes.NewMsgSetWithdrawAddress(op, withdrawTo)))

			later := ctx.WithBlockHeight(ctx.BlockHeight() + 2).WithBlockTime(ctx.BlockTime().Add(time.Second))
			require.NoError(t, a.AtoxKeeper.MintAtoxToModule(later, distrtypes.ModuleName, atos(5)))
			val, err := a.StakingKeeper.GetValidator(later, valAddr)
			require.NoError(t, err)
			require.NoError(t, a.DistrKeeper.AllocateTokensToValidator(later, val,
				sdk.NewDecCoins(sdk.NewDecCoin(atoshitypes.AtoxBaseDenom, atos(5)))))

			// Inside a tx nothing changes: the withdrawal fails and the address stays.
			inTx, _ := later.WithTxBytes([]byte{1}).CacheContext()
			require.Error(t, runMsg(a, inTx, stakingtypes.NewMsgUndelegate(op.String(), valAddr.String(), sdk.NewCoin(denom, atos(1)))))

			opBefore, err := a.StakingKeeper.GetDelegation(later, op, valAddr)
			require.NoError(t, err)
			delBefore, err := a.StakingKeeper.GetDelegation(later, del, valAddr)
			require.NoError(t, err)
			_, err = a.StakingKeeper.Slash(later, consAddr, ctx.BlockHeight(), 1000, math.LegacyNewDecWithPrec(1, 2))
			require.NoError(t, err, "slashing must not depend on where the operator wants rewards sent")

			opAfter, err := a.StakingKeeper.GetDelegation(later, op, valAddr)
			require.NoError(t, err)
			delAfter, err := a.StakingKeeper.GetDelegation(later, del, valAddr)
			require.NoError(t, err)
			require.True(t, opAfter.Shares.LT(opBefore.Shares), "the operator must still be slashed")
			require.Equal(t, delBefore.Shares, delAfter.Shares, "delegators are never slashed")
			require.True(t, a.AtoxKeeper.AtoxBalance(later, op).IsPositive(), "rewards go to the operator instead")
			withdraw, err := a.DistrKeeper.GetDelegatorWithdrawAddr(later, op)
			require.NoError(t, err)
			require.Equal(t, op, withdraw)
		})
	}
}

// The energy snapshot must follow staked ATOS through a whole unbonding, or the
// coins count twice once they are back in the wallet.
func TestEnergySnapshotFollowsUnbonding(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	ctx = ctx.WithBlockHeight(100)
	del := kr.GetAccAddr(2)
	vals, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	val := vals[0].OperatorAddress

	check := func(ctx sdk.Context, step string, staked math.Int) {
		t.Helper()
		acct := a.EnergyKeeper.GetEnergyAccount(ctx, del)
		require.Equal(t, staked.String(), acct.StakedSnapshot.String(), step)
		require.Equal(t, a.EnergyKeeper.EligibleBalance(ctx, del).String(), acct.LastBalanceSnapshot.String(), step)
	}

	require.NoError(t, runMsg(a, ctx, stakingtypes.NewMsgDelegate(del.String(), val, sdk.NewCoin(denom, atos(100)))))
	check(ctx, "delegate", atos(100))
	require.NoError(t, runMsg(a, ctx, stakingtypes.NewMsgUndelegate(del.String(), val, sdk.NewCoin(denom, atos(60)))))
	check(ctx, "partial undelegate", atos(100))
	require.NoError(t, runMsg(a, ctx, stakingtypes.NewMsgCancelUnbondingDelegation(del.String(), val, ctx.BlockHeight(), sdk.NewCoin(denom, atos(10)))))
	check(ctx, "cancel part of the unbonding", atos(100))

	unbonding, err := a.StakingKeeper.UnbondingTime(ctx)
	require.NoError(t, err)
	done := ctx.WithBlockTime(ctx.BlockTime().Add(unbonding + time.Second))
	_, err = a.EndBlocker(done)
	require.NoError(t, err)
	left, err := a.StakingKeeper.GetDelegatorUnbonding(done, del)
	require.NoError(t, err)
	require.True(t, left.IsZero(), "the unbonding must have completed")
	check(done, "unbonding completed", atos(50))
}

// Paying an interchain gas paymaster in ATOX and claiming it out was a transfer
// without the transfer fee.
func TestAtoxCannotPayInterchainGas(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	from, to := kr.GetAccAddr(0), kr.GetAccAddr(1)
	require.NoError(t, a.AtoxKeeper.MintAtox(ctx, from, atos(100)))

	pay := func(payDenom string) error {
		create := &hlpdtypes.MsgCreateIgp{Owner: to.String(), Denom: payDenom}
		res, err := a.MsgServiceRouter().Handler(create)(ctx, create)
		require.NoError(t, err)
		var igp hlpdtypes.MsgCreateIgpResponse
		require.NoError(t, a.AppCodec().Unmarshal(res.Data, &igp))
		return runMsg(a, ctx, &hlpdtypes.MsgPayForGas{
			Sender: from.String(), IgpId: igp.Id, DestinationDomain: 1, GasLimit: math.OneInt(), Amount: sdk.NewCoin(payDenom, atos(10)),
		})
	}
	require.ErrorContains(t, pay(atoshitypes.AtoxBaseDenom), "cannot be paid in atox")
	require.NoError(t, pay(denom), "ATOS must still work")
}

// Module accounts are created on first use. Neither the EVM nor a plain transfer
// may put an ordinary account at one of those addresses first.
func TestModuleAddressesAreReserved(t *testing.T) {
	a, ctx, _, _ := securitySetup(t)
	for _, name := range []string{"slash_pool", "warp"} {
		addr := authtypes.NewModuleAddress(name)
		require.True(t, a.BlockedAddrs()[addr.String()], name)
		require.Nil(t, a.AccountKeeper.GetAccount(ctx, addr), name)

		evmAddr := common.BytesToAddress(addr)
		acct := statedb.NewEmptyAccount()
		require.Error(t, a.EvmKeeper.SetAccount(ctx, evmAddr, *acct), name)
		require.Error(t, a.EvmKeeper.SetBalance(ctx, evmAddr, math.OneInt().BigInt()), name)
		require.Nil(t, a.AccountKeeper.GetAccount(ctx, addr), name)
	}
}

func TestUpgradeV21_2_StateFixes(t *testing.T) {
	a, ctx, kr, denom := securitySetup(t)
	ctx = ctx.WithBlockHeight(100)

	// Somebody already sent coins to slash_pool, which made a plain account.
	slashPool := authtypes.NewModuleAddress("slash_pool")
	a.AccountKeeper.SetAccount(ctx, a.AccountKeeper.NewAccountWithAddress(ctx, slashPool))
	number := a.AccountKeeper.GetAccount(ctx, slashPool).GetAccountNumber()
	require.NoError(t, a.BankKeeper.SendCoins(ctx, kr.GetAccAddr(0), slashPool, sdk.NewCoins(sdk.NewCoin(denom, atos(1)))))
	require.Panics(t, func() { a.AccountKeeper.GetModuleAccount(ctx, "slash_pool") }, "this is what the upgrade would have run into")

	// A snapshot left too high by an unbonding that completed before the upgrade.
	stale := a.EnergyKeeper.Settle(ctx, kr.GetAccAddr(1))
	want := a.EnergyKeeper.EligibleBalance(ctx, kr.GetAccAddr(1))
	stale.StakedSnapshot = atos(1_000_000)
	stale.LastBalanceSnapshot = want.Add(atos(1_000_000))
	a.EnergyKeeper.SetEnergyAccount(ctx, stale)

	vals, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	var operators []string
	for _, v := range vals {
		operators = append(operators, v.OperatorAddress)
	}
	validatorpolicytypes.SetChainAdmissions(ctx.ChainID(), operators)

	require.True(t, a.UpgradeKeeper.HasHandler(v21_2.UpgradeName))
	require.NoError(t, a.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: v21_2.UpgradeName, Height: ctx.BlockHeight()}))

	for name, perms := range app.GetMaccPerms() {
		acc, ok := a.AccountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(name)).(sdk.ModuleAccountI)
		require.True(t, ok, name)
		require.Equal(t, name, acc.GetName())
		require.ElementsMatch(t, perms, acc.GetPermissions(), name)
	}
	pool := a.AccountKeeper.GetModuleAccount(ctx, "slash_pool")
	require.Equal(t, number, pool.GetAccountNumber())
	require.Equal(t, atos(1).String(), a.BankKeeper.GetBalance(ctx, slashPool, denom).Amount.String())

	fixed := a.EnergyKeeper.GetEnergyAccount(ctx, kr.GetAccAddr(1))
	require.True(t, fixed.StakedSnapshot.IsZero())
	require.Equal(t, want.String(), fixed.LastBalanceSnapshot.String())
}
