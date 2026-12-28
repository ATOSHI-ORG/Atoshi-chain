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

const (
	// MainnetChainID is the live Atoshi chain.
	MainnetChainID = "atoshi_88188-2"
	// TestnetChainID is the public Atoshi testnet.
	TestnetChainID = "atoshi_88288-1"
)

// chainAdmissions is the upgrade-time admission table keyed by chain id.
// Tests may replace an entry with SetChainAdmissions.
var chainAdmissions = map[string][]string{
	// The seven validators bonded on mainnet, read from the chain on 2026-12-29.
	// Governance admits further ones with MsgSetValidatorAdmissions.
	MainnetChainID: {
		"atoshivaloper1vu3mmh7z9xzpeh30ytvm86t3fjewayfvps5rw6", // val-1
		"atoshivaloper1v0yhmxuljjcc4qccqlnk97k35naks0j2k64gx2", // val-2
		"atoshivaloper19hewm8z4qhzw95werf3fdfn0jazcrlhmsfr4ap", // val-3
		"atoshivaloper1yc8z9fua5rwrcysf0x3gs43yr9wfypwxmtky5z", // val-4
		"atoshivaloper15h9u90s9ay8du5tk4qza953a289r7sy35tegq0", // val-5
		"atoshivaloper14usr9l2eq3wm5vrkfkn5x9hv2m8q0zd5les6m5", // val-6
		"atoshivaloper1g0z66h3zua2nk5lta2afqpd7gupk4580a923vp", // val-7
	},
	// Every validator on the testnet on 2026-12-29; validator4 was jailed.
	TestnetChainID: {
		"atoshivaloper1hgz00scxf84rpxy0nsjujtdcdy8mxq3jf3acph", // validator0
		"atoshivaloper1k8dt9j3pqaq348nxmpd0zmdvydfhjz5kwdtm8q", // validator1
		"atoshivaloper1v5wde4cru8puvejdste098cpxcfdjr4977wy57", // validator2
		"atoshivaloper12tku9ulj3dhp66qtedm5jk2x3ljst3c0axu4lr", // validator3
		"atoshivaloper1ucsqvp0dwr5jl6aprmu4z5lnz9ephztrj8ps7l", // validator4
	},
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
