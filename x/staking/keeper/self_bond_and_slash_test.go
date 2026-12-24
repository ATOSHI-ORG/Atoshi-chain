package keeper_test

import (
	"testing"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	"github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

func createTestValidator(
	t *testing.T,
	nw *network.UnitTestNetwork,
	ctx sdk.Context,
	accAddr sdk.AccAddress,
	selfAmt math.Int,
) sdk.ValAddress {
	t.Helper()
	valAddr := sdk.ValAddress(accAddr)
	consPriv := ed25519.GenPrivKey()

	msg, err := stakingtypes.NewMsgCreateValidator(
		valAddr.String(),
		consPriv.PubKey(),
		sdk.NewCoin(nw.GetBaseDenom(), selfAmt),
		stakingtypes.Description{Moniker: "val"},
		stakingtypes.NewCommissionRates(
			math.LegacyNewDecWithPrec(5, 2),
			math.LegacyNewDecWithPrec(20, 2),
			math.LegacyNewDecWithPrec(1, 2),
		),
		math.OneInt(),
	)
	require.NoError(t, err)

	msgServer := keeper.NewMsgServerImpl(&nw.App.StakingKeeper)
	_, err = msgServer.CreateValidator(ctx, msg)
	require.NoError(t, err)
	return valAddr
}

func TestSelfBondConsensusPower_RanksStrictlyBySelfStake(t *testing.T) {
	kr := testkeyring.New(4)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	// Disable the chain-wide 100M floor so small test figures are clean to read.
	tp := app.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, app.TokenomicsKeeper.SetParams(ctx, tp))

	// Fund accounts richly.
	for i := 0; i < 4; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(200_000, 18)))))
	}

	// Create 3 new validators:
	//   ValA: 200 ATOS self-stake + 100,000 ATOS delegator stake (highest total, LOWEST self-stake)
	//   ValB: 500 ATOS self-stake + 0 delegator stake
	//   ValC: 300 ATOS self-stake + 0 delegator stake
	valA := createTestValidator(t, nw, ctx, kr.GetAccAddr(0), math.NewIntWithDecimal(200, 18))
	valB := createTestValidator(t, nw, ctx, kr.GetAccAddr(1), math.NewIntWithDecimal(500, 18))
	valC := createTestValidator(t, nw, ctx, kr.GetAccAddr(2), math.NewIntWithDecimal(300, 18))

	// Whale delegator (account 3) delegates 100,000 ATOS to ValA.
	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(3).String(),
		ValidatorAddress: valA.String(),
		Amount:           sdk.NewCoin(denom, math.NewIntWithDecimal(100_000, 18)),
	})
	require.NoError(t, err)

	// Cap MaxValidators = 2 and turn on self-bond-only consensus power.
	// Note: the unit test network also has 1 genesis validator; jail it so our
	// 3 test validators compete cleanly for the 2 active slots.
	existingVals, err := app.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range existingVals {
		if v.OperatorAddress != valA.String() && v.OperatorAddress != valB.String() && v.OperatorAddress != valC.String() {
			consAddr, err := v.GetConsAddr()
			require.NoError(t, err)
			require.NoError(t, app.StakingKeeper.Jail(ctx, consAddr))
		}
	}

	sp, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	sp.MaxValidators = 2
	require.NoError(t, app.StakingKeeper.SetParams(ctx, sp))
	require.NoError(t, app.StakingKeeper.SetSelfBondPowerEnabled(ctx, true))

	updates, err := app.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, updates)

	// Verify ValB (500) and ValC (300) are Bonded; ValA (200 self / 100,200 total) is NOT Bonded!
	vA, err := app.StakingKeeper.GetValidator(ctx, valA)
	require.NoError(t, err)
	vB, err := app.StakingKeeper.GetValidator(ctx, valB)
	require.NoError(t, err)
	vC, err := app.StakingKeeper.GetValidator(ctx, valC)
	require.NoError(t, err)

	require.True(t, vB.IsBonded(), "ValB (500 self) must be bonded")
	require.True(t, vC.IsBonded(), "ValC (300 self) must be bonded")
	require.False(t, vA.IsBonded(), "ValA (200 self, 100,200 total) must NOT beat higher self-bond validators")

	// Verify LastValidatorPower matches self-bond strictly (500 and 300).
	pB, err := app.StakingKeeper.GetLastValidatorPower(ctx, valB)
	require.NoError(t, err)
	pC, err := app.StakingKeeper.GetLastValidatorPower(ctx, valC)
	require.NoError(t, err)
	require.Equal(t, int64(500), pB)
	require.Equal(t, int64(300), pC)

	totalPower, err := app.StakingKeeper.GetLastTotalPower(ctx)
	require.NoError(t, err)
	require.Equal(t, math.NewInt(800), totalPower)
}

func TestSlash_ConfiscatesOnlyActualSelfStakeToSlashPoolAndNeverHaltsOnUnbonded(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	tp := app.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, app.TokenomicsKeeper.SetParams(ctx, tp))

	for i := 0; i < 2; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(50_000, 18)))))
	}

	// Val has 1,000 ATOS self-stake + 9,000 ATOS third-party delegation = 10,000 total.
	selfAmt := math.NewIntWithDecimal(1_000, 18)
	delAmt := math.NewIntWithDecimal(9_000, 18)
	valAddr := createTestValidator(t, nw, ctx, kr.GetAccAddr(0), selfAmt)

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(1).String(),
		ValidatorAddress: valAddr.String(),
		Amount:           sdk.NewCoin(denom, delAmt),
	})
	require.NoError(t, err)

	// Run EndBlocker so the validator becomes Bonded.
	_, err = app.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)

	val, err := app.StakingKeeper.GetValidator(ctx, valAddr)
	require.NoError(t, err)
	require.True(t, val.IsBonded())
	consAddr, err := val.GetConsAddr()
	require.NoError(t, err)

	supplyBefore := app.BankKeeper.GetSupply(ctx, denom).Amount

	// Double-sign 1% slash (passing inflated consensus power=10_000 to verify
	// the penalty is calculated strictly from actual self-stake=1,000, NOT power!).
	slashFactor := math.LegacyNewDecWithPrec(1, 2) // 1%
	confiscated, err := app.StakingKeeper.SlashWithInfractionReason(
		ctx, consAddr, ctx.BlockHeight(), 10_000, slashFactor, stakingtypes.Infraction_INFRACTION_DOUBLE_SIGN,
	)
	require.NoError(t, err)

	expectedFine := math.NewIntWithDecimal(10, 18) // 1% of 1,000 self-stake
	require.Equal(t, expectedFine, confiscated, "fine must be 1%% of actual self-stake (10 ATOS), not total stake")

	// 1. Third-party delegator lost ZERO wei.
	valAfter, err := app.StakingKeeper.GetValidator(ctx, valAddr)
	require.NoError(t, err)
	thirdPartyDel, err := app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(1), valAddr)
	require.NoError(t, err)
	thirdPartyTokens := valAfter.TokensFromShares(thirdPartyDel.Shares).TruncateInt()
	require.Equal(t, delAmt, thirdPartyTokens, "third-party delegator must lose 0 wei")

	// 2. Validator's own self-stake dropped by exactly 10 ATOS.
	selfAfter, err := app.StakingKeeper.SelfBondTokens(ctx, valAfter)
	require.NoError(t, err)
	require.Equal(t, selfAmt.Sub(expectedFine), selfAfter)

	// 3. slash_pool holds the confiscated 10 ATOS and total supply did not shrink.
	slashPoolAddr := authtypes.NewModuleAddress(tokenomicstypes.SlashPoolName)
	require.Equal(t, expectedFine, app.BankKeeper.GetBalance(ctx, slashPoolAddr, denom).Amount)
	require.Equal(t, supplyBefore, app.BankKeeper.GetSupply(ctx, denom).Amount, "supply must stay intact")

	// 4. Regression (audit): slashing an already-unbonded validator must return (0, nil), never halt!
	unbondedVal := valAfter
	unbondedVal.Status = stakingtypes.Unbonded
	require.NoError(t, app.StakingKeeper.SetValidator(ctx, unbondedVal))

	conf2, err := app.StakingKeeper.SlashWithInfractionReason(
		ctx, consAddr, ctx.BlockHeight(), 1_000, slashFactor, stakingtypes.Infraction_INFRACTION_DOWNTIME,
	)
	require.NoError(t, err, "slashing an unbonded validator must never error and halt BeginBlock")
	require.True(t, conf2.IsZero())
}

// Regression (Bug 2): a validator that commits an infraction at height H and
// immediately undelegates 100% of its self-stake before evidence is processed
// must still have slashFactor confiscated from its unbonding queue into
// slash_pool, while third-party delegators lose 0 wei.
func TestSlash_CatchesSelfStakeUndelegatedAfterInfraction(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	tp := app.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, app.TokenomicsKeeper.SetParams(ctx, tp))

	for i := 0; i < 2; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(50_000, 18)))))
	}

	selfAmt := math.NewIntWithDecimal(1_000, 18)
	delAmt := math.NewIntWithDecimal(9_000, 18)
	valAddr := createTestValidator(t, nw, ctx, kr.GetAccAddr(0), selfAmt)

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(1).String(),
		ValidatorAddress: valAddr.String(),
		Amount:           sdk.NewCoin(denom, delAmt),
	})
	require.NoError(t, err)
	_, err = app.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)

	val, err := app.StakingKeeper.GetValidator(ctx, valAddr)
	require.NoError(t, err)
	consAddr, err := val.GetConsAddr()
	require.NoError(t, err)

	infractionHeight := ctx.BlockHeight()

	// Validator attempts to dodge slashing by undelegating 100% of its self-stake
	// at infractionHeight+1 before the infraction is slashed.
	ctx = ctx.WithBlockHeight(infractionHeight + 1)
	_, err = msgServer.Undelegate(ctx, &stakingtypes.MsgUndelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: valAddr.String(),
		Amount:           sdk.NewCoin(denom, selfAmt),
	})
	require.NoError(t, err)

	// Confirm active self-delegation is now gone.
	_, err = app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(0), valAddr)
	require.ErrorIs(t, err, stakingtypes.ErrNoDelegation)

	supplyBefore := app.BankKeeper.GetSupply(ctx, denom).Amount

	// Slash arrives at infractionHeight+2 for the infraction at infractionHeight.
	ctx = ctx.WithBlockHeight(infractionHeight + 2)
	slashFactor := math.LegacyNewDecWithPrec(1, 2) // 1%
	confiscated, err := app.StakingKeeper.SlashWithInfractionReason(
		ctx, consAddr, infractionHeight, 1_000, slashFactor, stakingtypes.Infraction_INFRACTION_DOUBLE_SIGN,
	)
	require.NoError(t, err)

	expectedFine := math.NewIntWithDecimal(10, 18) // 1% of 1,000 ATOS unbonding self-stake
	require.Equal(t, expectedFine, confiscated, "must slash 1%% of self-stake sitting in unbonding queue")

	// Unbonding entry balance reduced from 1,000 -> 990 ATOS.
	ubd, err := app.StakingKeeper.GetUnbondingDelegation(ctx, kr.GetAccAddr(0), valAddr)
	require.NoError(t, err)
	require.Len(t, ubd.Entries, 1)
	require.Equal(t, selfAmt.Sub(expectedFine), ubd.Entries[0].Balance)

	// slash_pool holds the 10 ATOS and total supply is intact.
	slashPoolAddr := authtypes.NewModuleAddress(tokenomicstypes.SlashPoolName)
	require.Equal(t, expectedFine, app.BankKeeper.GetBalance(ctx, slashPoolAddr, denom).Amount)
	require.Equal(t, supplyBefore, app.BankKeeper.GetSupply(ctx, denom).Amount)

	// Third-party delegator lost 0 wei.
	valAfter, err := app.StakingKeeper.GetValidator(ctx, valAddr)
	require.NoError(t, err)
	thirdPartyDel, err := app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(1), valAddr)
	require.NoError(t, err)
	require.Equal(t, delAmt, valAfter.TokensFromShares(thirdPartyDel.Shares).TruncateInt())
}

// Regression (Bug 2 companion): a validator that redelegates 100% of its
// self-stake to another validator after committing an infraction must still be
// slashed out of the moved delegation into slash_pool, with 0 loss to any
// third-party delegator on either validator.
func TestSlash_CatchesSelfStakeRedelegatedAfterInfraction(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	tp := app.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, app.TokenomicsKeeper.SetParams(ctx, tp))

	for i := 0; i < 3; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(50_000, 18)))))
	}

	selfAmt := math.NewIntWithDecimal(1_000, 18)
	delAmt := math.NewIntWithDecimal(9_000, 18)
	valA := createTestValidator(t, nw, ctx, kr.GetAccAddr(0), selfAmt)
	valB := createTestValidator(t, nw, ctx, kr.GetAccAddr(1), selfAmt)

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(2).String(),
		ValidatorAddress: valA.String(),
		Amount:           sdk.NewCoin(denom, delAmt),
	})
	require.NoError(t, err)
	_, err = app.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)

	vA, err := app.StakingKeeper.GetValidator(ctx, valA)
	require.NoError(t, err)
	consAddrA, err := vA.GetConsAddr()
	require.NoError(t, err)

	infractionHeight := ctx.BlockHeight()

	// Validator A attempts to dodge slashing by redelegating 100% of its
	// self-stake to Validator B at infractionHeight+1.
	ctx = ctx.WithBlockHeight(infractionHeight + 1)
	_, err = msgServer.BeginRedelegate(ctx, &stakingtypes.MsgBeginRedelegate{
		DelegatorAddress:    kr.GetAccAddr(0).String(),
		ValidatorSrcAddress: valA.String(),
		ValidatorDstAddress: valB.String(),
		Amount:              sdk.NewCoin(denom, selfAmt),
	})
	require.NoError(t, err)

	supplyBefore := app.BankKeeper.GetSupply(ctx, denom).Amount

	// Slash arrives at infractionHeight+2.
	ctx = ctx.WithBlockHeight(infractionHeight + 2)
	slashFactor := math.LegacyNewDecWithPrec(1, 2) // 1%
	confiscated, err := app.StakingKeeper.SlashWithInfractionReason(
		ctx, consAddrA, infractionHeight, 1_000, slashFactor, stakingtypes.Infraction_INFRACTION_DOUBLE_SIGN,
	)
	require.NoError(t, err)

	expectedFine := math.NewIntWithDecimal(10, 18)
	require.Equal(t, expectedFine, confiscated, "must slash 1%% of self-stake redelegated to Validator B")

	// slash_pool received 10 ATOS, supply unchanged.
	slashPoolAddr := authtypes.NewModuleAddress(tokenomicstypes.SlashPoolName)
	require.Equal(t, expectedFine, app.BankKeeper.GetBalance(ctx, slashPoolAddr, denom).Amount)
	require.Equal(t, supplyBefore, app.BankKeeper.GetSupply(ctx, denom).Amount)

	// Validator A's moved delegation on B dropped from 1,000 -> 990 ATOS.
	vBAfter, err := app.StakingKeeper.GetValidator(ctx, valB)
	require.NoError(t, err)
	movedDel, err := app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(0), valB)
	require.NoError(t, err)
	require.Equal(t, selfAmt.Sub(expectedFine), vBAfter.TokensFromShares(movedDel.Shares).TruncateInt())

	// Validator B's own self-stake and Validator A's third-party delegator both lost 0 wei.
	valBSelf, err := app.StakingKeeper.SelfBondTokens(ctx, vBAfter)
	require.NoError(t, err)
	require.Equal(t, selfAmt, valBSelf, "destination validator self-stake must be untouched")

	vAAfter, err := app.StakingKeeper.GetValidator(ctx, valA)
	require.NoError(t, err)
	thirdPartyDel, err := app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(2), valA)
	require.NoError(t, err)
	require.Equal(t, delAmt, vAAfter.TokensFromShares(thirdPartyDel.Shares).TruncateInt())
}
