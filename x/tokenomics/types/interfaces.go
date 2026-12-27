package types

import (
	"context"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/bcp-innovations/hyperlane-cosmos/util"

	oracletypes "github.com/atoshi-chain/atoshi/v20/x/oracle/types"
)

// AccountKeeper defines the expected account keeper interface.
type AccountKeeper interface {
	GetModuleAddress(name string) sdk.AccAddress
	GetModuleAccount(ctx context.Context, moduleName string) sdk.ModuleAccountI
	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	SetAccount(ctx context.Context, acc sdk.AccountI)
}

// BankKeeper defines the expected bank keeper interface.
type BankKeeper interface {
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	GetAllBalances(ctx context.Context, addr sdk.AccAddress) sdk.Coins
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	MintCoins(ctx context.Context, name string, amt sdk.Coins) error
	GetSupply(ctx context.Context, denom string) sdk.Coin
}

// StakingKeeper defines the expected staking keeper interface.
type StakingKeeper interface {
	TotalBondedTokens(ctx context.Context) (math.Int, error)
	IterateBondedValidatorsByPower(ctx context.Context, fn func(index int64, validator stakingtypes.ValidatorI) bool) error
	GetValidator(ctx context.Context, addr sdk.ValAddress) (stakingtypes.Validator, error)
	Validator(ctx context.Context, addr sdk.ValAddress) (stakingtypes.ValidatorI, error)
	Jail(ctx context.Context, consAddr sdk.ConsAddress) error
}

// SlashingKeeper is the minimal slice of x/slashing needed by MsgForceJail so
// governance can set JailUntil or permanently Tombstone a validator.
type SlashingKeeper interface {
	GetValidatorSigningInfo(ctx context.Context, address sdk.ConsAddress) (slashingtypes.ValidatorSigningInfo, error)
	SetValidatorSigningInfo(ctx context.Context, address sdk.ConsAddress, info slashingtypes.ValidatorSigningInfo) error
	JailUntil(ctx context.Context, consAddr sdk.ConsAddress, jailTime time.Time) error
	Tombstone(ctx context.Context, consAddr sdk.ConsAddress) error
	IsTombstoned(ctx context.Context, consAddr sdk.ConsAddress) bool
}

// DistrKeeper defines the expected distribution keeper interface.
type DistrKeeper interface {
	FundCommunityPool(ctx context.Context, amount sdk.Coins, sender sdk.AccAddress) error
}

// OracleKeeper defines the interface to query the oracle module.
type OracleKeeper interface {
	GetCurrentPrice(ctx sdk.Context) (oracletypes.PriceData, error)
	// Audit Issue 3: tokenomics needs MaxPriceAgeSeconds to reject
	// stale price data before incrementing the tier-release streak.
	GetParams(ctx sdk.Context) oracletypes.Params
}

// AtoxKeeper is the slice of x/atox that tokenomics drives.
//
// Block rewards are denominated in ATOX, and tier releases move the ATOS that
// backs it into the conversion pool. Both live in x/atox, so tokenomics calls
// across rather than duplicating the accounting. The interface takes and returns
// only math.Int and strings, so there is no import of x/atox/types here and no
// cycle: x/atox never references tokenomics, it takes a source module name as a
// plain string.
type AtoxKeeper interface {
	// MintAtoxToModule emits ATOX to a module account. Block rewards go to the
	// fee collector so x/distribution splits them across the active set and their
	// delegators by commission, exactly as it does transaction fees.
	MintAtoxToModule(ctx sdk.Context, module string, amount math.Int) error

	// AddToExchangePool moves ATOS from fromModule into the ATOX conversion pool
	// and advances the conversion index by the matching amount.
	AddToExchangePool(ctx sdk.Context, fromModule string, amount math.Int) error

	// AtoxSupply is the live minted ATOX.
	AtoxSupply(ctx sdk.Context) math.Int

	// AtoxSupplyCap is the ceiling MintedAgainstCap may not exceed.
	AtoxSupplyCap(ctx sdk.Context) math.Int

	// MintedAgainstCap is the figure MintAtoxToModule actually measures against
	// the cap: live supply plus conversion burn, which does not free headroom.
	// Block-reward clamping has to use this and not AtoxSupply, or the clamp
	// disagrees with the mint and the mint rejects a reward the clamp allowed.
	MintedAgainstCap(ctx sdk.Context) math.Int

	// AtoxEnabled reports whether issuance is switched on. Governance can turn
	// it off, and a BeginBlocker that mints has to notice before it tries.
	AtoxEnabled(ctx sdk.Context) bool
}

// TierDispatcher is the x/bridgeadapter surface this module needs: step 1 of the
// tier-release round trip, telling Ethereum the new cumulative targets.
//
// Declared here rather than imported so the dependency points one way --
// x/bridgeadapter already imports this module's keeper.
type TierDispatcher interface {
	DispatchTierRelease(ctx sdk.Context, cumulativeMiner, cumulativeProject math.Int) (util.HexAddress, error)
}

// BridgeQuotaController is the x/bridgeadapter V2 quota surface governance
// drives through MsgSetBridgeOutQuota / MsgSeedLegacyDebts. Declared here (and
// injected via SetV2Controllers) to keep the import direction one-way.
type BridgeQuotaController interface {
	SetBridgeOutQuotaEnabled(ctx sdk.Context, enabled bool)
	SetGlobalLegacyReleaseCap(ctx sdk.Context, cap math.Int) error
	SeedLegacyDebt(ctx sdk.Context, addr string, snapshotDebt math.Int) error
}

// NativeContractGuardController is the x/evm guard surface governance drives
// through MsgSetNativeContractGuard.
type NativeContractGuardController interface {
	SetNativeContractTransferRestricted(ctx sdk.Context, restricted bool)
	SetAtoxContractTransferRestricted(ctx sdk.Context, restricted bool)
	SetNativeContractWhitelist(ctx sdk.Context, addr common.Address, allowed bool)
}

// DenomMetadataSetter writes bank denom metadata (MsgSetWarpTokenMetadata).
type DenomMetadataSetter interface {
	SetDenomMetaData(ctx context.Context, denomMetaData banktypes.Metadata)
}
