package app

import (
	"encoding/json"
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	bakeeper "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/keeper"
)

// V2GuardGenesisKey is the app-level genesis section carrying V2 protocol
// switches that live inside other modules' stores (x/evm, x/staking,
// x/bridgeadapter) but are not part of those modules' own genesis schemas.
//
// Without it an `atoshid export` + restart (as done on 2026-11-22) would
// silently drop the ATOS/ATOX contract guard, its whitelist, self-bond
// consensus power and every per-address bridge-out quota.
const V2GuardGenesisKey = "atoshi_v2_guard"

// V2AddressQuota mirrors bakeeper.AddressQuota for JSON genesis.
type V2AddressQuota struct {
	Address       string   `json:"address"`
	SnapshotDebt  math.Int `json:"snapshot_debt"`
	LegacyClaimed math.Int `json:"legacy_claimed"`
	FreeQuota     math.Int `json:"free_quota"`
}

// V2GuardGenesis is the exported V2 protocol state.
type V2GuardGenesis struct {
	NativeContractGuardEnabled bool             `json:"native_contract_guard_enabled"`
	AtoxContractGuardEnabled   bool             `json:"atox_contract_guard_enabled"`
	NativeContractWhitelist    []string         `json:"native_contract_whitelist"`
	AtoxLockedContracts        []string         `json:"atox_locked_contracts"`
	SelfBondPowerEnabled       bool             `json:"self_bond_power_enabled"`
	BridgeOutQuotaEnabled      bool             `json:"bridge_out_quota_enabled"`
	GlobalLegacyReleaseCap     math.Int         `json:"global_legacy_release_cap"`
	AddressQuotas              []V2AddressQuota `json:"address_quotas"`
}

// ExportV2GuardGenesis reads the V2 switches and quotas from their stores.
func (app *Atoshi) ExportV2GuardGenesis(ctx sdk.Context) V2GuardGenesis {
	gs := V2GuardGenesis{
		NativeContractGuardEnabled: app.EvmKeeper.IsNativeContractTransferRestricted(ctx),
		AtoxContractGuardEnabled:   app.EvmKeeper.IsAtoxContractTransferRestricted(ctx),
		NativeContractWhitelist:    []string{},
		AtoxLockedContracts:        []string{},
		SelfBondPowerEnabled:       app.StakingKeeper.IsSelfBondPowerEnabled(ctx),
		BridgeOutQuotaEnabled:      app.BridgeAdapterKeeper.IsBridgeOutQuotaEnabled(ctx),
		GlobalLegacyReleaseCap:     app.BridgeAdapterKeeper.GetGlobalLegacyReleaseCap(ctx),
		AddressQuotas:              []V2AddressQuota{},
	}
	app.EvmKeeper.IterateNativeContractWhitelist(ctx, func(addr common.Address) bool {
		gs.NativeContractWhitelist = append(gs.NativeContractWhitelist, addr.Hex())
		return false
	})
	app.EvmKeeper.IterateAtoxLocked(ctx, func(addr common.Address) bool {
		gs.AtoxLockedContracts = append(gs.AtoxLockedContracts, addr.Hex())
		return false
	})
	app.BridgeAdapterKeeper.IterateAddressQuotas(ctx, func(addr string, q bakeeper.AddressQuota) bool {
		gs.AddressQuotas = append(gs.AddressQuotas, V2AddressQuota{
			Address:       addr,
			SnapshotDebt:  q.SnapshotDebt,
			LegacyClaimed: q.LegacyClaimed,
			FreeQuota:     q.FreeQuota,
		})
		return false
	})
	return gs
}

// InitV2GuardGenesis writes the V2 switches and quotas back into their stores.
func (app *Atoshi) InitV2GuardGenesis(ctx sdk.Context, gs V2GuardGenesis) error {
	app.EvmKeeper.SetNativeContractTransferRestricted(ctx, gs.NativeContractGuardEnabled)
	app.EvmKeeper.SetAtoxContractTransferRestricted(ctx, gs.AtoxContractGuardEnabled)
	for _, s := range gs.NativeContractWhitelist {
		if !common.IsHexAddress(s) {
			return fmt.Errorf("%s: invalid whitelist address %q", V2GuardGenesisKey, s)
		}
		app.EvmKeeper.SetNativeContractWhitelist(ctx, common.HexToAddress(s), true)
	}
	for _, s := range gs.AtoxLockedContracts {
		if !common.IsHexAddress(s) {
			return fmt.Errorf("%s: invalid locked contract address %q", V2GuardGenesisKey, s)
		}
		app.EvmKeeper.SetAtoxLocked(ctx, common.HexToAddress(s))
	}
	if err := app.StakingKeeper.SetSelfBondPowerEnabled(ctx, gs.SelfBondPowerEnabled); err != nil {
		return err
	}
	app.BridgeAdapterKeeper.SetBridgeOutQuotaEnabled(ctx, gs.BridgeOutQuotaEnabled)
	capAmt := gs.GlobalLegacyReleaseCap
	if capAmt.IsNil() {
		capAmt = math.ZeroInt()
	}
	if err := app.BridgeAdapterKeeper.SetGlobalLegacyReleaseCap(ctx, capAmt); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(gs.AddressQuotas))
	for _, q := range gs.AddressQuotas {
		if _, err := sdk.AccAddressFromBech32(q.Address); err != nil {
			return fmt.Errorf("%s: invalid quota address %q: %w", V2GuardGenesisKey, q.Address, err)
		}
		if _, dup := seen[q.Address]; dup {
			return fmt.Errorf("%s: duplicate quota address %s", V2GuardGenesisKey, q.Address)
		}
		seen[q.Address] = struct{}{}
		if err := app.BridgeAdapterKeeper.SetAddressQuota(ctx, q.Address, bakeeper.AddressQuota{
			SnapshotDebt:  q.SnapshotDebt,
			LegacyClaimed: q.LegacyClaimed,
			FreeQuota:     q.FreeQuota,
		}); err != nil {
			return fmt.Errorf("%s: quota for %s: %w", V2GuardGenesisKey, q.Address, err)
		}
	}
	return nil
}

// initV2GuardFromAppState applies the section if present; absent is a no-op
// (fresh genesis or a pre-V2 export).
func (app *Atoshi) initV2GuardFromAppState(ctx sdk.Context, appState map[string]json.RawMessage) error {
	raw, ok := appState[V2GuardGenesisKey]
	if !ok || len(raw) == 0 {
		return nil
	}
	var gs V2GuardGenesis
	if err := json.Unmarshal(raw, &gs); err != nil {
		return fmt.Errorf("unmarshal %s: %w", V2GuardGenesisKey, err)
	}
	return app.InitV2GuardGenesis(ctx, gs)
}
