// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)

package app

import (
	storetypes "cosmossdk.io/store/types"
	evidencetypes "cosmossdk.io/x/evidence/types"
	"cosmossdk.io/x/feegrant"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	epochstypes "github.com/atoshi-chain/atoshi/v20/x/epochs/types"
	erc20types "github.com/atoshi-chain/atoshi/v20/x/erc20/types"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
	feemarkettypes "github.com/atoshi-chain/atoshi/v20/x/feemarket/types"
	inflationtypes "github.com/atoshi-chain/atoshi/v20/x/inflation/v1/types"
	hlcoretypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/types"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	consensusparamtypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	ratelimittypes "github.com/cosmos/ibc-apps/modules/rate-limiting/v8/types"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	icahosttypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/host/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"

	atoxtypes "github.com/atoshi-chain/atoshi/v20/x/atox/types"
	batypes "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
	energytypes "github.com/atoshi-chain/atoshi/v20/x/energy/types"
	oracletypes "github.com/atoshi-chain/atoshi/v20/x/oracle/types"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
	vestingtypes "github.com/atoshi-chain/atoshi/v20/x/vesting/types"
)

// StoreKeys returns the application store keys,
// the EVM transient store keys and the memory store keys
func StoreKeys() (
	map[string]*storetypes.KVStoreKey,
	map[string]*storetypes.MemoryStoreKey,
	map[string]*storetypes.TransientStoreKey,
) {
	storeKeys := []string{
		// SDK keys
		authtypes.StoreKey, banktypes.StoreKey, stakingtypes.StoreKey,
		distrtypes.StoreKey, slashingtypes.StoreKey,
		govtypes.StoreKey, paramstypes.StoreKey, upgradetypes.StoreKey,
		evidencetypes.StoreKey, capabilitytypes.StoreKey, consensusparamtypes.StoreKey,
		feegrant.StoreKey, authzkeeper.StoreKey,
		// ibc keys
		ibcexported.StoreKey, ibctransfertypes.StoreKey,
		// ica keys
		icahosttypes.StoreKey,
		// ibc rate-limit keys
		ratelimittypes.StoreKey,
		// ethermint keys
		evmtypes.StoreKey, feemarkettypes.StoreKey,
		// evmos keys
		inflationtypes.StoreKey, erc20types.StoreKey,
		epochstypes.StoreKey, vestingtypes.StoreKey,
		// atoshi custom keys
		oracletypes.StoreKey, tokenomicstypes.StoreKey, energytypes.StoreKey,
		atoxtypes.StoreKey,
		// hyperlane: x/core owns this store; its ISM and post-dispatch
		// sub-keepers share the same KVStoreService. x/warp holds collateral
		// and synthetic token definitions plus enrolled remote routers.
		hlcoretypes.ModuleName,
		hlwarptypes.ModuleName,
		batypes.StoreKey,
		validatorpolicytypes.StoreKey,
	}

	keys := storetypes.NewKVStoreKeys(storeKeys...)

	// Add the EVM transient store key
	tkeys := storetypes.NewTransientStoreKeys(paramstypes.TStoreKey, evmtypes.TransientKey, feemarkettypes.TransientKey)
	memKeys := storetypes.NewMemoryStoreKeys(capabilitytypes.MemStoreKey)

	return keys, memKeys, tkeys
}
