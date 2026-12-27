package evm

import (
	"bytes"
	"math/big"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	energyante "github.com/atoshi-chain/atoshi/v20/x/energy/ante"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// erc20TransferSelector is the selector of transfer(address,uint256).
var erc20TransferSelector = []byte{0xa9, 0x05, 0x9c, 0xbb}

// erc20TransferDataLen is the selector followed by two 32-byte words.
const erc20TransferDataLen = 4 + 32 + 32

// IsERC20Transfer reports whether the tx is a plain transfer(address,uint256)
// call that carries no ATOS. The called contract is not inspected: whatever it
// does is bounded by the gas limit, and that is what the energy pays for.
func IsERC20Transfer(txData evmtypes.TxData) bool {
	if txData.GetTo() == nil {
		return false
	}
	if value := txData.GetValue(); value != nil && value.Sign() != 0 {
		return false
	}
	data := txData.GetData()
	return len(data) == erc20TransferDataLen && bytes.HasPrefix(data, erc20TransferSelector)
}

// ConsumeEnergy reserves the sender's energy for an ERC-20 transfer and
// returns the gas that is left to pay in ATOS, which is the whole gas limit
// whenever energy does not apply.
//
// It must run after the signature check, because it spends the sender's
// energy, and before the balance check, which only has to cover the rest.
//
// The returned context tells the EVM keeper how much gas was never paid for in
// ATOS, so that it is not refunded in ATOS, and tells the energy PostHandler
// what to give back.
func ConsumeEnergy(
	ctx sdk.Context,
	energyKeeper EnergyKeeper,
	from sdk.AccAddress,
	txData evmtypes.TxData,
) (sdk.Context, uint64, error) {
	gas := txData.GetGas()
	if energyKeeper == nil || gas == 0 || !IsERC20Transfer(txData) ||
		!energyKeeper.GetParams(ctx).EvmErc20TransferEnabled {
		return ctx, gas, nil
	}

	// No msg type URL is passed, so the subsidized list can never make an
	// Ethereum tx free.
	consumed, err := energyKeeper.Consume(ctx, from, gas, false, nil)
	if err != nil {
		return ctx, 0, err
	}
	if consumed.EnergyDeducted == 0 {
		return ctx, gas, nil
	}

	ctx = ctx.
		WithValue(energyante.CtxKeyEnergyReserved, consumed).
		WithValue(energyante.CtxKeyEnergySigner, from).
		WithValue(evmtypes.ContextKeyEnergyGas, consumed.EnergyDeducted)
	return ctx, consumed.ShortfallGas, nil
}

// atosCost is the most ATOS the tx can take from the sender when only
// shortfallGas is paid in ATOS: value + gasFeeCap * shortfallGas.
func atosCost(txData evmtypes.TxData, shortfallGas uint64) *big.Int {
	if shortfallGas == txData.GetGas() {
		return txData.Cost()
	}
	cost := new(big.Int).Mul(txData.GetGasFeeCap(), new(big.Int).SetUint64(shortfallGas))
	if value := txData.GetValue(); value != nil {
		cost.Add(cost, value)
	}
	return cost
}

// shortfallFees scales the fee of the whole gas limit down to the gas paid in
// ATOS. The fee is price * gas, so the division is exact.
func shortfallFees(fees sdk.Coins, gas, shortfallGas uint64) sdk.Coins {
	if shortfallGas == gas {
		return fees
	}
	out := sdk.Coins{}
	for _, c := range fees {
		amt := c.Amount.Mul(sdkmath.NewIntFromUint64(shortfallGas)).Quo(sdkmath.NewIntFromUint64(gas))
		if amt.IsPositive() {
			out = append(out, sdk.Coin{Denom: c.Denom, Amount: amt})
		}
	}
	return out
}

// shortfallPriority scales the priority the same way. The tip of the gas paid
// with energy is never charged, so it must not buy a place in the queue.
func shortfallPriority(priority int64, gas, shortfallGas uint64) int64 {
	if shortfallGas == gas || priority <= 0 {
		return priority
	}
	return sdkmath.NewInt(priority).
		Mul(sdkmath.NewIntFromUint64(shortfallGas)).
		Quo(sdkmath.NewIntFromUint64(gas)).Int64()
}
