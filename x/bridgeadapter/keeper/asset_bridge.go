package keeper

import (
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/bcp-innovations/hyperlane-cosmos/util"

	"github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
)

// ===== rate-limit state =====

// GetRateLimitState returns today's global usage. A stored day that is not today
// reads as zero, which is how the counters roll over without an EndBlocker.
func (k Keeper) GetRateLimitState(ctx sdk.Context) types.RateLimitState {
	today := types.DayOf(ctx.BlockTime().Unix())

	bz := ctx.KVStore(k.storeKey).Get(types.KeyRateLimit)
	if bz == nil {
		return freshRateLimitState(today)
	}
	var s types.RateLimitState
	if err := k.cdc.Unmarshal(bz, &s); err != nil {
		panic(fmt.Errorf("failed to unmarshal bridge rate limit state: %w", err))
	}
	if s.Day != today {
		return freshRateLimitState(today)
	}

	// UsedInbound is newer than the records already in the store: a state written
	// before the field existed unmarshals it as a nil Int, and nil panics on the
	// first Add. Normalising on read covers both that and a genesis import that
	// omitted it, without needing a migration whose only job is to write zeros.
	if s.UsedInbound.IsNil() {
		s.UsedInbound = math.ZeroInt()
	}
	if s.Used.IsNil() {
		s.Used = math.ZeroInt()
	}
	if s.UsedLarge.IsNil() {
		s.UsedLarge = math.ZeroInt()
	}
	return s
}

func freshRateLimitState(day int64) types.RateLimitState {
	return types.RateLimitState{
		Day:         day,
		Used:        math.ZeroInt(),
		UsedLarge:   math.ZeroInt(),
		UsedInbound: math.ZeroInt(),
	}
}

func (k Keeper) setRateLimitState(ctx sdk.Context, s types.RateLimitState) error {
	bz, err := k.cdc.Marshal(&s)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.KeyRateLimit, bz)
	return nil
}

// GetAddressUsage returns one address's OUTBOUND usage today, zero if the
// record belongs to an earlier day.
func (k Keeper) GetAddressUsage(ctx sdk.Context, addr string) math.Int {
	return k.usageAt(ctx, types.AddressUsageKey(addr))
}

// GetInboundAddressUsage returns one recipient's INBOUND usage today. Tracked
// separately from outbound: the two directions have independent budgets.
func (k Keeper) GetInboundAddressUsage(ctx sdk.Context, addr string) math.Int {
	return k.usageAt(ctx, types.InboundAddressUsageKey(addr))
}

func (k Keeper) usageAt(ctx sdk.Context, key []byte) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(key)
	if bz == nil {
		return math.ZeroInt()
	}
	var u types.AddressUsage
	if err := k.cdc.Unmarshal(bz, &u); err != nil {
		panic(fmt.Errorf("failed to unmarshal bridge address usage: %w", err))
	}
	// A record from an earlier day reads as zero, which is how the counters
	// roll over without an EndBlocker sweep.
	if u.Day != types.DayOf(ctx.BlockTime().Unix()) || u.Used.IsNil() {
		return math.ZeroInt()
	}
	return u.Used
}

func (k Keeper) setAddressUsage(ctx sdk.Context, addr string, used math.Int) error {
	return k.setUsageAt(ctx, types.AddressUsageKey(addr), used)
}

func (k Keeper) setInboundAddressUsage(ctx sdk.Context, addr string, used math.Int) error {
	return k.setUsageAt(ctx, types.InboundAddressUsageKey(addr), used)
}

func (k Keeper) setUsageAt(ctx sdk.Context, key []byte, used math.Int) error {
	u := types.AddressUsage{Day: types.DayOf(ctx.BlockTime().Unix()), Used: used}
	bz, err := k.cdc.Marshal(&u)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(key, bz)
	return nil
}

// Limits resolves the effective caps for the current block.
func (k Keeper) Limits(ctx sdk.Context) types.Limits {
	return types.ResolveLimits(
		k.GetParams(ctx),
		k.tokenomicsKeeper.MigrationPoolBalance(ctx),
		k.tokenomicsKeeper.MigrationPoolTotal(ctx),
	)
}

// ===== outbound =====

// ExecuteBridgeOut locks ATOS in the migration pool and dispatches a Hyperlane message
// so Ethereum releases the matching ERC20.
//
// The ATOS is locked, not burned: neither side of this bridge can mint, so the
// pool IS the counterparty that funds inbound transfers. Burning here would make
// the bridge one-way after the pool ran dry.
func (k Keeper) ExecuteBridgeOut(
	ctx sdk.Context,
	sender sdk.AccAddress,
	recipient []byte,
	amount math.Int,
	maxFee sdk.Coins,
) (util.HexAddress, math.Int, error) {
	params := k.GetParams(ctx)
	if !params.BridgeEnabled {
		return util.HexAddress{}, math.ZeroInt(), types.ErrBridgeDisabled
	}
	if len(params.MailboxId) != types.HexAddressLen || len(params.RemoteBridgeVault) != types.HexAddressLen {
		return util.HexAddress{}, math.ZeroInt(), fmt.Errorf(
			"%w: mailbox_id and remote_bridge_vault must both be set", types.ErrNotConfigured)
	}
	if len(recipient) != types.HexAddressLen {
		return util.HexAddress{}, math.ZeroInt(), fmt.Errorf(
			"%w: recipient must be %d bytes", types.ErrInvalidPayload, types.HexAddressLen)
	}

	// Convert before charging anything. A non-multiple of the peg is refused
	// rather than truncated: truncating would lock the full ATOS here while asking
	// Ethereum for less, quietly confiscating the difference.
	erc20Amount, err := types.AtosToErc20(amount, params.AtosPerErc20)
	if err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	limits := k.Limits(ctx)
	rl := k.GetRateLimitState(ctx)
	addrUsed := k.GetAddressUsage(ctx, sender.String())
	if err := types.CheckOutbound(limits, amount, rl.Used, rl.UsedLarge, addrUsed); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	// V2 per-address bridge-out quota check (anti-Sybil snapshot whitelist +
	// free in/out for newly bridged-in new ATOS). Checked before touching bank
	// or dispatching so a rejected transfer leaves no partial state.
	if err := k.checkBridgeOutQuota(ctx, sender.String(), amount); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	// Lock the ATOS first. If the dispatch below fails the whole message reverts,
	// so there is no window where the coins are gone without a message — but doing
	// it in this order also means a dispatch failure cannot leave Ethereum owing
	// ERC20 for ATOS that was never locked.
	coins := sdk.NewCoins(sdk.NewCoin(k.tokenomicsKeeper.BaseDenom(), amount))
	if err := k.bankKeeper.SendCoinsFromAccountToModule(
		ctx, sender, k.tokenomicsKeeper.MigrationPoolName(), coins,
	); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	body, err := types.BuildAssetPayload(recipient, erc20Amount)
	if err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	var mailboxID, vault, assetApp util.HexAddress
	copy(mailboxID[:], params.MailboxId)
	copy(vault[:], params.RemoteBridgeVault)
	state := k.GetReceiptState(ctx)
	if len(state.AssetAppId) != types.HexAddressLen {
		return util.HexAddress{}, math.ZeroInt(), types.ErrAppNotInitialized
	}
	copy(assetApp[:], state.AssetAppId)

	msgID, err := k.coreKeeper.DispatchMessage(
		ctx,
		mailboxID,
		assetApp, // sender: this app, so Ethereum can verify provenance the same way we do
		maxFee,
		params.EthereumDomain,
		vault,
		body,
		// GasLimit has to be set even while no paying hook is attached. It is a
		// math.Int, whose zero value is a nil big.Int, and an interchain gas
		// paymaster adds gas_overhead to it before anything else (hook_igp.go:118)
		// -- which panics on nil rather than erroring. Leaving it out would make
		// the first bridge-out after a hook is attached abort, pointing at
		// hyperlane rather than at this line.
		util.StandardHookMetadata{
			Address:  sender,
			GasLimit: params.EffectiveDestinationGas(),
		},
		// nil: use the mailbox's configured default hook. Never a hook chosen
		// here -- the parameter is the documented way to bypass a hook, and the
		// one hook that must not be bypassed is whichever one charges.
		nil,
	)
	if err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	// Book usage only after everything succeeded, so a rejected transfer does not
	// consume someone else's allowance.
	rl.Used = rl.Used.Add(amount)
	if !limits.IsSmall(amount) {
		rl.UsedLarge = rl.UsedLarge.Add(amount)
	}
	if err := k.setRateLimitState(ctx, rl); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}
	if err := k.setAddressUsage(ctx, sender.String(), addrUsed.Add(amount)); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}
	if err := k.consumeBridgeOutQuota(ctx, sender.String(), amount); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	state.TotalBridgedOut = state.TotalBridgedOut.Add(amount)
	if err := k.SetReceiptState(ctx, state); err != nil {
		return util.HexAddress{}, math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeBridgeOut,
		sdk.NewAttribute(types.AttributeKeySender, sender.String()),
		sdk.NewAttribute(types.AttributeKeyAmount, amount.String()),
		sdk.NewAttribute(types.AttributeKeyErc20Amount, erc20Amount.String()),
		sdk.NewAttribute(types.AttributeKeyMessageID, msgID.String()),
	))

	return msgID, erc20Amount, nil
}

// ===== inbound =====

// handleAssetTransfer releases ATOS from the migration pool for ERC20 that
// Ethereum has already locked.
//
// There is deliberately NO rate limit here. The ERC20 is committed on the other
// side by the time this runs, so refusing a valid transfer would strand the
// user's funds rather than delay them. Inbound volume is limited at the source,
// in the Ethereum contract, where a rejection costs the sender nothing.
//
// A pool that cannot cover the transfer is the one case that does return an
// error, and that is the right behavior rather than a partial release:
// Hyperlane keeps the message deliverable, so the transfer completes once the
// pool is topped up from the project pool. Deferring is recoverable; a partial
// release is not.
func (k Keeper) handleAssetTransfer(ctx sdk.Context, message util.HyperlaneMessage) error {
	params := k.GetParams(ctx)
	if !params.BridgeEnabled {
		return types.ErrBridgeDisabled
	}
	if message.Origin != params.EthereumDomain {
		return fmt.Errorf("%w: got domain %d, want %d",
			types.ErrWrongOrigin, message.Origin, params.EthereumDomain)
	}
	if len(params.RemoteBridgeVault) != types.HexAddressLen ||
		string(params.RemoteBridgeVault) != string(message.Sender[:]) {
		return fmt.Errorf("%w: %s is not the configured bridge vault",
			types.ErrWrongSender, message.Sender.String())
	}

	recipientBz, erc20Amount, err := types.ParseAssetPayload(message.Body)
	if err != nil {
		return err
	}
	if !erc20Amount.IsPositive() {
		return types.ErrInvalidAmount
	}

	// Hyperlane addresses are 32 bytes with a Cosmos account left-padded into the
	// low 20; anything else is a payload for a different chain's address format
	// and must not be coerced into an account here.
	recipient, err := types.CosmosAddressFromHyperlane(recipientBz)
	if err != nil {
		return err
	}

	atosAmount, err := types.Erc20ToAtos(erc20Amount, params.AtosPerErc20)
	if err != nil {
		return err
	}

	available := k.tokenomicsKeeper.MigrationPoolBalance(ctx)
	if available.LT(atosAmount) {
		return fmt.Errorf("%w: need %s, pool holds %s",
			types.ErrPoolInsufficient, atosAmount, available)
	}

	// Circuit breaker on the day's total payout. Checked before any coins move,
	// so a rejection leaves no partial state.
	//
	// Rejecting returns an error, which leaves the Hyperlane message undelivered
	// rather than consuming it -- the ERC20 is already locked on Ethereum, so
	// dropping the message would strand it permanently. The relayer retries on a
	// widening backoff and dry-runs first, so the wait costs no gas and a
	// same-day retry lands once the counter rolls over at UTC midnight.
	rl := k.GetRateLimitState(ctx)
	recipientUsed := k.GetInboundAddressUsage(ctx, recipient.String())
	if err := types.CheckInbound(k.Limits(ctx), atosAmount, rl.UsedInbound, recipientUsed); err != nil {
		ctx.EventManager().EmitEvent(sdk.NewEvent(
			types.EventTypeInboundCapped,
			sdk.NewAttribute(types.AttributeKeyAmount, atosAmount.String()),
			sdk.NewAttribute(types.AttributeKeyUsedInbound, rl.UsedInbound.String()),
			sdk.NewAttribute(types.AttributeKeyInboundCap, k.Limits(ctx).Inbound.String()),
			sdk.NewAttribute(types.AttributeKeyRecipient, recipient.String()),
			sdk.NewAttribute(types.AttributeKeyMessageID, message.Id().String()),
		))
		return err
	}

	coins := sdk.NewCoins(sdk.NewCoin(k.tokenomicsKeeper.BaseDenom(), atosAmount))
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(
		ctx, k.tokenomicsKeeper.MigrationPoolName(), recipient, coins,
	); err != nil {
		return err
	}

	// Credit 1:1 FreeQuota when V2 quota enforcement is active so newly
	// bridged-in V2 ATOS is always 100% freely exitable.
	if k.IsBridgeOutQuotaEnabled(ctx) {
		if err := k.CreditFreeQuota(ctx, recipient.String(), atosAmount); err != nil {
			return err
		}
	}

	state := k.GetReceiptState(ctx)
	state.TotalBridgedIn = state.TotalBridgedIn.Add(atosAmount)
	if err := k.SetReceiptState(ctx, state); err != nil {
		return err
	}

	// Re-read rather than reusing `rl`: GetRateLimitState rolls the day over
	// lazily, and the coin movement above cannot change it, but re-reading keeps
	// this correct if anything is ever inserted between the two.
	if err := k.setInboundAddressUsage(ctx, recipient.String(),
		recipientUsed.Add(atosAmount)); err != nil {
		return err
	}

	rl = k.GetRateLimitState(ctx)
	rl.UsedInbound = rl.UsedInbound.Add(atosAmount)
	if err := k.setRateLimitState(ctx, rl); err != nil {
		return err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeBridgeIn,
		sdk.NewAttribute(types.AttributeKeyRecipient, recipient.String()),
		sdk.NewAttribute(types.AttributeKeyAmount, atosAmount.String()),
		sdk.NewAttribute(types.AttributeKeyErc20Amount, erc20Amount.String()),
		sdk.NewAttribute(types.AttributeKeyMessageID, message.Id().String()),
	))

	return nil
}
