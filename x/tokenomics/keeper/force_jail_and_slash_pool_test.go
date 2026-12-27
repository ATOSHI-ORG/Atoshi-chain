package keeper_test

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/stretchr/testify/require"

	testkeyring "github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/keyring"
	"github.com/atoshi-chain/atoshi/v20/testutil/integration/evmos/network"
	"github.com/atoshi-chain/atoshi/v20/x/tokenomics/keeper"
	"github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
)

func TestGovernance_ForceJailAndSpendSlashPool(t *testing.T) {
	kr := testkeyring.New(2)
	nw := network.NewUnitTestNetwork(network.WithPreFundedAccounts(kr.GetAllAccAddrs()...))
	ctx := nw.GetContext()
	app := nw.App
	denom := nw.GetBaseDenom()

	govAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	nonGov := kr.GetAccAddr(0)
	recipient := kr.GetAccAddr(1)

	// Pick the active genesis validator to test ForceJail.
	vals, err := app.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, vals)
	targetVal := vals[0]
	targetValAddr, err := sdk.ValAddressFromBech32(targetVal.OperatorAddress)
	require.NoError(t, err)
	consAddrBz, err := targetVal.GetConsAddr()
	require.NoError(t, err)
	consAddr := sdk.ConsAddress(consAddrBz)
	require.False(t, targetVal.IsJailed())

	ms := keeper.NewMsgServerImpl(app.TokenomicsKeeper)

	// 1. Non-governance account is rejected for both ForceJail and SpendSlashPool.
	_, err = ms.ForceJail(ctx, &types.MsgForceJail{
		Authority:           nonGov.String(),
		ValidatorAddress:    targetVal.OperatorAddress,
		JailDurationSeconds: 3600,
		Reason:              "unauthorized attempt",
	})
	require.ErrorContains(t, err, "unauthorized")

	_, err = ms.SpendSlashPool(ctx, &types.MsgSpendSlashPool{
		Authority: nonGov.String(),
		Recipient: recipient.String(),
		Amount:    sdk.NewCoins(sdk.NewCoin(denom, math.NewInt(100))),
	})
	require.ErrorContains(t, err, "unauthorized")

	// 2. Governance temporary ForceJail (3600s) jails validator and sets JailUntil.
	_, err = ms.ForceJail(ctx, &types.MsgForceJail{
		Authority:           govAddr,
		ValidatorAddress:    targetVal.OperatorAddress,
		JailDurationSeconds: 3600,
		Tombstone:           false,
		Reason:              "malicious downtime",
	})
	require.NoError(t, err)

	valAfter, err := app.StakingKeeper.GetValidator(ctx, targetValAddr)
	require.NoError(t, err)
	require.True(t, valAfter.IsJailed(), "validator must be jailed immediately")

	signInfo, err := app.SlashingKeeper.GetValidatorSigningInfo(ctx, consAddr)
	require.NoError(t, err)
	require.Equal(t, ctx.BlockTime().Add(3600*time.Second).UTC(), signInfo.JailedUntil.UTC())
	require.False(t, signInfo.Tombstoned)

	// A shorter or default jail must not let it out earlier, and a duration that
	// would overflow is refused rather than ending in the past.
	for _, seconds := range []int64{1, 1 << 62} {
		_, err = ms.ForceJail(ctx, &types.MsgForceJail{
			Authority: govAddr, ValidatorAddress: targetVal.OperatorAddress, JailDurationSeconds: seconds,
		})
		require.Equal(t, seconds == 1, err == nil)
		again, err := app.SlashingKeeper.GetValidatorSigningInfo(ctx, consAddr)
		require.NoError(t, err)
		require.Equal(t, signInfo.JailedUntil, again.JailedUntil)
	}

	// Next EndBlock evicts the jailed validator from the active set.
	_, err = app.StakingKeeper.EndBlocker(ctx)
	require.NoError(t, err)
	valAfterEnd, err := app.StakingKeeper.GetValidator(ctx, targetValAddr)
	require.NoError(t, err)
	require.False(t, valAfterEnd.IsBonded(), "jailed validator must be evicted at EndBlock")

	// 3. Governance can upgrade an already-jailed validator to permanent Tombstone.
	_, err = ms.ForceJail(ctx, &types.MsgForceJail{
		Authority:        govAddr,
		ValidatorAddress: targetVal.OperatorAddress,
		Tombstone:        true,
		Reason:           "permanent ban",
	})
	require.NoError(t, err)
	require.True(t, app.SlashingKeeper.IsTombstoned(ctx, consAddr), "validator must be permanently tombstoned")

	// 4. Governance SpendSlashPool pays out confiscated funds from slash_pool.
	payout := sdk.NewCoins(sdk.NewCoin(denom, math.NewIntWithDecimal(50, 18)))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, types.MinerPoolName, payout))
	require.NoError(t, app.BankKeeper.SendCoinsFromModuleToModule(ctx, types.MinerPoolName, types.SlashPoolName, payout))

	beforeBal := app.BankKeeper.GetBalance(ctx, recipient, denom).Amount
	_, err = ms.SpendSlashPool(ctx, &types.MsgSpendSlashPool{
		Authority: govAddr,
		Recipient: recipient.String(),
		Amount:    payout,
	})
	require.NoError(t, err)

	afterBal := app.BankKeeper.GetBalance(ctx, recipient, denom).Amount
	require.Equal(t, beforeBal.Add(payout[0].Amount), afterBal)
	require.True(t, app.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(types.SlashPoolName), denom).IsZero())
}
