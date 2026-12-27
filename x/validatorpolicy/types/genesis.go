package types

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:     Params{AdmissionEnabled: false},
		Admissions: []Admission{},
	}
}

func (gs GenesisState) Validate() error {
	seen := make(map[string]struct{}, len(gs.Admissions))
	for i, admission := range gs.Admissions {
		addr, err := sdk.ValAddressFromBech32(admission.Operator)
		if err != nil {
			return fmt.Errorf("admission %d has invalid operator %q: %w", i, admission.Operator, err)
		}
		if admission.ApprovedHeight < 0 {
			return fmt.Errorf("admission %d has negative height %d", i, admission.ApprovedHeight)
		}
		if _, dup := seen[addr.String()]; dup {
			return fmt.Errorf("duplicate admission %s", admission.Operator)
		}
		seen[addr.String()] = struct{}{}
	}
	return nil
}
