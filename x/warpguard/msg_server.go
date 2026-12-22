package warpguard

import (
	"context"
	"fmt"

	errorsmod "cosmossdk.io/errors"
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

	// Verify the token has an active ISM (either explicit token.IsmId or a
	// non-zero mailbox DefaultIsm) before opening any cross-chain route.
	token, err := s.warpKeeper.HypTokens.Get(ctx, msg.TokenId.GetInternalId())
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrNotFound, "token %s not found", msg.TokenId.String())
	}
	if token.IsmId == nil {
		if s.coreKeeper == nil {
			return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "token ism_id must be explicitly set")
		}
		mb, err := s.coreKeeper.GetMailbox(ctx, token.OriginMailbox)
		if err != nil {
			return nil, err
		}
		if mb.DefaultIsm.IsZeroAddress() {
			return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "cannot enroll router: neither token ism_id nor mailbox default_ism is set")
		}
	} else if token.IsmId.IsZeroAddress() {
		return nil, errorsmod.Wrap(sdkerrors.ErrInvalidRequest, "cannot enroll router with zero ism_id")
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
