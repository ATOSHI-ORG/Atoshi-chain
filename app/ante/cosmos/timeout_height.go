package cosmos

import (
	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
)

// MempoolTimeoutHeightDecorator keeps a tx out of the mempool once its timeout
// height has been reached.
//
// CheckTx runs at the last committed height, but the tx can execute in the next
// block at the earliest. The SDK compares with the former, so a tx that is sure
// to expire was accepted, reserved its gas in a block and then failed before the
// fee was charged: blocks could be filled for free. This is GHSA-m5cv-cwvp-25hg,
// which the SDK fixed in v0.53.9 but not in the v0.50 line.
type MempoolTimeoutHeightDecorator struct{}

func (MempoolTimeoutHeightDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if t, ok := tx.(ante.TxWithTimeoutHeight); ok && !simulate && (ctx.IsCheckTx() || ctx.IsReCheckTx()) {
		timeout := t.GetTimeoutHeight()
		height := uint64(ctx.BlockHeight()) //nolint:gosec // G115: heights are never negative
		if timeout > 0 && height >= timeout {
			return ctx, errorsmod.Wrapf(errortypes.ErrTxTimeoutHeight,
				"next block height: %d, timeout height: %d", height+1, timeout)
		}
	}
	return next(ctx, tx, simulate)
}
