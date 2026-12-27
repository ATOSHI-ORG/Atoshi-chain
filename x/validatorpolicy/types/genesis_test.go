package types_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy"
	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func TestGenesisJSON(t *testing.T) {
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	op := sdk.ValAddress(make([]byte, 20)).String()
	basic := validatorpolicy.AppModuleBasic{}

	require.JSONEq(t, `{"params":{"admission_enabled":false},"admissions":[]}`, string(basic.DefaultGenesis(cdc)))
	for _, height := range []string{`"7"`, `7`} { // proto JSON, and what earlier builds exported
		require.NoError(t, basic.ValidateGenesis(cdc, nil, []byte(`{"params":{"admission_enabled":true},"admissions":[{"operator":"`+op+`","approved_height":`+height+`}]}`)))
	}

	for name, admissions := range map[string][]types.Admission{
		"bad address":     {{Operator: "nope"}},
		"negative height": {{Operator: op, ApprovedHeight: -1}},
		"duplicate":       {{Operator: op}, {Operator: op}},
	} {
		require.Error(t, types.GenesisState{Admissions: admissions}.Validate(), name)
	}
}
