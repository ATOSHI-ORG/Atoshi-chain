// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)

package post_test

import (
	sdkmath "cosmossdk.io/math"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/atoshi-chain/atoshi/v20/app/post"
	energyante "github.com/atoshi-chain/atoshi/v20/x/energy/ante"

	// "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/factory"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (s *PostTestSuite) TestPostHandle() {
	testCases := []struct {
		name        string
		tx          func() sdk.Tx
		expPass     bool
		errContains string
		postChecks  func()
	}{
		{
			name: "pass - noop with Ethereum message",
			tx: func() sdk.Tx {
				return s.BuildEthTx()
			},
			expPass:    true,
			postChecks: func() {},
		},
		{
			name: "pass - burn fees of a single token with empty end balance",
			tx: func() sdk.Tx {
				feeAmount := sdk.Coins{sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "btc"}}
				amount := feeAmount
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(1, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				expected := sdk.Coins{}
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(expected, balance)
			},
		},
		{
			name: "pass - burn fees of a single token with non-empty end balance",
			tx: func() sdk.Tx {
				feeAmount := sdk.Coins{sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"}}
				amount := sdk.Coins{sdk.Coin{Amount: sdkmath.NewInt(20), Denom: "evmos"}}
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(1, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				expected := sdk.Coins{sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"}}
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(expected, balance)
			},
		},
		{
			name: "pass - burn fees of multiple tokens with empty end balance",
			tx: func() sdk.Tx {
				feeAmount := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "eth"},
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"},
				}
				amount := feeAmount
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(1, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(sdk.Coins{}, balance)
			},
		},
		{ //nolint:dupl
			name: "pass - burn fees of multiple tokens with non-empty end balance",
			tx: func() sdk.Tx {
				feeAmount := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"},
				}
				amount := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(20), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"},
					sdk.Coin{Amount: sdkmath.NewInt(3), Denom: "osmo"},
				}
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(1, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				expected := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(3), Denom: "osmo"},
				}
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(expected, balance)
			},
		},
		{ //nolint:dupl
			name: "pass - burn fees of multiple tokens, non-empty end balance, and multiple messages",
			tx: func() sdk.Tx {
				feeAmount := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"},
				}
				amount := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(20), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "evmos"},
					sdk.Coin{Amount: sdkmath.NewInt(3), Denom: "osmo"},
				}
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(100, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				expected := sdk.Coins{
					sdk.Coin{Amount: sdkmath.NewInt(10), Denom: "btc"},
					sdk.Coin{Amount: sdkmath.NewInt(3), Denom: "osmo"},
				}
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(expected, balance)
			},
		},
		{
			name: "pass - fees exceeds MaxUint64 (~18 EVMOS). Should not panic",
			tx: func() sdk.Tx {
				amt, ok := sdkmath.NewIntFromString("10000000000000000000000000000000000")
				s.Require().True(ok)
				feeAmount := sdk.Coins{sdk.Coin{Amount: amt, Denom: "evmos"}}
				amount := sdk.Coins{sdk.Coin{Amount: amt, Denom: "evmos"}}
				s.MintCoinsForFeeCollector(amount)

				return s.BuildCosmosTxWithNSendMsg(1, feeAmount)
			},
			expPass: true,
			postChecks: func() {
				expected := sdk.Coins{}
				balance := s.GetFeeCollectorBalance()
				s.Require().Equal(expected, balance)
			},
		},
	}

	for _, tc := range testCases {
		// Be sure to have a fresh new network before each test. It is not required for following
		// test but it is still a good practice.
		s.SetupTest()
		s.Run(tc.name, func() {
			// start each test with a fresh new block.
			err := s.unitNetwork.NextBlock()
			s.Require().NoError(err)

			burnDecorator := post.NewBurnDecorator(
				authtypes.FeeCollectorName,
				s.unitNetwork.App.BankKeeper,
			)

			// In the execution of the PostHandle method, simulate, success, and next have been
			// hard-coded because they are not influencing the behavior of the BurnDecorator.
			terminator := sdk.ChainPostDecorators(sdk.Terminator{}) //nolint:staticcheck
			_, err = burnDecorator.PostHandle(
				s.unitNetwork.GetContext(),
				tc.tx(),
				false,
				false,
				terminator,
			)

			if tc.expPass {
				s.Require().NoError(err)
			} else {
				s.Require().Error(err, "expected error during HandlerOptions validation")
				s.Require().Contains(err.Error(), tc.errContains, "expected a different error")
			}

			tc.postChecks()
		})
	}
}

func (s *PostTestSuite) TestPostHandleRespectsActualFeePaidCtx() {
	s.SetupTest()
	s.Require().NoError(s.unitNetwork.NextBlock())

	// Pre-populate fee_collector with 100 evmos belonging to other txs.
	initial := sdk.NewCoins(sdk.NewCoin("evmos", sdkmath.NewInt(100)))
	s.MintCoinsForFeeCollector(initial)

	// Tx declares a huge fee of 80 evmos, but AnteHandle recorded 0 actual fee paid
	// (e.g., subsidized or energy-covered tx).
	declaredFee := sdk.NewCoins(sdk.NewCoin("evmos", sdkmath.NewInt(80)))
	tx := s.BuildCosmosTxWithNSendMsg(1, declaredFee)

	burnDecorator := post.NewBurnDecorator(
		authtypes.FeeCollectorName,
		s.unitNetwork.App.BankKeeper,
	)
	terminator := sdk.ChainPostDecorators(sdk.Terminator{}) //nolint:staticcheck

	ctx := s.unitNetwork.GetContext().WithValue(energyante.CtxKeyActualFeePaid, sdk.NewCoins())
	_, err := burnDecorator.PostHandle(ctx, tx, false, true, terminator)
	s.Require().NoError(err)
	s.Require().Equal(initial, s.GetFeeCollectorBalance(), "0 actual fee paid must burn 0 coins")

	// Now AnteHandle recorded 15 evmos actually paid (partial shortfall).
	ctxPartial := s.unitNetwork.GetContext().WithValue(
		energyante.CtxKeyActualFeePaid,
		sdk.NewCoins(sdk.NewCoin("evmos", sdkmath.NewInt(15))),
	)
	_, err = burnDecorator.PostHandle(ctxPartial, tx, false, true, terminator)
	s.Require().NoError(err)
	s.Require().Equal(
		sdk.NewCoins(sdk.NewCoin("evmos", sdkmath.NewInt(85))),
		s.GetFeeCollectorBalance(),
		"partial actual fee paid must burn only the actual amount, not the declared 80",
	)
}
