package keeper

import (
	"context"
	"math/big"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/store/prefix"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	"github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

var nativeGuardTrue = []byte{0x01}

// IsNativeContractTransferRestricted reports whether the protocol-level guard
// blocking native ATOS from entering non-whitelisted smart contracts is active.
func (k *Keeper) IsNativeContractTransferRestricted(ctx sdk.Context) bool {
	bz := ctx.KVStore(k.storeKey).Get(types.KeyPrefixNativeContractGuardEnabled)
	return len(bz) > 0 && bz[0] == 1
}

// SetNativeContractTransferRestricted enables or disables the protocol-level
// native ATOS contract-transfer restriction.
func (k *Keeper) SetNativeContractTransferRestricted(ctx sdk.Context, restricted bool) {
	store := ctx.KVStore(k.storeKey)
	if restricted {
		store.Set(types.KeyPrefixNativeContractGuardEnabled, nativeGuardTrue)
	} else {
		store.Delete(types.KeyPrefixNativeContractGuardEnabled)
	}
}

// IsNativeContractWhitelisted reports whether a contract address is explicitly
// allowed to receive/hold native ATOS while the contract guard is active.
func (k *Keeper) IsNativeContractWhitelisted(ctx sdk.Context, addr common.Address) bool {
	store := prefix.NewStore(ctx.KVStore(k.storeKey), types.KeyPrefixNativeContractWhitelist)
	bz := store.Get(addr.Bytes())
	return len(bz) > 0 && bz[0] == 1
}

// SetNativeContractWhitelist adds or removes a contract address from the native
// ATOS contract-transfer whitelist.
func (k *Keeper) SetNativeContractWhitelist(ctx sdk.Context, addr common.Address, allowed bool) {
	store := prefix.NewStore(ctx.KVStore(k.storeKey), types.KeyPrefixNativeContractWhitelist)
	if allowed {
		store.Set(addr.Bytes(), nativeGuardTrue)
	} else {
		store.Delete(addr.Bytes())
	}
}

// IterateNativeContractWhitelist walks every whitelisted contract address in
// store order. Used by genesis export so the whitelist survives a restart.
func (k *Keeper) IterateNativeContractWhitelist(ctx sdk.Context, cb func(addr common.Address) (stop bool)) {
	store := prefix.NewStore(ctx.KVStore(k.storeKey), types.KeyPrefixNativeContractWhitelist)
	iter := store.Iterator(nil, nil)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		if v := iter.Value(); len(v) == 0 || v[0] != 1 {
			continue
		}
		if cb(common.BytesToAddress(iter.Key())) {
			return
		}
	}
}

// hasContractCode reports whether addr currently has non-empty EVM bytecode stored.
func (k *Keeper) hasContractCode(ctx sdk.Context, addr common.Address) bool {
	return !types.IsEmptyCodeHash(k.GetCodeHash(ctx, addr).Bytes())
}

// ValidateNativeContractAccountUpdate enforces the native ATOS contract guard
// on every EVM StateDB account commit:
//   - Newly deployed contract (!prevIsContract && newIsContract): balance must
//     be zero. This blocks both CREATE/CREATE2 with msg.value > 0 AND
//     counterfactual pre-funding of a CREATE2 address prior to deployment.
//   - Existing contract (prevIsContract && newIsContract): balance must not
//     increase. This blocks CALL{value > 0}, WATOS/WETH9 deposits, and
//     SELFDESTRUCT force-sends while still letting any pre-existing dust be
//     withdrawn.
//   - EOAs (!newIsContract) and whitelisted contracts are unaffected.
//   - Pure ERC-20 / Meme token contracts and Uniswap pools with msg.value == 0
//     are 100% unaffected.
func (k *Keeper) ValidateNativeContractAccountUpdate(
	ctx sdk.Context,
	addr common.Address,
	newCodeHash []byte,
	newBalance *big.Int,
) error {
	// Guard reads run on an infinite gas meter: they are protocol bookkeeping,
	// and charging them would change the gas every EVM tx and precompile call
	// pays (StateDB commits happen inside precompile gas accounting).
	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if !k.IsNativeContractTransferRestricted(ctx) {
		return nil
	}
	if types.IsEmptyCodeHash(newCodeHash) {
		return nil
	}
	if k.IsNativeContractWhitelisted(ctx, addr) {
		return nil
	}

	bal := newBalance
	if bal == nil {
		bal = common.Big0
	}

	if !k.hasContractCode(ctx, addr) {
		// New contract creation (or counterfactual CREATE2 deployment).
		if bal.Sign() > 0 {
			return errorsmod.Wrapf(
				types.ErrNativeContractTransferForbidden,
				"cannot deploy non-whitelisted contract %s with positive native balance (%s)",
				addr.Hex(), bal.String(),
			)
		}
		return nil
	}

	// Existing contract: forbid any net increase in native ATOS balance.
	prevBal := k.bankWrapper.GetBalance(ctx, sdk.AccAddress(addr.Bytes()), types.GetEVMCoinDenom()).Amount.BigInt()
	if bal.Cmp(prevBal) > 0 {
		return errorsmod.Wrapf(
			types.ErrNativeContractTransferForbidden,
			"cannot transfer native ATOS into non-whitelisted contract %s",
			addr.Hex(),
		)
	}
	return nil
}

// NativeContractSendRestriction is a Cosmos x/bank SendRestrictionFn that
// blocks native ATOS from entering any non-whitelisted EVM smart contract via
// Cosmos-level paths (bank MsgSend, native WEVMOS/WATOS ERC-20 precompile
// transfer/transferFrom, authz MsgExec, bridge-in to a contract address, etc.),
// while leaving all non-ATOS coins (e.g. hyperlane/* Meme tokens, erc20/*
// tokens) and all EOA/module-account transfers completely unrestricted.
func (k *Keeper) NativeContractSendRestriction(
	ctx context.Context,
	_, toAddr sdk.AccAddress,
	amt sdk.Coins,
) (sdk.AccAddress, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	// Same reasoning as ValidateNativeContractAccountUpdate: this runs on every
	// bank send, so its reads must not alter the gas any transfer is charged.
	sdkCtx = sdkCtx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if !k.IsNativeContractTransferRestricted(sdkCtx) {
		return toAddr, nil
	}

	// Only EVM-length (20-byte) addresses can hold EVM bytecode; 32-byte module
	// accounts (staking pools, fee_collector, migration_pool, etc.) are never
	// EVM contracts.
	if len(toAddr) != common.AddressLength {
		return toAddr, nil
	}

	// Check whether this transfer carries a protocol-restricted coin: native
	// ATOS (liao / active EVM denom) or ATOX (aatox). ATOX has an ERC-20
	// precompile, so without this a user could transfer() it into a DEX pool
	// and open an ATOX market, which the V2 plan forbids just like ATOS.
	evmDenom := types.GetEVMCoinDenom()
	carriesNative := (evmDenom != "" && amt.AmountOf(evmDenom).IsPositive()) ||
		amt.AmountOf(atoshitypes.BaseDenom).IsPositive() ||
		amt.AmountOf(atoshitypes.AtoxBaseDenom).IsPositive()
	if !carriesNative {
		return toAddr, nil
	}

	toEth := common.BytesToAddress(toAddr.Bytes())
	if k.hasContractCode(sdkCtx, toEth) && !k.IsNativeContractWhitelisted(sdkCtx, toEth) {
		return nil, errorsmod.Wrapf(
			types.ErrNativeContractTransferForbidden,
			"cannot send ATOS/ATOX (%s) to non-whitelisted contract %s",
			amt.String(), toEth.Hex(),
		)
	}

	return toAddr, nil
}
