package keeper_test

import (
	"testing"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	"github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

func admitAllValidators(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	ctx := nw.GetContext()
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range vals {
		addr, err := sdk.ValAddressFromBech32(v.OperatorAddress)
		require.NoError(t, err)
		nw.App.ValidatorPolicyKeeper.SetAdmission(ctx, addr, ctx.BlockHeight())
	}
	_ = validatorpolicytypes.ModuleName
}

func atos(n int64) math.Int {
	return math.NewIntWithDecimal(n, 18)
}

func disableSelfStakeFloor(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	ctx := nw.GetContext()
	tp := nw.App.TokenomicsKeeper.GetParams(ctx)
	tp.ValidatorMinSelfDelegation = math.ZeroInt()
	require.NoError(t, nw.App.TokenomicsKeeper.SetParams(ctx, tp))
}

func jailGenesisValidators(t *testing.T, nw *network.UnitTestNetwork, keep ...sdk.ValAddress) {
	t.Helper()
	ctx := nw.GetContext()
	keepSet := make(map[string]struct{}, len(keep))
	for _, addr := range keep {
		keepSet[addr.String()] = struct{}{}
	}
	vals, err := nw.App.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	for _, v := range vals {
		if _, ok := keepSet[v.OperatorAddress]; ok {
			continue
		}
		consAddr, err := v.GetConsAddr()
		require.NoError(t, err)
		require.NoError(t, nw.App.StakingKeeper.Jail(ctx, consAddr))
	}
}

func bondNewValidators(t *testing.T, nw *network.UnitTestNetwork) {
	t.Helper()
	_, err := nw.App.StakingKeeper.EndBlocker(nw.GetContext())
	require.NoError(t, err)
}

func TestSelfStakeCap_DisabledMatchesBaseline(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	disableSelfStakeFloor(t, nw)
	require.False(t, nw.App.StakingKeeper.IsSelfStakePolicyEnabled(ctx))

	require.NoError(t, nw.FundAccount(kr.GetAccAddr(0), sdk.NewCoins(sdk.NewCoin(nw.GetBaseDenom(), atos(1_000)))))
	createTestValidator(t, nw, ctx, kr.GetAccAddr(0), atos(500))
}

func TestSelfStakeCap_TwentyPercentAndUserDelegation(t *testing.T) {
	kr := testkeyring.New(8)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	for i := 0; i < 8; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	}

	vals := make([]sdk.ValAddress, 0, 7)
	for i := 0; i < 7; i++ {
		vals = append(vals, createTestValidator(t, nw, ctx, kr.GetAccAddr(i), atos(100)))
	}
	jailGenesisValidators(t, nw, vals...)
	bondNewValidators(t, nw)
	admitAllValidators(t, nw)
	require.NoError(t, app.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)

	// 7 equal validators: each holds 100, others hold 600. 4 * 150 = 600, so
	// raising one validator from 100 to 150 is exactly 20% and must pass.
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, atos(50)),
	})
	require.NoError(t, err)

	// One more unit must fail.
	_, err = msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, math.OneInt()),
	})
	require.Error(t, err)

	// A user delegation far above the cap is unrestricted.
	_, err = msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(7).String(),
		ValidatorAddress: vals[1].String(),
		Amount:           sdk.NewCoin(denom, atos(5_000)),
	})
	require.NoError(t, err)
}

func TestSelfStakeCap_CreateValidatorAndJailedIncrease(t *testing.T) {
	kr := testkeyring.New(7)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	for i := 0; i < 7; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	}

	vals := make([]sdk.ValAddress, 0, 5)
	for i := 0; i < 5; i++ {
		vals = append(vals, createTestValidator(t, nw, ctx, kr.GetAccAddr(i), atos(100)))
	}
	jailGenesisValidators(t, nw, vals...)
	bondNewValidators(t, nw)
	admitAllValidators(t, nw)
	require.NoError(t, app.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))

	// 5 equal validators of 100: others hold 500, so a new validator may start
	// at 125 (4*125 = 500) but not at 126.
	admitAddr := sdk.ValAddress(kr.GetAccAddr(5))
	nw.App.ValidatorPolicyKeeper.SetAdmission(ctx, admitAddr, ctx.BlockHeight())
	createTestValidator(t, nw, ctx, kr.GetAccAddr(5), atos(100))

	nw.App.ValidatorPolicyKeeper.SetAdmission(ctx, sdk.ValAddress(kr.GetAccAddr(6)), ctx.BlockHeight())
	msg, err := stakingtypes.NewMsgCreateValidator(
		sdk.ValAddress(kr.GetAccAddr(6)).String(),
		ed25519.GenPrivKey().PubKey(),
		sdk.NewCoin(denom, atos(126)),
		stakingtypes.Description{Moniker: "too-big"},
		stakingtypes.NewCommissionRates(
			math.LegacyNewDecWithPrec(5, 2),
			math.LegacyNewDecWithPrec(20, 2),
			math.LegacyNewDecWithPrec(1, 2),
		),
		math.OneInt(),
	)
	require.NoError(t, err)
	_, err = keeper.NewMsgServerImpl(&app.StakingKeeper).CreateValidator(ctx, msg)
	require.Error(t, err)

	// Jail does not exempt a later self-stake increase.
	validator, err := app.StakingKeeper.GetValidator(ctx, vals[0])
	require.NoError(t, err)
	consAddr, err := validator.GetConsAddr()
	require.NoError(t, err)
	require.NoError(t, app.StakingKeeper.Jail(ctx, consAddr))

	// After the jail, five other validators hold 500. The jailed operator is
	// still capped: 100+26 = 126 and 4*126 > 500.
	_, err = keeper.NewMsgServerImpl(&app.StakingKeeper).Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, atos(26)),
	})
	require.Error(t, err)
}

func TestSelfStakeCap_RedelegateAndCancelUnbonding(t *testing.T) {
	kr := testkeyring.New(8)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	for i := 0; i < 8; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	}

	vals := make([]sdk.ValAddress, 0, 7)
	for i := 0; i < 7; i++ {
		vals = append(vals, createTestValidator(t, nw, ctx, kr.GetAccAddr(i), atos(100)))
	}
	jailGenesisValidators(t, nw, vals...)
	bondNewValidators(t, nw)
	admitAllValidators(t, nw)
	require.NoError(t, app.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)

	// Operator of vals[0] first delegates to vals[1] as a user, then tries to
	// redelegate that stake onto itself. 100+51 = 151 exceeds the 150 cap.
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[1].String(),
		Amount:           sdk.NewCoin(denom, atos(51)),
	})
	require.NoError(t, err)
	_, err = msgServer.BeginRedelegate(ctx, &stakingtypes.MsgBeginRedelegate{
		DelegatorAddress:    kr.GetAccAddr(0).String(),
		ValidatorSrcAddress: vals[1].String(),
		ValidatorDstAddress: vals[0].String(),
		Amount:              sdk.NewCoin(denom, atos(51)),
	})
	require.Error(t, err)

	// Unbond part of the operator's self-stake, then cancel more than the cap allows.
	_, err = msgServer.Undelegate(ctx, &stakingtypes.MsgUndelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, atos(10)),
	})
	require.NoError(t, err)
	_, err = msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, atos(60)),
	})
	require.NoError(t, err)
	_, err = msgServer.CancelUnbondingDelegation(ctx, &stakingtypes.MsgCancelUnbondingDelegation{
		DelegatorAddress: kr.GetAccAddr(0).String(),
		ValidatorAddress: vals[0].String(),
		Amount:           sdk.NewCoin(denom, atos(10)),
		CreationHeight:   ctx.BlockHeight(),
	})
	require.Error(t, err)
}

func TestAdmission_CancelUnbondingRejectedForRevokedValidator(t *testing.T) {
	kr := testkeyring.New(3)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)

	for i := 0; i < 3; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	}

	val0 := createTestValidator(t, nw, ctx, kr.GetAccAddr(0), atos(100))
	val1 := createTestValidator(t, nw, ctx, kr.GetAccAddr(1), atos(100))
	jailGenesisValidators(t, nw, val0, val1)
	bondNewValidators(t, nw)
	admitAllValidators(t, nw)
	require.NoError(t, app.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))

	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)

	// Regular user delegates to val0, then starts unbonding.
	_, err := msgServer.Delegate(ctx, &stakingtypes.MsgDelegate{
		DelegatorAddress: kr.GetAccAddr(2).String(),
		ValidatorAddress: val0.String(),
		Amount:           sdk.NewCoin(denom, atos(50)),
	})
	require.NoError(t, err)
	_, err = msgServer.Undelegate(ctx, &stakingtypes.MsgUndelegate{
		DelegatorAddress: kr.GetAccAddr(2).String(),
		ValidatorAddress: val0.String(),
		Amount:           sdk.NewCoin(denom, atos(20)),
	})
	require.NoError(t, err)

	// Revoke val0's admission; CancelUnbondingDelegation back onto val0 must now fail.
	app.ValidatorPolicyKeeper.RemoveAdmission(ctx, val0)
	_, err = msgServer.CancelUnbondingDelegation(ctx, &stakingtypes.MsgCancelUnbondingDelegation{
		DelegatorAddress: kr.GetAccAddr(2).String(),
		ValidatorAddress: val0.String(),
		Amount:           sdk.NewCoin(denom, atos(20)),
		CreationHeight:   ctx.BlockHeight(),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "not admitted")
}

// A slashed validator must be able to get back to its min_self_delegation, or it
// could never unjail. The minimum itself must not become a way past the cap.
func TestSelfStakeCap_TopUpToMinSelfDelegation(t *testing.T) {
	kr := testkeyring.New(7)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()
	disableSelfStakeFloor(t, nw)
	for i := 0; i < 7; i++ {
		require.NoError(t, nw.FundAccount(kr.GetAccAddr(i), sdk.NewCoins(sdk.NewCoin(denom, atos(10_000)))))
	}

	// Set up while the policy is off: one validator with 200, five with 100. The
	// cap for the first is 125.
	vals := []sdk.ValAddress{createTestValidator(t, nw, ctx, kr.GetAccAddr(0), atos(200))}
	for i := 1; i < 6; i++ {
		vals = append(vals, createTestValidator(t, nw, ctx, kr.GetAccAddr(i), atos(100)))
	}
	jailGenesisValidators(t, nw, vals...)
	bondNewValidators(t, nw)
	admitAllValidators(t, nw)
	require.NoError(t, app.StakingKeeper.SetSelfStakePolicyEnabled(ctx, true))
	msgServer := keeper.NewMsgServerImpl(&app.StakingKeeper)

	_, err := msgServer.Delegate(ctx, stakingtypes.NewMsgDelegate(kr.GetAccAddr(6).String(), vals[0].String(), sdk.NewCoin(denom, atos(5_000))))
	require.NoError(t, err)

	edit := func(minimum math.Int) error {
		_, err := msgServer.EditValidator(ctx, stakingtypes.NewMsgEditValidator(vals[0].String(), stakingtypes.Description{Moniker: "val"}, nil, &minimum))
		return err
	}
	require.ErrorContains(t, edit(atos(201)), "above the validator's self-stake")
	require.NoError(t, edit(atos(200)))

	// Slash 10%: 20 of its own 200 are gone.
	val, err := app.StakingKeeper.GetValidator(ctx, vals[0])
	require.NoError(t, err)
	cons, err := val.GetConsAddr()
	require.NoError(t, err)
	del, err := app.StakingKeeper.GetDelegation(ctx, kr.GetAccAddr(0), vals[0])
	require.NoError(t, err)
	del.Shares = val.DelegatorShares.MulInt(atos(180)).QuoInt(val.Tokens)
	require.NoError(t, app.StakingKeeper.SetDelegation(ctx, del))
	require.NoError(t, app.StakingKeeper.Jail(ctx, cons))

	topUp := func(amt math.Int) error {
		_, err := msgServer.Delegate(ctx, stakingtypes.NewMsgDelegate(kr.GetAccAddr(0).String(), vals[0].String(), sdk.NewCoin(denom, amt)))
		return err
	}
	require.Error(t, topUp(atos(21)), "past the minimum the cap applies")
	require.NoError(t, topUp(atos(20)))
	require.Error(t, topUp(math.OneInt()))
}
