package app

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// blockSafeDistrHooks keeps a delegator's withdraw address from halting the chain.
//
// Slashing a redelegation unbonds shares, which pays out the delegator's rewards
// through BeforeDelegationSharesModified. That payout is an ordinary bank send
// and x/atox refuses some recipients, so a delegator whose withdraw address is
// one of them made the send fail inside BeginBlock -- and an error there stops
// every node at the same height.
//
// When it happens outside a tx, the withdraw address is reset to the delegator
// itself and the payout is retried. Inside a tx the error is returned as it
// always was: only that tx fails, and the user can fix the address.
type blockSafeDistrHooks struct {
	stakingtypes.StakingHooks
	keeper distrkeeper.Keeper
}

func newBlockSafeDistrHooks(k distrkeeper.Keeper) stakingtypes.StakingHooks {
	return blockSafeDistrHooks{StakingHooks: k.Hooks(), keeper: k}
}

func (h blockSafeDistrHooks) BeforeDelegationSharesModified(ctx context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress) error {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	// BaseApp sets the tx bytes for every tx; block-level code has none.
	if len(sdkCtx.TxBytes()) > 0 {
		return h.StakingHooks.BeforeDelegationSharesModified(ctx, delAddr, valAddr)
	}

	cacheCtx, write := sdkCtx.CacheContext()
	err := h.StakingHooks.BeforeDelegationSharesModified(cacheCtx, delAddr, valAddr)
	if err == nil {
		write()
		return nil
	}

	withdrawAddr, addrErr := h.keeper.GetDelegatorWithdrawAddr(sdkCtx, delAddr)
	if addrErr != nil || withdrawAddr.Equals(delAddr) {
		return err
	}

	cacheCtx, write = sdkCtx.CacheContext()
	if setErr := h.keeper.SetDelegatorWithdrawAddr(cacheCtx, delAddr, delAddr); setErr != nil {
		return err
	}
	if retryErr := h.StakingHooks.BeforeDelegationSharesModified(cacheCtx, delAddr, valAddr); retryErr != nil {
		return err
	}
	write()
	sdkCtx.Logger().Error("reward payout failed during block processing; withdraw address reset to the delegator",
		"delegator", delAddr.String(), "withdraw_address", withdrawAddr.String(), "error", err)
	return nil
}

// matureUnbondingDelegators returns the delegators whose unbonding completes in
// this block's EndBlocker, each once, in queue order.
func (app *Atoshi) matureUnbondingDelegators(ctx sdk.Context) ([]sdk.AccAddress, error) {
	it, err := app.StakingKeeper.UBDQueueIterator(ctx, ctx.BlockHeader().Time)
	if err != nil {
		return nil, err
	}
	defer it.Close()

	var delegators []sdk.AccAddress
	seen := make(map[string]bool)
	for ; it.Valid(); it.Next() {
		var pairs stakingtypes.DVPairs
		if err := app.appCodec.Unmarshal(it.Value(), &pairs); err != nil {
			return nil, err
		}
		for _, p := range pairs.Pairs {
			if seen[p.DelegatorAddress] {
				continue
			}
			seen[p.DelegatorAddress] = true
			addr, err := sdk.AccAddressFromBech32(p.DelegatorAddress)
			if err != nil {
				return nil, err
			}
			delegators = append(delegators, addr)
		}
	}
	return delegators, nil
}
