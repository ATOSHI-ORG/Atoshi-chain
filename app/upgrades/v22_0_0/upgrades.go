package v22_0_0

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
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// CreateUpgradeHandler returns the v22.0.0 upgrade handler.
//
// Performed atomically at the upgrade block:
//  1. Create every module account, slash_pool and warp included.
//  2. RunMigrations (initializes newly added x/warp KVStore).
//  3. Keep ATOX out of smart contracts. ATOS may enter them, DEX pools included.
//  4. Enable self-bond-only consensus power (#1) and set MaxValidators = 27 (#4).
//  5. Set x/slashing SlashFractionDoubleSign = 1% (#6) for self-bond slashing (#3).
//  6. Switch x/bridgeadapter to 1:1 peg, enable bridgeOutQuota (R0 = 10,000 ATOS),
//     and keep bridge switches paused until governance wires V2 Ethereum contracts.
//     Take the 44M ATOS that v20.4 clawed back off TotalBridgedIn.
//  7. Update x/tokenomics PriceBase to $0.0003 for the new 10T token, and turn
//     on the chain-wide commission ceiling (30%).
//  8. Write the validator admission list, turn the policy on and lower every
//     min_self_delegation the validator does not cover with its own stake.
//  9. Recount the staked ATOS in energy snapshots.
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
	energyKeeper EnergyKeeper,
	maccPerms map[string][]string,
) upgradetypes.UpgradeHandler {
	return func(c context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ctx := sdk.UnwrapSDKContext(c)
		logger := ctx.Logger().With("upgrade", UpgradeName)

		// 1. Before anything can ask for one: GetModuleAccount panics when a plain
		// account sits at a module address, and anybody could have made one by
		// sending coins there.
		createModuleAccounts(ctx, ak, maccPerms)

		newVM, err := mm.RunMigrations(ctx, configurator, vm)
		if err != nil {
			return newVM, err
		}

		// 2. Keep ATOX out of contracts; ATOS stays free to be traded.
		evmKeeper.SetAtoxContractTransferRestricted(ctx, true)
		logger.Info("enabled ATOX smart-contract transfer restriction")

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
		// SetParams refuses a per-transfer ceiling above the per-address daily
		// allowance. Parameters set before that rule existed must not abort the
		// upgrade, so bring the ceiling down instead.
		if bp.ValidateInboundCeilings() != nil {
			logger.Error("lowering max_transfer_in to the per-address daily allowance", "was", bp.MaxTransferIn.String())
			bp.MaxTransferIn = bp.ParamsOnlyInboundPerAddressCap()
		}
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

		if ctx.ChainID() == validatorpolicytypes.MainnetChainID {
			if err := correctTotalBridgedIn(ctx, bridgeAdapterKeeper); err != nil {
				// Statistics only: not worth stopping the chain for.
				logger.Error("total_bridged_in correction skipped", "err", err)
			}
		}

		// 6. Update x/tokenomics PriceBase to $0.0003 (10T token scale), and set
		// the commission ceiling. A chain without the parameter reads it as unset,
		// which disables the check. A figure governance already chose is kept.
		tp := tokenomicsKeeper.GetParams(ctx)
		tp.PriceBase = V2PriceBase
		if tp.MaxCommissionRate.IsNil() || tp.MaxCommissionRate.IsZero() {
			tp.MaxCommissionRate = tokenomicstypes.DefaultMaxCommissionRate
		}
		if err := tokenomicsKeeper.SetParams(ctx, tp); err != nil {
			return newVM, fmt.Errorf("update tokenomics params: %w", err)
		}
		logger.Info("updated tokenomics params", "price_base", V2PriceBase.String(), "max_commission_rate", tp.MaxCommissionRate.String())

		// 7. Write the admission list, jail validators outside it, then turn on
		// the shared policy switch. An empty list, a listed address with no
		// validator, or a list longer than max_validators aborts the upgrade.
		if err := policyKeeper.ApplyUpgradeAdmissions(ctx, ctx.ChainID()); err != nil {
			return newVM, fmt.Errorf("apply validator admissions: %w", err)
		}
		if err := policyKeeper.SetAdmissionEnabled(ctx, true); err != nil {
			return newVM, fmt.Errorf("enable admission policy: %w", err)
		}
		if err := stakingKeeper.LowerUnbackedMinSelfDelegations(ctx); err != nil {
			return newVM, fmt.Errorf("lower unbacked min_self_delegation: %w", err)
		}
		logger.Info("enabled validator admission policy")

		// 8. Unbondings completed before this version left snapshots too high.
		refreshStakedSnapshots(ctx, energyKeeper)

		// Do not call ApplyAndReturnValidatorSetUpdates here. That call records
		// the new powers as already applied, so the staking EndBlock of this
		// upgrade block would return no updates and CometBFT would keep the
		// previous total-stake powers.
		return newVM, nil
	}
}
