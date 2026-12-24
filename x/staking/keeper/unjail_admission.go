package keeper

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Unjail rejects a validator that is not on the admission list while the shared
// policy switch is on. Slashing and the slashing precompile both reach this
// method through the wrapper keeper.
func (k Keeper) Unjail(ctx context.Context, consAddr sdk.ConsAddress) error {
	if k.IsSelfStakePolicyEnabled(ctx) {
		validator, err := k.GetValidatorByConsAddr(ctx, consAddr)
		if err != nil {
			return err
		}
		valAddr, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
		if err != nil {
			return err
		}
		admitted, err := k.IsValidatorAdmitted(ctx, valAddr)
		if err != nil {
			return err
		}
		if !admitted {
			return fmt.Errorf("validator %s is not admitted", validator.GetOperator())
		}
	}
	return k.Keeper.Unjail(ctx, consAddr)
}
