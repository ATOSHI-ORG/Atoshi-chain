package types_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// A mistyped or repeated address would stop the chain at the upgrade height.
func TestAdmissionLists(t *testing.T) {
	for chainID, count := range map[string]int{types.MainnetChainID: 7, types.TestnetChainID: 5} {
		list, ok := types.AdmissionsForChain(chainID)
		require.True(t, ok, chainID)
		require.Len(t, list, count, chainID)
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
}
