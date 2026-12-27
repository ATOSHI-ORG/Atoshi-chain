package ante_test

import (
	"math/big"
	"testing"

	"cosmossdk.io/math"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// multi signs one tx holding a transfer per entry of gases.
func (s *evmEnergySuite) multi(t *testing.T, i int, price *big.Int, gases ...uint64) []byte {
	t.Helper()
	nonce := s.nw.App.EvmKeeper.GetNonce(s.nw.GetContext(), s.kr.GetAddr(i))
	var msgs []sdk.Msg
	total, fee := uint64(0), math.ZeroInt()
	for n, g := range gases {
		m, err := s.tf.GenerateSignedMsgEthereumTx(s.kr.GetPrivKey(i), evmtypes.EvmTxArgs{
			Nonce: nonce + uint64(n), To: &s.token, Input: s.pack(t, "transfer", s.kr.GetAddr(2), big.NewInt(1)),
			GasLimit: g, GasPrice: price,
		})
		require.NoError(t, err)
		m.From = ""
		msgs = append(msgs, &m)
		total += g
		fee = fee.Add(math.NewIntFromBigInt(price).Mul(math.NewIntFromUint64(g)))
	}
	b := s.nw.App.GetTxConfig().NewTxBuilder()
	require.NoError(t, b.SetMsgs(msgs...))
	opt, err := codectypes.NewAnyWithValue(&evmtypes.ExtensionOptionsEthereumTx{})
	require.NoError(t, err)
	b.(interface{ SetExtensionOptions(...*codectypes.Any) }).SetExtensionOptions(opt)
	b.SetGasLimit(total)
	b.SetFeeAmount(sdk.NewCoins(sdk.NewCoin(s.nw.GetBaseDenom(), fee)))
	bz, err := s.nw.App.GetTxConfig().TxEncoder()(b.GetTx())
	require.NoError(t, err)
	return bz
}

// Two transfers in one tx used to have the gas energy paid for refunded in ATOS,
// out of the fees other senders had paid in the same block.
func TestEVMEnergyDoesNotPayForSeveralMessages(t *testing.T) {
	s := newEVMEnergySuite(t, true, 150_000)
	acct := s.account(0)
	acct.TxEnergyAccrued = 150_000
	s.nw.App.EnergyKeeper.SetEnergyAccount(s.nw.GetContext(), acct)

	// Someone else's fee, there to be taken.
	to := common.HexToAddress("0x00000000000000000000000000000000000abcde")
	other, err := s.tf.GenerateSignedEthTx(s.kr.GetPrivKey(1), evmtypes.EvmTxArgs{
		To: &to, Input: make([]byte, 1), GasLimit: 1_000_000, GasPrice: big.NewInt(100_000_000_000_000),
	})
	require.NoError(t, err)
	otherBz, err := s.tf.EncodeTx(other)
	require.NoError(t, err)

	price := big.NewInt(200_000_000_000_000)
	bz := s.multi(t, 0, price, 140_000, 60_000)
	before := s.atos(0)
	block, err := s.nw.NextBlockWithTxs(otherBz, bz)
	require.NoError(t, err)
	res := block.TxResults[1]
	require.Zero(t, res.Code, res.Log)

	paid := before.Sub(s.atos(0))
	require.Equal(t, math.NewIntFromBigInt(price).MulRaw(res.GasUsed).String(), paid.String(), "the sender pays for all gas used")
	require.GreaterOrEqual(t, s.account(0).TxEnergyAccrued, uint64(150_000), "energy is untouched")
}
