package keeper

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// ApplyUpgradeAdmissions writes the chain's admission list, checks every listed
// operator already has a validator, and jails every unadmitted validator that
// is not already jailed. The shared switch is not turned on here.
func (k Keeper) ApplyUpgradeAdmissions(ctx context.Context, chainID string) error {
	operators, ok := types.AdmissionsForChain(chainID)
	if !ok || len(operators) == 0 {
		return fmt.Errorf("admission list for chain %s is empty", chainID)
	}

	sdkCtx := sdk.UnwrapSDKContext(ctx)
	maxValidators, err := k.staking.MaxValidators(ctx)
	if err != nil {
		return err
	}
	if uint32(len(operators)) > maxValidators {
		return fmt.Errorf("admission list length %d exceeds max_validators %d", len(operators), maxValidators)
	}

	admitted := make(map[string]struct{}, len(operators))
	canProduce := false
	for _, operator := range operators {
		addr, err := sdk.ValAddressFromBech32(operator)
		if err != nil {
			return fmt.Errorf("invalid admission address %s: %w", operator, err)
		}
		if _, dup := admitted[addr.String()]; dup {
			return fmt.Errorf("admission address %s is listed twice", operator)
		}
		validator, err := k.staking.GetValidator(ctx, addr)
		if err != nil {
			return fmt.Errorf("admission address %s has no validator: %w", operator, err)
		}
		if !validator.Jailed {
			power, err := k.selfBond.SelfBondConsensusPower(ctx, validator)
			if err != nil {
				return err
			}
			canProduce = canProduce || power > 0
		}
		k.SetAdmission(ctx, addr, sdkCtx.BlockHeight())
		admitted[addr.String()] = struct{}{}
	}

	// Everyone else is jailed below, and CometBFT cannot run on an empty set.
	if !canProduce {
		return fmt.Errorf("no listed validator is unjailed with self-stake; the chain would have no block producer")
	}

	validators, err := k.staking.GetAllValidators(ctx)
	if err != nil {
		return err
	}
	for _, validator := range validators {
		if _, ok := admitted[validator.GetOperator()]; ok {
			continue
		}
		if validator.Jailed {
			continue
		}
		consAddr, err := validator.GetConsAddr()
		if err != nil {
			return err
		}
		if err := k.staking.Jail(ctx, consAddr); err != nil {
			return err
		}
	}
	return nil
}
