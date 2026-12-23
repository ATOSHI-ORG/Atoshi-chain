package cosmos_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	cosmosante "github.com/atoshi-chain/atoshi/v20/app/ante/cosmos"
)

const nativeDenom = "liao"

func runV2(t *testing.T, msgs ...sdk.Msg) error {
	t.Helper()
	d := cosmosante.RejectAtoxIBCDecorator{AtoxDenom: atoxDenom, NativeDenom: nativeDenom}
	reached := false
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
		reached = true
		return ctx, nil
	}
	_, err := d.AnteHandle(sdk.Context{}, stubTx{msgs: msgs}, false, next)
	if err == nil {
		require.True(t, reached)
	}
	return err
}

// V2: native ATOS may only leave through x/bridgeadapter (quota + rate limits).
// An IBC transfer would bypass both, and channels are permissionless.
func TestRejectIBC_V2_BlocksNativeAtos(t *testing.T) {
	require.ErrorContains(t, runV2(t, transferMsg(nativeDenom)), "only leave this chain through the bridge adapter")
	require.ErrorContains(t, runV2(t, transferMsg(atoxDenom)), "cannot be transferred over IBC")
}

func TestRejectIBC_V2_SeesNativeAtosThroughAuthz(t *testing.T) {
	err := runV2(t, execMsg(t, execMsg(t, transferMsg(nativeDenom))))
	require.ErrorContains(t, err, "only leave this chain through the bridge adapter")
}

func TestRejectIBC_V2_AllowsOtherDenomsAndBankSends(t *testing.T) {
	require.NoError(t, runV2(t, transferMsg("hyperlane/0x726f757465725f61707000000000000000000000000000020000000000000001")))
	require.NoError(t, runV2(t, transferMsg("ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2")))
	require.NoError(t, runV2(t, &banktypes.MsgSend{
		Amount: sdk.NewCoins(sdk.NewInt64Coin(nativeDenom, 100)),
	}), "ordinary ATOS bank sends stay unaffected")
}
