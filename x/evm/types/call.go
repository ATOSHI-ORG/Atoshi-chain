// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)
package types

type CallType int

const (
	// RPC call type is used on requests to eth_estimateGas rpc API endpoint
	RPC CallType = iota + 1
	// Internal call type is used in case of smart contract methods calls
	Internal
)

// MaxPrecompileCalls is the maximum number of precompile
// calls within a transaction. We want to limit this because
// for each precompile tx we're creating a cached context
const MaxPrecompileCalls uint64 = 7

// Limits on the logs one EVM message may retain (GHSA-7cxm-ggr3-5j9j). Logs are
// kept in memory, copied into events and stored, so without a cap one cheap tx
// can exhaust the memory of every node that executes it.
const (
	MaxLogsPerTx         = 65_536
	MaxLogDataBytesPerTx = 4 * 1024 * 1024
)
