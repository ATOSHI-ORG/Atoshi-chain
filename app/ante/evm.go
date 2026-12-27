// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)

package ante

import (
	evmante "github.com/atoshi-chain/atoshi/v20/app/ante/evm"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func newMonoEVMAnteHandler(options HandlerOptions) sdk.AnteHandler {
	mono := evmante.NewMonoDecorator(
		options.AccountKeeper,
		options.BankKeeper,
		options.FeeMarketKeeper,
		options.EvmKeeper,
		options.DistributionKeeper,
		options.StakingKeeper,
		options.MaxTxGasWanted,
	)
	if options.EnergyKeeper != nil {
		mono = mono.WithEnergyKeeper(options.EnergyKeeper)
	}
	return sdk.ChainAnteDecorators(mono)
}
