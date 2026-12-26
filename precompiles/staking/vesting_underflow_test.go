package staking_test

import (
	"math/big"
	"testing"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkvesting "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/precompiles/authorization"
	"github.com/atoshi-chain/atoshi/v20/precompiles/staking"
	"github.com/atoshi-chain/atoshi/v20/precompiles/staking/testdata"
	commonfactory "github.com/atoshi-chain/atoshi/v20/testutil/integration/common/factory"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/factory"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
	vestingtypes "github.com/atoshi-chain/atoshi/v20/x/vesting/types"
)

// GHSA-7g4w-cg88-2cq2: a vesting account delegates more than its spendable
// balance through a contract. Where the StateDB models only the spendable part,
// the write-back wraps to ~2^256 and mints. Here it models the whole balance,
// so the account must end with exactly total-delegated-fees and the supply must
// stay flat.
//
// ClawbackVestingAccount is the only vesting type covered because it is the
// only one the chain can store: the SDK ones are not in the interface registry.
// Everything goes through real transactions; keeper writes made between blocks
// are dropped at the next commit.
func TestVestingDelegationDoesNotUnderflow(t *testing.T) {
	atos := func(n int64) math.Int { return math.NewInt(n).MulRaw(1e18) }
	locked, free, delegated := atos(100), atos(10), atos(60)
	gasPrice := big.NewInt(1e9)

	s := new(PrecompileTestSuite)
	s.SetT(t)
	s.SetupTest()
	nw, app := s.network, s.network.App
	funder, user := s.keyring.GetKey(0), s.keyring.GetKey(1)
	coins := sdk.NewCoins(sdk.NewCoin(s.bondDenom, locked))
	bal := func() math.Int {
		return app.BankKeeper.GetBalance(nw.GetContext(), user.AccAddr, s.bondDenom).Amount
	}
	spendable := func() math.Int {
		return app.BankKeeper.SpendableCoin(nw.GetContext(), user.AccAddr, s.bondDenom).Amount
	}
	cosmosTx := func(key testkeyring.Key, msg sdk.Msg) {
		price := math.NewIntFromBigInt(gasPrice)
		gas := uint64(1_000_000)
		res, err := s.factory.ExecuteCosmosTx(key.Priv, commonfactory.CosmosTxArgs{Msgs: []sdk.Msg{msg}, Gas: &gas, GasPrice: &price})
		require.NoError(t, err)
		require.True(t, res.IsOK(), res.Log)
		require.NoError(t, nw.NextBlock())
	}

	compiled, err := testdata.LoadStakingCallerContract()
	require.NoError(t, err)
	caller, err := s.factory.DeployContract(funder.Priv, evmtypes.EvmTxArgs{},
		factory.ContractDeploymentData{Contract: compiled})
	require.NoError(t, err)
	require.NoError(t, nw.NextBlock())

	// Fully vested, still locked: delegatable but not spendable.
	cosmosTx(user, banktypes.NewMsgSend(user.AccAddr, funder.AccAddr,
		sdk.NewCoins(sdk.NewCoin(s.bondDenom, bal().Sub(free)))))
	cosmosTx(user, vestingtypes.NewMsgCreateClawbackVestingAccount(funder.AccAddr, user.AccAddr, false))
	cosmosTx(funder, vestingtypes.NewMsgFundVestingAccount(funder.AccAddr, user.AccAddr,
		nw.GetContext().BlockTime().Add(-time.Hour),
		sdkvesting.Periods{{Length: 365 * 24 * 3600, Amount: coins}},
		sdkvesting.Periods{{Length: 1, Amount: coins}}))

	_, isVesting := app.AccountKeeper.GetAccount(nw.GetContext(), user.AccAddr).(*vestingtypes.ClawbackVestingAccount)
	require.True(t, isVesting)
	require.True(t, spendable().LTE(free))
	require.True(t, delegated.GT(spendable()), "the attack needs amount > spendable")
	require.Equal(t, bal().BigInt(), app.EvmKeeper.GetAccount(nw.GetContext(), user.Addr).Balance,
		"the StateDB must model the whole balance, not the spendable part")

	// The account opts in with a real approve, then calls through the contract.
	precompileAddr := s.precompile.Address()
	res, err := s.factory.ExecuteContractCall(user.Priv,
		evmtypes.EvmTxArgs{To: &precompileAddr, GasPrice: gasPrice, GasLimit: 1_000_000},
		factory.CallArgs{
			ContractABI: s.precompile.ABI, MethodName: authorization.ApproveMethod,
			Args: []interface{}{caller, delegated.BigInt(), []string{staking.DelegateMsg}},
		})
	require.NoError(t, err)
	require.True(t, res.IsOK(), res.Log)
	require.NoError(t, nw.NextBlock())

	val, err := sdk.ValAddressFromBech32(nw.GetValidators()[0].OperatorAddress)
	require.NoError(t, err)
	shares := func() math.Int {
		del, err := app.StakingKeeper.GetDelegation(nw.GetContext(), user.AccAddr, val)
		if err != nil {
			return math.ZeroInt()
		}
		return del.Shares.TruncateInt()
	}

	before, sharesBefore := bal(), shares()
	supply := app.BankKeeper.GetSupply(nw.GetContext(), s.bondDenom).Amount
	res, err = s.factory.ExecuteContractCall(user.Priv,
		evmtypes.EvmTxArgs{To: &caller, GasPrice: gasPrice, GasLimit: 1_000_000},
		factory.CallArgs{
			ContractABI: compiled.ABI, MethodName: "testDelegate",
			Args: []interface{}{user.Addr, val.String(), delegated.BigInt()},
		})
	require.NoError(t, err)
	require.True(t, res.IsOK(), res.Log)
	require.NoError(t, nw.NextBlock())

	t.Logf("before=%s after=%s shares %s -> %s", before, bal(), sharesBefore, shares())
	require.True(t, shares().GT(sharesBefore), "the delegation must have gone through")
	fee := before.Sub(delegated).Sub(bal())
	require.False(t, fee.IsNegative())
	require.True(t, fee.LTE(math.NewInt(1e15)), "only gas may be missing, got %s", fee)
	require.Equal(t, supply, app.BankKeeper.GetSupply(nw.GetContext(), s.bondDenom).Amount)
}
