package warpguard

import (
	"context"
	"fmt"

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"

	"github.com/bcp-innovations/hyperlane-cosmos/util"
	hlcoretypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/types"
	hlwarpkeeper "github.com/bcp-innovations/hyperlane-cosmos/x/warp/keeper"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"

	erc20types "github.com/atoshi-chain/atoshi/v20/x/erc20/types"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// CoreMailboxReader is the minimal subset of hyperlane x/core keeper used to
// verify mailbox ISM configuration before enrolling remote routers.
type CoreMailboxReader interface {
	GetMailbox(ctx context.Context, mailboxId util.HexAddress) (hlcoretypes.Mailbox, error)
}

// ERC20Registrar is the minimal subset of x/erc20 keeper used to expose newly
// created Warp synthetic tokens as dynamic EVM ERC-20 precompiles.
type ERC20Registrar interface {
	RegisterWarpERC20Extension(ctx sdk.Context, denom string) (*erc20types.TokenPair, error)
}

// GuardedMsgServer wraps hyperlane-cosmos's upstream x/warp MsgServer with
// Atoshi's protocol security invariants:
//
//  1. Governance-only token creation: only the chain governance authority can
//     create synthetic or collateral Warp routes (no permissionless spam).
//  2. Protocol coin hard-ban: native ATOS (liao / active EVM denom) and ATOX
//     (aatox) are unconditionally forbidden in x/warp so they can never bypass
//     x/bridgeadapter's rate limits, bridgeOutQuota, or ATOX non-exportability.
//  3. Explicit non-zero remote routers & valid ISM: remote router enrollment
//     requires a valid non-zero 32-byte receiver contract and a configured ISM.
//  4. Non-zero transfer amounts & no ownership renouncement.
//  5. Automatic x/erc20 dynamic precompile registration for synthetic tokens so
//     EVM wallets and DEXes can trade Warp Meme/ERC-20 tokens natively.
type GuardedMsgServer struct {
	inner       hlwarptypes.MsgServer
	warpKeeper  hlwarpkeeper.Keeper
	coreKeeper  CoreMailboxReader
	erc20Keeper ERC20Registrar
	authority   string
	baseDenom   string
	atoxDenom   string
}

var _ hlwarptypes.MsgServer = GuardedMsgServer{}

// NewMsgServer creates a hardened MsgServer around upstream x/warp.
func NewMsgServer(
	warpKeeper hlwarpkeeper.Keeper,
	coreKeeper CoreMailboxReader,
	erc20Keeper ERC20Registrar,
	authority string,
	baseDenom string,
	atoxDenom string,
) GuardedMsgServer {
	return GuardedMsgServer{
		inner:       hlwarpkeeper.NewMsgServerImpl(warpKeeper),
		warpKeeper:  warpKeeper,
		coreKeeper:  coreKeeper,
		erc20Keeper: erc20Keeper,
		authority:   authority,
		baseDenom:   baseDenom,
		atoxDenom:   atoxDenom,
	}
}

func (s GuardedMsgServer) isForbiddenDenom(denom string) bool {
	if denom == "" {
		return true
	}
	if denom == s.baseDenom || denom == s.atoxDenom {
		return true
	}
	if evmDenom := evmtypes.GetEVMCoinDenom(); evmDenom != "" && denom == evmDenom {
		return true
	}
	return false
}

func (s GuardedMsgServer) CreateSyntheticToken(
	ctx context.Context,
	msg *hlwarptypes.MsgCreateSyntheticToken,
) (*hlwarptypes.MsgCreateSyntheticTokenResponse, error) {
	if msg == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "empty request")
	}
	if msg.Owner != s.authority {
		return nil, errorsmod.Wrapf(
			sdkerrors.ErrUnauthorized,
			"only governance authority (%s) may create warp synthetic tokens; got %s",
			s.authority, msg.Owner,
		)
	}

	res, err := s.inner.CreateSyntheticToken(ctx, msg)
	if err != nil {
		return nil, err
	}

	// Automatically expose the new synthetic denom ("hyperlane/<tokenId>") as a
	// dynamic EVM ERC-20 precompile so EVM wallets and DEXes can trade it with
	// zero manual wrapping.
	if s.erc20Keeper != nil {
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		denom := fmt.Sprintf("hyperlane/%s", res.Id.String())
		if _, err := s.erc20Keeper.RegisterWarpERC20Extension(sdkCtx, denom); err != nil {
			return nil, errorsmod.Wrapf(err, "failed to register ERC-20 precompile for warp synthetic denom %s", denom)
		}
	}

	return res, nil
}

func (s GuardedMsgServer) CreateCollateralToken(
	ctx context.Context,
	msg *hlwarptypes.MsgCreateCollateralToken,
) (*hlwarptypes.MsgCreateCollateralTokenResponse, error) {
	if msg == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "empty request")
	}
	if msg.Owner != s.authority {
		return nil, errorsmod.Wrapf(
			sdkerrors.ErrUnauthorized,
			"only governance authority (%s) may create warp collateral tokens; got %s",
			s.authority, msg.Owner,
		)
	}
	if s.isForbiddenDenom(msg.OriginDenom) {
		return nil, errorsmod.Wrapf(
			sdkerrors.ErrInvalidRequest,
			"denom %q is forbidden in x/warp (native ATOS must use x/bridgeadapter; ATOX is non-exportable)",
			msg.OriginDenom,
		)
	}

	return s.inner.CreateCollateralToken(ctx, msg)
}

func (s GuardedMsgServer) SetToken(
	ctx context.Context,
	msg *hlwarptypes.MsgSetToken,
) (*hlwarptypes.MsgSetTokenResponse, error) {
	if msg == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "empty request")
	}
	if msg.RenounceOwnership {
		return nil, errorsmod.Wrap(
			sdkerrors.ErrInvalidRequest,
			"renouncing warp token ownership is disabled; governance retains bridge control",
		)
	}
	if msg.IsmId != nil && msg.IsmId.IsZeroAddress() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "ism_id cannot be zero address")
	}

	return s.inner.SetToken(ctx, msg)
}

func (s GuardedMsgServer) EnrollRemoteRouter(
	ctx context.Context,
	msg *hlwarptypes.MsgEnrollRemoteRouter,
) (*hlwarptypes.MsgEnrollRemoteRouterResponse, error) {
	if msg == nil || msg.RemoteRouter == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "remote router required")
	}
	receiver, err := util.DecodeHexAddress(msg.RemoteRouter.ReceiverContract)
	if err != nil || receiver.IsZeroAddress() {
		return nil, errorsmod.Wrapf(
			sdkerrors.ErrInvalidRequest,
			"remote router receiver_contract must be a valid non-zero 32-byte hex address: %q",
			msg.RemoteRouter.ReceiverContract,
		)
	}

	// Require an explicit per-token ISM before opening any cross-chain route.
	// The mailbox default ISM is NOT accepted as a fallback: mailbox creation is
	// permissionless (mainnet already carries five mailboxes created by the
	// 2026 attacker address), and a mailbox owner can repoint its default ISM
	// at any time. A warp route must name the 3-of-5 multisig ISM itself.
	token, err := s.warpKeeper.HypTokens.Get(ctx, msg.TokenId.GetInternalId())
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrNotFound, "token %s not found", msg.TokenId.String())
	}
	if token.IsmId == nil || token.IsmId.IsZeroAddress() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest,
			"cannot enroll router: set an explicit token ism_id (MsgSetToken) first; the mailbox default ISM is not trusted")
	}

	return s.inner.EnrollRemoteRouter(ctx, msg)
}

func (s GuardedMsgServer) UnrollRemoteRouter(
	ctx context.Context,
	msg *hlwarptypes.MsgUnrollRemoteRouter,
) (*hlwarptypes.MsgUnrollRemoteRouterResponse, error) {
	return s.inner.UnrollRemoteRouter(ctx, msg)
}

func (s GuardedMsgServer) RemoteTransfer(
	ctx context.Context,
	msg *hlwarptypes.MsgRemoteTransfer,
) (*hlwarptypes.MsgRemoteTransferResponse, error) {
	if msg == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "empty request")
	}
	if msg.Amount.IsNil() || !msg.Amount.IsPositive() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidCoins, "remote transfer amount must be positive")
	}
	if msg.Recipient.IsZeroAddress() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidAddress, "remote transfer recipient cannot be zero address")
	}
	// A caller-chosen post-dispatch hook replaces the mailbox default hook.
	// With the IGP as required hook and the merkle tree hook as default, a
	// custom hook would drop the message from the merkle tree: validators never
	// sign it, it is never delivered, and the synthetic tokens are already
	// burned. Always use the mailbox defaults.
	if msg.CustomHookId != nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest,
			"custom_hook_id is not allowed; warp transfers always use the mailbox hooks")
	}
	if msg.CustomHookMetadata != "" {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "custom_hook_metadata is not allowed")
	}

	// Upstream calls gasLimit.IsZero() and sdk.NewCoins(maxFee) directly; both
	// panic on an unset math.Int (nil big.Int). A wallet that omits gas_limit
	// or max_fee would hit a panic instead of a clean error. Normalize on a
	// copy: zero gas_limit means "use the enrolled router gas", and a zero
	// max_fee yields the IGP's explicit "maxFee is required" once fees are on.
	normalized := *msg
	if normalized.GasLimit.IsNil() {
		normalized.GasLimit = math.ZeroInt()
	}
	if normalized.MaxFee.Amount.IsNil() {
		normalized.MaxFee = sdk.Coin{Denom: s.baseDenom, Amount: math.ZeroInt()}
	}
	if normalized.MaxFee.Denom == "" {
		normalized.MaxFee.Denom = s.baseDenom
	}
	msg = &normalized

	// Defense-in-depth: refuse any transfer whose underlying token denom is
	// ATOS or ATOX even if somehow present in genesis/state.
	token, err := s.warpKeeper.HypTokens.Get(ctx, msg.TokenId.GetInternalId())
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrNotFound, "token %s not found", msg.TokenId.String())
	}
	if s.isForbiddenDenom(token.OriginDenom) {
		return nil, errorsmod.Wrapf(
			sdkerrors.ErrUnauthorized,
			"denom %q is forbidden from leaving via x/warp",
			token.OriginDenom,
		)
	}

	return s.inner.RemoteTransfer(ctx, msg)
}
