package v21_2

import "cosmossdk.io/math"

const (
	// UpgradeName is the on-chain governance upgrade plan name for the V2
	// 10-trillion token relaunch & security hardening release (cut cleanly from
	// production v20.5.0).
	UpgradeName = "v21.2"

	// MaxValidatorsV2 sets the active consensus validator cap (#4).
	MaxValidatorsV2 uint32 = 27

	// V2AtosPerErc20 switches the bridge peg from 100:1 (old 100B ERC-20) to
	// 1:1 (new 10T ERC-20).
	V2AtosPerErc20 uint64 = 1
)

var (
	// V2InitialLegacyReleaseCap is the R0 per-address legacy bridge-out cap
	// (10,000 new ATOS, 18 decimals). Governance raises this in O(1) on
	// subsequent release rounds (R1, R2, ...).
	V2InitialLegacyReleaseCap = math.NewIntWithDecimal(10_000, 18)

	// V2PriceBase is the new 10T token initial price threshold ($0.0003 = $0.03 / 100).
	V2PriceBase = math.LegacyNewDecWithPrec(3, 4)

	// V2DoubleSignSlashFraction sets double-sign self-bond slashing to 1% (#6).
	V2DoubleSignSlashFraction = math.LegacyNewDecWithPrec(1, 2)
)
