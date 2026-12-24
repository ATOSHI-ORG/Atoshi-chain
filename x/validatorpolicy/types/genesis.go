package types

import "fmt"

func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:     Params{AdmissionEnabled: false},
		Admissions: []Admission{},
	}
}

func (gs GenesisState) Validate() error {
	seen := make(map[string]struct{}, len(gs.Admissions))
	for i, admission := range gs.Admissions {
		if admission.Operator == "" {
			return fmt.Errorf("admission %d has empty operator", i)
		}
		if _, dup := seen[admission.Operator]; dup {
			return fmt.Errorf("duplicate admission %s", admission.Operator)
		}
		seen[admission.Operator] = struct{}{}
	}
	return nil
}
