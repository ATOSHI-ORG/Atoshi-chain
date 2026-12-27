package keeper

import (
	"encoding/json"
	"fmt"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	"cosmossdk.io/store/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
)

var quotaEnabledMarker = []byte{0x01}

// AddressQuota tracks one address's V2 bridge-out entitlement:
//   - SnapshotDebt: total historical legacy debt recorded for this address at
//     the V2 relaunch snapshot (immutable baseline).
//   - LegacyClaimed: cumulative legacy ATOS already bridged out by this address.
//   - FreeQuota: unused bridge-out quota earned 1:1 from ATOS whose ERC20 is
//     already on the Ethereum side: V2 ATOS bridged IN after launch, and ATOS
//     paid out for ATOX (always 100% freely exitable).
//
// Available bridge-out quota at any block is computed in O(1):
//
//	available = FreeQuota + max(0, min(SnapshotDebt, GlobalLegacyReleaseCap) - LegacyClaimed)
//
// Raising GlobalLegacyReleaseCap on a new release round (e.g. 10,000 -> 20,000
// -> 35,000 ATOS) is a single O(1) state write that unlocks the next tranche
// across all 34,737+ snapshot addresses without iterating or looping on-chain.
type AddressQuota struct {
	SnapshotDebt  math.Int `json:"snapshot_debt"`
	LegacyClaimed math.Int `json:"legacy_claimed"`
	FreeQuota     math.Int `json:"free_quota"`
}

func zeroAddressQuota() AddressQuota {
	return AddressQuota{
		SnapshotDebt:  math.ZeroInt(),
		LegacyClaimed: math.ZeroInt(),
		FreeQuota:     math.ZeroInt(),
	}
}

func normalizeQuota(q AddressQuota) AddressQuota {
	if q.SnapshotDebt.IsNil() {
		q.SnapshotDebt = math.ZeroInt()
	}
	if q.LegacyClaimed.IsNil() {
		q.LegacyClaimed = math.ZeroInt()
	}
	if q.FreeQuota.IsNil() {
		q.FreeQuota = math.ZeroInt()
	}
	return q
}

// IsBridgeOutQuotaEnabled reports whether per-address bridge-out quota checks
// are enforced on ExecuteBridgeOut.
func (k Keeper) IsBridgeOutQuotaEnabled(ctx sdk.Context) bool {
	bz := ctx.KVStore(k.storeKey).Get(types.KeyQuotaEnabled)
	return len(bz) > 0 && bz[0] == 1
}

// SetBridgeOutQuotaEnabled toggles per-address bridge-out quota enforcement.
func (k Keeper) SetBridgeOutQuotaEnabled(ctx sdk.Context, enabled bool) {
	store := ctx.KVStore(k.storeKey)
	if enabled {
		store.Set(types.KeyQuotaEnabled, quotaEnabledMarker)
	} else {
		store.Delete(types.KeyQuotaEnabled)
	}
}

// GetGlobalLegacyReleaseCap returns the current per-address cumulative legacy
// release ceiling (e.g. 10,000 ATOS at R0, 20,000 ATOS at R1, ...).
func (k Keeper) GetGlobalLegacyReleaseCap(ctx sdk.Context) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(types.KeyGlobalLegacyReleaseCap)
	if len(bz) == 0 {
		return math.ZeroInt()
	}
	val, ok := math.NewIntFromString(string(bz))
	if !ok || val.IsNegative() {
		panic(fmt.Errorf("corrupt global legacy release cap in store: %q", string(bz)))
	}
	return val
}

// SetGlobalLegacyReleaseCap updates the global per-address legacy release cap.
func (k Keeper) SetGlobalLegacyReleaseCap(ctx sdk.Context, cap math.Int) error {
	if cap.IsNil() || cap.IsNegative() {
		return fmt.Errorf("%w: global legacy release cap must be non-negative", types.ErrInvalidAmount)
	}
	ctx.KVStore(k.storeKey).Set(types.KeyGlobalLegacyReleaseCap, []byte(cap.String()))
	return nil
}

// GetAddressQuota returns an address's stored quota record (zero if absent).
func (k Keeper) GetAddressQuota(ctx sdk.Context, addr string) AddressQuota {
	bz := ctx.KVStore(k.storeKey).Get(types.AddressQuotaKey(addr))
	if len(bz) == 0 {
		return zeroAddressQuota()
	}
	var q AddressQuota
	if err := json.Unmarshal(bz, &q); err != nil {
		panic(fmt.Errorf("failed to unmarshal bridge address quota for %s: %w", addr, err))
	}
	return normalizeQuota(q)
}

// SetAddressQuota persists an address's quota record.
func (k Keeper) SetAddressQuota(ctx sdk.Context, addr string, q AddressQuota) error {
	q = normalizeQuota(q)
	if q.SnapshotDebt.IsNegative() || q.LegacyClaimed.IsNegative() || q.FreeQuota.IsNegative() {
		return fmt.Errorf("%w: quota fields must be non-negative", types.ErrInvalidAmount)
	}
	bz, err := json.Marshal(q)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.AddressQuotaKey(addr), bz)
	return nil
}

// SeedLegacyDebt records a snapshot user's historical legacy debt (preserving
// any existing FreeQuota or LegacyClaimed).
func (k Keeper) SeedLegacyDebt(ctx sdk.Context, addr string, snapshotDebt math.Int) error {
	if snapshotDebt.IsNil() || snapshotDebt.IsNegative() {
		return fmt.Errorf("%w: snapshot debt must be non-negative", types.ErrInvalidAmount)
	}
	q := k.GetAddressQuota(ctx, addr)
	q.SnapshotDebt = snapshotDebt
	return k.SetAddressQuota(ctx, addr, q)
}

// CreditFreeQuota increases an address's freely-exitable bridge-out quota when
// new V2 ATOS arrives via handleAssetTransfer.
func (k Keeper) CreditFreeQuota(ctx sdk.Context, addr string, amount math.Int) error {
	if amount.IsNil() || !amount.IsPositive() {
		return nil
	}
	q := k.GetAddressQuota(ctx, addr)
	q.FreeQuota = q.FreeQuota.Add(amount)
	return k.SetAddressQuota(ctx, addr, q)
}

// CreditBackedAtos is CreditFreeQuota while quota enforcement is on, and nothing
// otherwise: with it off bridging out consumes no quota either, so crediting
// would leave allowances behind for coins that have already left.
func (k Keeper) CreditBackedAtos(ctx sdk.Context, addr string, amount math.Int) error {
	if !k.IsBridgeOutQuotaEnabled(ctx) {
		return nil
	}
	return k.CreditFreeQuota(ctx, addr, amount)
}

// IterateAddressQuotas walks every stored address quota record in store order.
// Used by genesis export so quotas survive an export/import restart.
func (k Keeper) IterateAddressQuotas(ctx sdk.Context, cb func(addr string, q AddressQuota) (stop bool)) {
	store := prefix.NewStore(ctx.KVStore(k.storeKey), types.KeyPrefixAddressQuota)
	iter := store.Iterator(nil, nil)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		var q AddressQuota
		if err := json.Unmarshal(iter.Value(), &q); err != nil {
			panic(fmt.Errorf("failed to unmarshal bridge address quota for %s: %w", string(iter.Key()), err))
		}
		if cb(string(iter.Key()), normalizeQuota(q)) {
			return
		}
	}
}

// AvailableBridgeOutQuota computes an address's currently available bridge-out
// quota broken down into (total, freePart, legacyPart).
func (k Keeper) AvailableBridgeOutQuota(ctx sdk.Context, addr string) (total, freePart, legacyPart math.Int) {
	q := k.GetAddressQuota(ctx, addr)
	globalCap := k.GetGlobalLegacyReleaseCap(ctx)

	entitled := math.MinInt(q.SnapshotDebt, globalCap)
	legacyPart = entitled.Sub(q.LegacyClaimed)
	if legacyPart.IsNegative() {
		legacyPart = math.ZeroInt()
	}

	freePart = q.FreeQuota
	if freePart.IsNegative() {
		freePart = math.ZeroInt()
	}

	return freePart.Add(legacyPart), freePart, legacyPart
}

// checkBridgeOutQuota verifies whether addr can bridge out amount right now.
func (k Keeper) checkBridgeOutQuota(ctx sdk.Context, addr string, amount math.Int) error {
	if !k.IsBridgeOutQuotaEnabled(ctx) {
		return nil
	}
	total, freePart, legacyPart := k.AvailableBridgeOutQuota(ctx, addr)
	if amount.GT(total) {
		return errorsmod.Wrapf(
			types.ErrBridgeOutQuotaExceeded,
			"address %s requested %s, available %s (free=%s, legacy=%s)",
			addr, amount.String(), total.String(), freePart.String(), legacyPart.String(),
		)
	}
	return nil
}

// consumeBridgeOutQuota deducts amount from addr's available quota, consuming
// FreeQuota first so newly bridged-in funds never eat into legacy entitlement.
func (k Keeper) consumeBridgeOutQuota(ctx sdk.Context, addr string, amount math.Int) error {
	if !k.IsBridgeOutQuotaEnabled(ctx) {
		return nil
	}
	if err := k.checkBridgeOutQuota(ctx, addr, amount); err != nil {
		return err
	}

	q := k.GetAddressQuota(ctx, addr)
	fromFree := math.MinInt(amount, q.FreeQuota)
	fromLegacy := amount.Sub(fromFree)

	q.FreeQuota = q.FreeQuota.Sub(fromFree)
	q.LegacyClaimed = q.LegacyClaimed.Add(fromLegacy)
	return k.SetAddressQuota(ctx, addr, q)
}
