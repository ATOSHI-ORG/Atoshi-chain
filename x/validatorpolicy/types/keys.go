package types

const (
	ModuleName = "validatorpolicy"
	StoreKey   = ModuleName
	RouterKey  = ModuleName
)

var (
	KeyPrefixParams    = []byte{0x01}
	KeyPrefixAdmission = []byte{0x02}
)

// MainnetChainID is the live Atoshi chain. Its admission list stays empty until
// the seven operator addresses are filled in before release. An empty list
// aborts the upgrade.
const MainnetChainID = "atoshi_88188-2"

// chainAdmissions is the upgrade-time admission table keyed by chain id.
// Tests may replace an entry with SetChainAdmissions.
var chainAdmissions = map[string][]string{
	MainnetChainID: {},
}

// AdmissionsForChain returns the upgrade admission list for chainID.
// The second return is false when the chain id is not in the table.
func AdmissionsForChain(chainID string) ([]string, bool) {
	list, ok := chainAdmissions[chainID]
	if !ok {
		return nil, false
	}
	out := make([]string, len(list))
	copy(out, list)
	return out, true
}

// SetChainAdmissions replaces the upgrade admission list for chainID.
// Production code does not call this; tests use it because unit-test
// validator addresses are generated at runtime.
func SetChainAdmissions(chainID string, operators []string) {
	cp := make([]string, len(operators))
	copy(cp, operators)
	chainAdmissions[chainID] = cp
}
