package v22_0_0

import (
	"context"
	"fmt"
	"sort"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	bakeeper "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/keeper"
	energytypes "github.com/atoshi-chain/atoshi/v20/x/energy/types"
)

// AccountKeeper is the subset of x/auth this upgrade needs.
type AccountKeeper interface {
	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	NewAccount(ctx context.Context, acc sdk.AccountI) sdk.AccountI
	SetAccount(ctx context.Context, acc sdk.AccountI)
}

// EnergyKeeper is the subset of x/energy this upgrade needs.
type EnergyKeeper interface {
	IterateAccounts(ctx sdk.Context, fn func(energytypes.EnergyAccount) bool)
	RefreshStaked(ctx sdk.Context, addr sdk.AccAddress)
}

// createModuleAccounts makes sure the account at every module address is a
// module account.
//
// A plain account may be there already, since sending coins to an address
// creates one. No key exists for a module address, so it can hold nothing but
// coins: it is replaced, keeping its account number and sequence, and the coins
// stay where they are.
func createModuleAccounts(ctx sdk.Context, ak AccountKeeper, maccPerms map[string][]string) {
	logger := ctx.Logger().With("upgrade", UpgradeName)

	names := make([]string, 0, len(maccPerms))
	for name := range maccPerms {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		addr := authtypes.NewModuleAddress(name)
		existing := ak.GetAccount(ctx, addr)

		if existing == nil {
			ak.SetAccount(ctx, ak.NewAccount(ctx, authtypes.NewEmptyModuleAccount(name, maccPerms[name]...)))
			logger.Info("created module account", "name", name, "address", addr.String())
			continue
		}
		if _, ok := existing.(sdk.ModuleAccountI); ok {
			continue
		}

		base := authtypes.NewBaseAccount(addr, nil, existing.GetAccountNumber(), existing.GetSequence())
		ak.SetAccount(ctx, authtypes.NewModuleAccount(base, name, maccPerms[name]...))
		logger.Info("replaced plain account with module account", "name", name, "address", addr.String())
	}
}

// refreshStakedSnapshots recounts every energy account that has staked ATOS on
// record. Addresses are collected first, since writing while iterating the store
// is not safe.
func refreshStakedSnapshots(ctx sdk.Context, ek EnergyKeeper) {
	logger := ctx.Logger().With("upgrade", UpgradeName)

	var addrs []sdk.AccAddress
	ek.IterateAccounts(ctx, func(acct energytypes.EnergyAccount) bool {
		if acct.StakedSnapshot.IsNil() || !acct.StakedSnapshot.IsPositive() {
			return false
		}
		addr, err := sdk.AccAddressFromBech32(acct.Address)
		if err != nil {
			logger.Error("skipping energy account with a bad address", "address", acct.Address, "error", err)
			return false
		}
		addrs = append(addrs, addr)
		return false
	})

	for _, addr := range addrs {
		ek.RefreshStaked(ctx, addr)
	}
	logger.Info("energy snapshots recounted", "count", len(addrs))
}

// correctTotalBridgedIn takes ClawbackAtos off the inbound counter. Nothing on
// chain acts on the counter; it is read by people and dashboards.
func correctTotalBridgedIn(ctx sdk.Context, bak bakeeper.Keeper) error {
	st := bak.GetReceiptState(ctx)
	was := st.TotalBridgedIn
	if was.IsNil() || was.LT(ClawbackAtos) {
		return fmt.Errorf("total_bridged_in is below the %s correction", ClawbackAtos)
	}
	st.TotalBridgedIn = was.Sub(ClawbackAtos)
	if err := bak.SetReceiptState(ctx, st); err != nil {
		return err
	}
	ctx.Logger().Info("total_bridged_in corrected", "upgrade", UpgradeName,
		"was", was.String(), "now", st.TotalBridgedIn.String())
	return nil
}
