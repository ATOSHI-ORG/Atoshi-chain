package cosmos_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/stretchr/testify/require"

	cosmosante "github.com/atoshi-chain/atoshi/v20/app/ante/cosmos"
)

type timeoutTx struct {
	sdk.Tx
	height uint64
}

func (t timeoutTx) GetTimeoutHeight() uint64 { return t.height }

func TestMempoolTimeoutHeight(t *testing.T) {
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }
	at := sdk.Context{}.WithBlockHeight(100)

	for _, tc := range []struct {
		name     string
		ctx      sdk.Context
		timeout  uint64
		simulate bool
		rejected bool
	}{
		{"no timeout", at.WithIsCheckTx(true), 0, false, false},
		{"expires with the last block", at.WithIsCheckTx(true), 100, false, true},
		{"same, on recheck", at.WithIsReCheckTx(true), 100, false, true},
		{"can still make the next block", at.WithIsCheckTx(true), 101, false, false},
		{"in the block itself", at, 100, false, false},
		{"simulation", at.WithIsCheckTx(true), 100, true, false},
		{"before the first block", sdk.Context{}.WithIsCheckTx(true), 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cosmosante.MempoolTimeoutHeightDecorator{}.AnteHandle(tc.ctx, timeoutTx{height: tc.timeout}, tc.simulate, next)
			if tc.rejected {
				require.ErrorIs(t, err, errortypes.ErrTxTimeoutHeight)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
