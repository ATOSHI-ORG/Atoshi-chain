package keeper

import (
	"encoding/binary"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atoshi-chain/atoshi/v20/x/energy/types"
)

// MaxSubsidizedGasPerBlock is the most gas one subsidized message type may use
// for free in a block. Above it the tx is not rejected, it pays like any other.
// The limit is per type so that spamming one cannot take the subsidy away from
// another (price reports in particular).
const MaxSubsidizedGasPerBlock uint64 = 10_000_000

// MsgDryRun executes a message against ctx and reports whether it succeeds.
type MsgDryRun func(ctx sdk.Context, msg sdk.Msg) error

// subsidyConfig is shared by pointer so that every copy of the keeper sees the
// dry run wired after construction.
type subsidyConfig struct {
	dryRun MsgDryRun
}

// SetSubsidyDryRun wires the executor ClaimSubsidy uses to tell whether a
// subsidized message is going to succeed. Until it is set, only the per-block
// limit applies.
func (k *Keeper) SetSubsidyDryRun(fn MsgDryRun) {
	k.subsidy.dryRun = fn
}

// ClaimSubsidy decides whether a tx that matches Params.IsSubsidizedTx is really
// free, and books its gas against the block's limit if so.
//
// The message must succeed when run now. Being on the whitelist used to be
// enough, so anyone could fill blocks at no cost with, say, price reports from
// an address that is not a feeder: the tx failed, but nobody paid for it. The
// message is executed on a cache that is thrown away, rather than having its
// preconditions repeated here, so the two cannot drift apart.
//
// None of this is charged to the tx's gas meter: the work is bounded by the tx's
// gas limit, and charging it would break the gas limits clients use today.
func (k Keeper) ClaimSubsidy(ctx sdk.Context, msg sdk.Msg, gasLimit uint64) bool {
	params := k.GetParams(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()))
	url := sdk.MsgTypeURL(msg)
	if !params.IsSubsidizedTx([]string{url}, gasLimit) {
		return false
	}

	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())

	// The check state sits on top of the last committed block, whose own usage is
	// in the store under the same height. Count it as the next block.
	height := ctx.BlockHeight()
	if ctx.IsCheckTx() {
		height++
	}
	used := k.subsidizedGas(free, url, height)
	if used+gasLimit > MaxSubsidizedGasPerBlock {
		return false
	}

	if k.subsidy.dryRun != nil && !k.wouldSucceed(ctx, msg, gasLimit) {
		return false
	}

	k.setSubsidizedGas(free, url, height, used+gasLimit)
	return true
}

func (k Keeper) wouldSucceed(ctx sdk.Context, msg sdk.Msg, gasLimit uint64) (ok bool) {
	// gas 0 only happens in simulation
	if gasLimit == 0 {
		gasLimit = types.MaxSubsidizedTxGas
	}
	// Running out of gas is reported by panicking.
	defer func() {
		if r := recover(); r != nil {
			ok = false
		}
	}()
	cacheCtx, _ := ctx.WithGasMeter(storetypes.NewGasMeter(gasLimit)).CacheContext()
	return k.subsidy.dryRun(cacheCtx, msg) == nil
}

// The counter holds the height it was written at, so a new block starts from
// zero without anything having to reset it.
func (k Keeper) subsidizedGas(ctx sdk.Context, url string, height int64) uint64 {
	bz := ctx.KVStore(k.storeKey).Get(types.SubsidizedGasKey(url))
	if len(bz) != 16 || int64(binary.BigEndian.Uint64(bz[:8])) != height { //nolint:gosec // G115: written from an int64
		return 0
	}
	return binary.BigEndian.Uint64(bz[8:])
}

func (k Keeper) setSubsidizedGas(ctx sdk.Context, url string, height int64, used uint64) {
	bz := make([]byte, 16)
	binary.BigEndian.PutUint64(bz[:8], uint64(height)) //nolint:gosec // G115: heights are never negative
	binary.BigEndian.PutUint64(bz[8:], used)
	ctx.KVStore(k.storeKey).Set(types.SubsidizedGasKey(url), bz)
}
