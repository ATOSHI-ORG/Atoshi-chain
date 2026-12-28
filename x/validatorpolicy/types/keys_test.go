package types_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// A mistyped or repeated address would stop mainnet at the upgrade height.
func TestMainnetAdmissionList(t *testing.T) {
	list, ok := types.AdmissionsForChain(types.MainnetChainID)
	require.True(t, ok)
	require.Len(t, list, 7)
	seen := map[string]bool{}
	for _, operator := range list {
		prefix, bz, err := bech32.DecodeAndConvert(operator)
		require.NoError(t, err)
		require.Equal(t, "atoshivaloper", prefix)
		require.Len(t, bz, 20)
		require.False(t, seen[operator])
		seen[operator] = true
	}
}
