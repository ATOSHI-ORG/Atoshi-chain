package ante_test

import (
	"math/big"
	"testing"

	"cosmossdk.io/math"
	abcitypes "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	evmante "github.com/atoshi-chain/atoshi/v20/app/ante/evm"
	"github.com/atoshi-chain/atoshi/v20/contracts"
	commonfactory "github.com/atoshi-chain/atoshi/v20/testutil/integration/common/factory"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/factory"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/grpc"
	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	energytypes "github.com/atoshi-chain/atoshi/v20/x/energy/types"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// evmEnergySuite sends real transactions through FinalizeBlock, so the values
// the AnteHandler leaves for the EVM keeper and the PostHandler travel the way
// they do on chain.
type evmEnergySuite struct {
	nw    *network.UnitTestNetwork
	tf    factory.TxFactory
	kr    testkeyring.Keyring
	token common.Address
}

const transferGas = uint64(100_000)

var testGasPrice = big.NewInt(2_000_000_000)

// Key 0 deploys the token and holds 100,000 ATOS and `energy`; key 1 holds
// 100,000 ATOS and 150,000 energy; key 2 holds nothing.
func newEVMEnergySuite(t *testing.T, enabled bool, energy uint64, edit ...func(*energytypes.Params)) *evmEnergySuite {
	t.Helper()
	kr := testkeyring.New(3)
	gs := energytypes.DefaultGenesisState()
	gs.Params.EvmErc20TransferEnabled = enabled
	for _, f := range edit {
		f(&gs.Params)
	}
	for i, e := range []uint64{energy, 150_000} {
		acct := energytypes.NewEnergyAccount(kr.GetAccAddr(i).String())
		acct.TxEnergyAccrued = e
		gs.Accounts = append(gs.Accounts, acct)
	}
	nw := network.NewUnitTestNetwork(
		network.WithPreFundedAccounts(kr.GetAccAddr(0), kr.GetAccAddr(1)),
		network.WithCustomGenesis(network.CustomGenesisState{energytypes.ModuleName: gs}),
	)
	s := &evmEnergySuite{nw: nw, tf: factory.New(nw, grpc.NewIntegrationHandler(nw)), kr: kr}

	var err error
	s.token, err = s.tf.DeployContract(kr.GetPrivKey(0), evmtypes.EvmTxArgs{}, factory.ContractDeploymentData{
		Contract:        contracts.ERC20MinterBurnerDecimalsContract,
		ConstructorArgs: []interface{}{"Meme", "MEME", uint8(18)},
	})
	require.NoError(t, err)
	require.NoError(t, nw.NextBlock())
	s.setTokens(t, 0, 1000)
	return s
}

func (s *evmEnergySuite) setTokens(t *testing.T, to int, amount int64) {
	t.Helper()
	_, err := s.tf.ExecuteEthTx(s.kr.GetPrivKey(0), evmtypes.EvmTxArgs{
		To: &s.token, Input: s.pack(t, "mint", s.kr.GetAddr(to), big.NewInt(amount)),
	})
	require.NoError(t, err)
	require.NoError(t, s.nw.NextBlock())
}

func (s *evmEnergySuite) pack(t *testing.T, method string, args ...interface{}) []byte {
	t.Helper()
	bz, err := contracts.ERC20MinterBurnerDecimalsContract.ABI.Pack(method, args...)
	require.NoError(t, err)
	return bz
}

func (s *evmEnergySuite) atos(i int) math.Int {
	return s.nw.App.BankKeeper.GetBalance(s.nw.GetContext(), s.kr.GetAccAddr(i), s.nw.GetBaseDenom()).Amount
}

func (s *evmEnergySuite) account(i int) energytypes.EnergyAccount {
	return s.nw.App.EnergyKeeper.GetEnergyAccount(s.nw.GetContext(), s.kr.GetAccAddr(i))
}

func (s *evmEnergySuite) tokens(t *testing.T, i int) int64 {
	t.Helper()
	res, err := s.nw.App.EvmKeeper.CallEVM(s.nw.GetContext(), contracts.ERC20MinterBurnerDecimalsContract.ABI,
		s.kr.GetAddr(0), s.token, false, "balanceOf", s.kr.GetAddr(i))
	require.NoError(t, err)
	return new(big.Int).SetBytes(res.Ret).Int64()
}

type evmOutcome struct {
	res       *abcitypes.ExecTxResult
	atosSpent math.Int
	energy    uint64 // what the transaction cost in energy
}

// send delivers one legacy tx from key i in its own block. Energy is measured
// against what the account has once settled at that block's time.
func (s *evmEnergySuite) send(t *testing.T, i int, args evmtypes.EvmTxArgs) evmOutcome {
	t.Helper()
	if args.GasLimit == 0 {
		args.GasLimit = transferGas
	}
	if args.GasPrice == nil && args.GasFeeCap == nil {
		args.GasPrice = testGasPrice
	}
	tx, err := s.tf.GenerateSignedEthTx(s.kr.GetPrivKey(i), args)
	require.NoError(t, err)
	bz, err := s.tf.EncodeTx(tx)
	require.NoError(t, err)

	atos := s.atos(i)
	next := s.nw.GetContext()
	next, _ = next.WithBlockTime(next.BlockTime().Add(1e9)).CacheContext()
	before := s.nw.App.EnergyKeeper.Settle(next, s.kr.GetAccAddr(i))

	block, err := s.nw.NextBlockWithTxs(bz)
	require.NoError(t, err)
	require.Len(t, block.TxResults, 1)
	after := s.nw.App.EnergyKeeper.Settle(s.nw.GetContext(), s.kr.GetAccAddr(i))
	return evmOutcome{
		res:       block.TxResults[0],
		atosSpent: atos.Sub(s.atos(i)),
		energy: before.TxEnergyAccrued + before.DelegatedInUsable -
			after.TxEnergyAccrued - after.DelegatedInUsable,
	}
}

func (s *evmEnergySuite) transfer(t *testing.T, from, to int, amount int64) evmOutcome {
	t.Helper()
	return s.send(t, from, evmtypes.EvmTxArgs{
		To: &s.token, Input: s.pack(t, "transfer", s.kr.GetAddr(to), big.NewInt(amount)),
	})
}

func priceOf(gas uint64) math.Int {
	return math.NewIntFromBigInt(testGasPrice).Mul(math.NewIntFromUint64(gas))
}

func (o evmOutcome) gasUsed() uint64 { return uint64(o.res.GasUsed) }

func TestEVMEnergy_OffByDefault(t *testing.T) {
	require.False(t, energytypes.DefaultParams().EvmErc20TransferEnabled)

	s := newEVMEnergySuite(t, false, 150_000)
	out := s.transfer(t, 0, 2, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Equal(t, int64(10), s.tokens(t, 2))
	require.Zero(t, out.energy)
	require.Equal(t, priceOf(out.gasUsed()), out.atosSpent)
}

func TestEVMEnergy_PaysTheWholeTransfer(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000)
	// Twice: a refund of gas that was never paid in ATOS would show as a gain.
	for n := int64(1); n <= 2; n++ {
		out := s.transfer(t, 0, 2, 10)
		require.True(t, out.res.IsOK(), out.res.Log)
		require.Equal(t, 10*n, s.tokens(t, 2))
		require.True(t, out.atosSpent.IsZero(), "ATOS moved: %s", out.atosSpent)
		require.Less(t, out.gasUsed(), transferGas)
		require.Equal(t, out.gasUsed(), out.energy, "energy pays exactly the gas used")
	}
}

func TestEVMEnergy_ATOSPaysOnlyTheRest(t *testing.T) {
	const energy = 20_000
	s := newEVMEnergySuite(t, true, energy)
	out := s.transfer(t, 0, 2, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Zero(t, s.account(0).TxEnergyAccrued)
	require.GreaterOrEqual(t, out.energy, uint64(energy))
	require.Equal(t, priceOf(out.gasUsed()-out.energy), out.atosSpent)
}

// Energy covers the gas used but not the gas limit: the ATOS put down for the
// difference comes back in full, and so does the unused energy.
func TestEVMEnergy_UnusedShortfallComesBack(t *testing.T) {
	s := newEVMEnergySuite(t, true, 90_000)
	out := s.transfer(t, 0, 2, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Less(t, out.gasUsed(), uint64(90_000))
	require.True(t, out.atosSpent.IsZero(), "ATOS moved: %s", out.atosSpent)
	require.Equal(t, out.gasUsed(), out.energy)
}

func TestEVMEnergy_RevertedTransferStillCostsEnergy(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000)
	out := s.transfer(t, 0, 2, 1_000_000)
	require.Zero(t, s.tokens(t, 2))
	require.True(t, out.atosSpent.IsZero(), "ATOS moved: %s", out.atosSpent)
	require.Equal(t, out.gasUsed(), out.energy)
	require.NotZero(t, out.energy)
}

func TestEVMEnergy_OtherTxsPayInATOS(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000)
	to, holder := s.kr.GetAddr(2), s.kr.GetAddr(0)
	transfer := s.pack(t, "transfer", to, big.NewInt(1))
	for name, args := range map[string]evmtypes.EvmTxArgs{
		"approve":                {To: &s.token, Input: s.pack(t, "approve", to, big.NewInt(1))},
		"transferFrom":           {To: &s.token, Input: s.pack(t, "transferFrom", holder, to, big.NewInt(1))},
		"plain ATOS":             {To: &to, Amount: big.NewInt(1)},
		"transfer with ATOS":     {To: &s.token, Input: transfer, Amount: big.NewInt(1)},
		"transfer with a suffix": {To: &s.token, Input: append(append([]byte{}, transfer...), 0)},
	} {
		out := s.send(t, 0, args)
		require.Zero(t, out.energy, name)
		require.True(t, out.atosSpent.GTE(priceOf(out.gasUsed())), name)
	}
}

// The subsidized list is about Cosmos msgs. Naming the Ethereum msg there must
// not make transfers free.
func TestEVMEnergy_SubsidizedListDoesNotApply(t *testing.T) {
	s := newEVMEnergySuite(t, true, 0, func(p *energytypes.Params) {
		p.SubsidizedMsgTypeUrls = append(p.SubsidizedMsgTypeUrls, sdk.MsgTypeURL(&evmtypes.MsgEthereumTx{}))
	})
	out := s.transfer(t, 0, 2, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Equal(t, priceOf(out.gasUsed()-out.energy), out.atosSpent)
	require.True(t, out.atosSpent.IsPositive())
}

func TestEVMEnergy_GlobalSwitchWins(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000, func(p *energytypes.Params) { p.EnergyEnabled = false })
	out := s.transfer(t, 0, 2, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Equal(t, priceOf(out.gasUsed()), out.atosSpent)
}

// A holder of the token without any ATOS can move it on lent energy, and is
// refused once that energy no longer covers the gas limit.
func TestEVMEnergy_LentEnergyWorksWithoutATOS(t *testing.T) {
	s := newEVMEnergySuite(t, true, 0)
	s.setTokens(t, 2, 100)
	gas := uint64(300_000)
	res, err := s.tf.ExecuteCosmosTx(s.kr.GetPrivKey(1), commonfactory.CosmosTxArgs{
		Msgs: []sdk.Msg{&energytypes.MsgDelegateEnergy{
			Delegator: s.kr.GetAccAddr(1).String(), Delegatee: s.kr.GetAccAddr(2).String(), Amount: 140_000,
		}},
		Gas: &gas,
	})
	require.NoError(t, err)
	require.True(t, res.IsOK(), res.Log)
	require.NoError(t, s.nw.NextBlock())
	require.True(t, s.atos(2).IsZero())

	out := s.transfer(t, 2, 0, 10)
	require.True(t, out.res.IsOK(), out.res.Log)
	require.Equal(t, int64(90), s.tokens(t, 2))
	require.Equal(t, out.gasUsed(), out.energy)
	require.True(t, s.atos(2).IsZero(), "no ATOS may appear: %s", s.atos(2))

	left := s.account(2).DelegatedInUsable
	require.Less(t, left, transferGas)
	out = s.transfer(t, 2, 0, 10)
	require.False(t, out.res.IsOK())
	require.Contains(t, out.res.Log, "insufficient funds")
	require.Equal(t, int64(90), s.tokens(t, 2))
	require.Equal(t, left, s.account(2).DelegatedInUsable, "a refused tx costs nothing")
}

// Claiming to be someone else must not spend their energy.
func TestEVMEnergy_ForgedSenderCostsNothing(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000)
	msg, err := s.tf.GenerateSignedMsgEthereumTx(s.kr.GetPrivKey(1), evmtypes.EvmTxArgs{
		To: &s.token, Input: s.pack(t, "transfer", s.kr.GetAddr(2), big.NewInt(1)),
		GasLimit: transferGas, GasPrice: testGasPrice,
	})
	require.NoError(t, err)
	builder := s.nw.App.GetTxConfig().NewTxBuilder()
	_, err = msg.BuildTx(builder, s.nw.GetBaseDenom())
	require.NoError(t, err)
	msg.From = s.kr.GetAddr(0).Hex() // BuildTx cleared it
	require.NoError(t, builder.SetMsgs(&msg))
	bz, err := s.nw.App.GetTxConfig().TxEncoder()(builder.GetTx())
	require.NoError(t, err)

	victim, atos, tokens := s.account(0), s.atos(0), s.tokens(t, 0)
	_, err = s.nw.NextBlockWithTxs(bz)
	require.NoError(t, err)
	require.Equal(t, victim, s.account(0))
	require.Equal(t, atos, s.atos(0))
	require.Equal(t, tokens, s.tokens(t, 0))
}

// The tip of gas paid with energy is never charged, so it must not buy priority.
func TestEVMEnergy_TipBuysNoPriority(t *testing.T) {
	for _, tc := range []struct {
		energy uint64
		share  int64 // percent of the priority that is really paid for
	}{{0, 100}, {150_000, 0}} {
		s := newEVMEnergySuite(t, true, tc.energy)
		tip := big.NewInt(1e15)
		tx, err := s.tf.GenerateSignedEthTx(s.kr.GetPrivKey(0), evmtypes.EvmTxArgs{
			To: &s.token, Input: s.pack(t, "transfer", s.kr.GetAddr(2), big.NewInt(1)),
			GasLimit: transferGas, GasTipCap: tip, GasFeeCap: new(big.Int).Mul(tip, big.NewInt(2)),
		})
		require.NoError(t, err)
		ctx, _ := s.nw.GetContext().WithIsCheckTx(true).CacheContext()
		newCtx, err := s.nw.App.AnteHandler()(ctx, tx, false)
		require.NoError(t, err)
		if tc.share == 0 {
			require.Zero(t, newCtx.Priority())
		} else {
			require.Positive(t, newCtx.Priority())
		}
	}
}

func TestIsERC20Transfer(t *testing.T) {
	to := common.HexToAddress("0x01")
	data := append([]byte{0xa9, 0x05, 0x9c, 0xbb}, make([]byte, 64)...)
	mk := func(to *common.Address, input []byte, amount *big.Int) evmtypes.TxData {
		td, err := evmtypes.UnpackTxData(evmtypes.NewTx(&evmtypes.EvmTxArgs{
			To: to, Input: input, Amount: amount, GasLimit: transferGas, GasPrice: testGasPrice,
		}).Data)
		require.NoError(t, err)
		return td
	}
	require.True(t, evmante.IsERC20Transfer(mk(&to, data, nil)))
	require.False(t, evmante.IsERC20Transfer(mk(nil, data, nil)))
	require.False(t, evmante.IsERC20Transfer(mk(&to, data[:67], nil)))
	require.False(t, evmante.IsERC20Transfer(mk(&to, nil, nil)))
	require.False(t, evmante.IsERC20Transfer(mk(&to, data, big.NewInt(1))))
}
