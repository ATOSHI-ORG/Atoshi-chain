package statedb_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/x/evm/statedb"
	"github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

func TestAddLogLimits(t *testing.T) {
	newDB := func() *statedb.StateDB { return statedb.New(sdk.Context{}, NewMockKeeper(), emptyTxConfig) }

	t.Run("number of logs", func(t *testing.T) {
		db := newDB()
		for i := 0; i < types.MaxLogsPerTx; i++ {
			db.AddLog(&ethtypes.Log{})
		}
		require.NoError(t, db.LogLimitError())
		db.AddLog(&ethtypes.Log{})
		require.Error(t, db.LogLimitError())
		require.Len(t, db.Logs(), types.MaxLogsPerTx)
	})

	t.Run("size of the data, reverted logs do not count", func(t *testing.T) {
		db := newDB()
		half := make([]byte, types.MaxLogDataBytesPerTx/2)
		db.AddLog(&ethtypes.Log{Data: half})
		snapshot := db.Snapshot()
		db.AddLog(&ethtypes.Log{Data: half})
		db.RevertToSnapshot(snapshot)
		db.AddLog(&ethtypes.Log{Data: half})
		require.NoError(t, db.LogLimitError())

		// the error outlives a revert of the call that caused it
		snapshot = db.Snapshot()
		db.AddLog(&ethtypes.Log{Data: []byte{1}})
		db.RevertToSnapshot(snapshot)
		require.Error(t, db.LogLimitError())
	})
}
