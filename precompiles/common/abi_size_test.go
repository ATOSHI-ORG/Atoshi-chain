package common_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	cmn "github.com/atoshi-chain/atoshi/v20/precompiles/common"
)

func TestCheckABIInputSize(t *testing.T) {
	stringSlice, err := abi.NewType("string[]", "", nil)
	require.NoError(t, err)
	args := abi.Arguments{{Type: stringSlice}}

	honest, err := args.Pack([]string{"a", "bb", "a much longer string that takes up more than a single word"})
	require.NoError(t, err)
	require.NoError(t, cmn.CheckABIInputSize(args, honest))

	// 200 elements whose offsets all point at one 4 KiB string.
	const n, size = 200, 4096
	word := func(v int64) []byte { return common.LeftPadBytes(big.NewInt(v).Bytes(), 32) }
	aliased := append(word(32), word(n)...)
	for i := 0; i < n; i++ {
		aliased = append(aliased, word(n*32)...)
	}
	aliased = append(append(aliased, word(size)...), make([]byte, size)...)
	_, err = args.Unpack(aliased)
	require.NoError(t, err, "the decoder itself accepts this, which is why the check exists")
	require.Error(t, cmn.CheckABIInputSize(args, aliased))
}
