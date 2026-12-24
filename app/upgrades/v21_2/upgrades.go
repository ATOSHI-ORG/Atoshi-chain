package v21_2

import (
	"context"
	"fmt"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"

	bakeeper "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/keeper"
	evmkeeper "github.com/atoshi-chain/atoshi/v20/x/evm/keeper"
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	tokenomicskeeper "github.com/atoshi-chain/atoshi/v20/x/tokenomics/keeper"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	validatorpolicykeeper "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/keeper"
)

// AccountKeeper is the minimal slice of x/auth used to materialize the
// slash_pool module account during the upgrade.
type AccountKeeper interface {
	GetModuleAccount(ctx context.Context, moduleName string) sdk.ModuleAccountI
}

// CreateUpgradeHandler returns the v21.2 upgrade handler.
//
// Performed atomically at the upgrade block:
//  1. RunMigrations (initializes newly added x/warp KVStore).
//  2. Materialize slash_pool module account in x/auth.
//  3. Enable protocol-level native ATOS smart-contract transfer restriction
//     (blocks WATOS / native ATOS Uniswap pools while leaving Meme/ERC-20 DEXs open).
//  4. Enable self-bond-only consensus power (#1) and set MaxValidators = 27 (#4).
//  5. Set x/slashing SlashFractionDoubleSign = 1% (#6) for self-bond slashing (#3).
//  6. Switch x/bridgeadapter to 1:1 peg, enable bridgeOutQuota (R0 = 10,000 ATOS),
//     and keep bridge switches paused until governance wires V2 Ethereum contracts.
//  7. Update x/tokenomics PriceBase to $0.0003 for the new 10T token.
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	ak AccountKeeper,
	evmKeeper *evmkeeper.Keeper,
	stakingKeeper stakingkeeper.Keeper,
	slashingKeeper slashingkeeper.Keeper,
	bridgeAdapterKeeper bakeeper.Keeper,
	tokenomicsKeeper tokenomicskeeper.Keeper,
	policyKeeper validatorpolicykeeper.Keeper,
) upgradetypes.UpgradeHandler {
	return func(c context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ctx := sdk.UnwrapSDKContext(c)
		logger := ctx.Logger().With("upgrade", UpgradeName)

		newVM, err := mm.RunMigrations(ctx, configurator, vm)
		if err != nil {
			return newVM, err
		}

		// 1. Materialize slash_pool module account (zero permissions).
		if ak != nil {
			if macc := ak.GetModuleAccount(ctx, tokenomicstypes.SlashPoolName); macc == nil {
				return newVM, fmt.Errorf("failed to materialize %s module account", tokenomicstypes.SlashPoolName)
			}
		}

		// 2. Activate native ATOS smart-contract transfer guard.
		evmKeeper.SetNativeContractTransferRestricted(ctx, true)
		logger.Info("enabled native ATOS smart-contract transfer restriction")

		// 3. Activate self-bond-only consensus power (#1) & cap active set to 27 (#4).
		if err := stakingKeeper.SetSelfBondPowerEnabled(ctx, true); err != nil {
			return newVM, fmt.Errorf("enable self-bond consensus power: %w", err)
		}
		sp, err := stakingKeeper.GetParams(ctx)
		if err != nil {
			return newVM, fmt.Errorf("read staking params: %w", err)
		}
		sp.MaxValidators = MaxValidatorsV2
		if err := stakingKeeper.SetParams(ctx, sp); err != nil {
			return newVM, fmt.Errorf("set staking max_validators=%d: %w", MaxValidatorsV2, err)
		}
		logger.Info("enabled self-bond consensus power and set max_validators", "max_validators", MaxValidatorsV2)

		// 4. Set double-sign slash fraction to 1% (#6).
		slp, err := slashingKeeper.GetParams(ctx)
		if err != nil {
			return newVM, fmt.Errorf("read slashing params: %w", err)
		}
		slp.SlashFractionDoubleSign = V2DoubleSignSlashFraction
		if err := slashingKeeper.SetParams(ctx, slp); err != nil {
			return newVM, fmt.Errorf("set slashing double-sign fraction: %w", err)
		}
		logger.Info("updated double-sign slash fraction", "fraction", V2DoubleSignSlashFraction.String())

		// 5. Switch x/bridgeadapter to V2 1:1 peg & enable bridgeOutQuota (R0 = 10,000 ATOS).
		// Keep Enabled and BridgeEnabled false until governance updates the new
		// V2 Ethereum contract addresses & 3-of-5 ISM via MsgUpdateParams.
		bp := bridgeAdapterKeeper.GetParams(ctx)
		bp.Enabled = false
		bp.BridgeEnabled = false
		bp.AtosPerErc20 = V2AtosPerErc20
		if err := bridgeAdapterKeeper.SetParams(ctx, bp); err != nil {
			return newVM, fmt.Errorf("update bridgeadapter params for V2 1:1 peg: %w", err)
		}
		bridgeAdapterKeeper.SetBridgeOutQuotaEnabled(ctx, true)
		if err := bridgeAdapterKeeper.SetGlobalLegacyReleaseCap(ctx, V2InitialLegacyReleaseCap); err != nil {
			return newVM, fmt.Errorf("set bridgeOutQuota initial cap: %w", err)
		}
		logger.Info("configured bridgeadapter V2 1:1 peg and bridgeOutQuota",
			"atos_per_erc20", V2AtosPerErc20,
			"initial_legacy_cap", V2InitialLegacyReleaseCap.String(),
		)

		// 6. Update x/tokenomics PriceBase to $0.0003 (10T token scale).
		tp := tokenomicsKeeper.GetParams(ctx)
		tp.PriceBase = V2PriceBase
		if err := tokenomicsKeeper.SetParams(ctx, tp); err != nil {
			return newVM, fmt.Errorf("update tokenomics price_base: %w", err)
		}
		logger.Info("updated tokenomics price_base", "price_base", V2PriceBase.String())

		// 7. Write the admission list, jail validators outside it, then turn on
		// the shared policy switch. An empty list, a listed address with no
		// validator, or a list longer than max_validators aborts the upgrade.
		if err := policyKeeper.ApplyUpgradeAdmissions(ctx, ctx.ChainID()); err != nil {
			return newVM, fmt.Errorf("apply validator admissions: %w", err)
		}
		if err := policyKeeper.SetAdmissionEnabled(ctx, true); err != nil {
			return newVM, fmt.Errorf("enable admission policy: %w", err)
		}
		stakingKeeper.RefreshSelfStakePolicySwitch(ctx)
		logger.Info("enabled validator admission policy")

		// 8. Switch the active set in this block. Without this call the SDK
		// EndBlock returns no updates until the next validator-set change.
		if _, err := stakingKeeper.ApplyAndReturnValidatorSetUpdates(ctx); err != nil {
			return newVM, fmt.Errorf("apply self-bond validator set: %w", err)
		}

		return newVM, nil
	}
}
