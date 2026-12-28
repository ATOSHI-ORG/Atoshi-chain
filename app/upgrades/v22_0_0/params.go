package v22_0_0

import "cosmossdk.io/math"

var (
	// V2InitialLegacyReleaseCap is the R0 per-address legacy bridge-out cap
	// (10,000 new ATOS, 18 decimals). Governance raises this in O(1) on later
	// release rounds via x/tokenomics MsgSetBridgeOutQuota.
	V2InitialLegacyReleaseCap = math.NewIntWithDecimal(10_000, 18)

	// V2PriceBase is the new 10T token initial price threshold ($0.0003 = $0.03 / 100).
	V2PriceBase = math.LegacyNewDecWithPrec(3, 4)

	// V2DoubleSignSlashFraction sets double-sign self-bond slashing to 1% (#6).
	V2DoubleSignSlashFraction = math.LegacyNewDecWithPrec(1, 2)

	// ClawbackAtos is what v20.4 recovered from the replayed bridge message and
	// returned to the migration pool without taking it off TotalBridgedIn. On
	// 2026-12-29 mainnet's bridged-in minus bridged-out still exceeded what had
	// left the pool by exactly this amount.
	ClawbackAtos = math.NewIntWithDecimal(44_000_000, 18)
)
