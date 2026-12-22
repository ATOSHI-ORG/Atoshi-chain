package warpguard

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/types/module"

	hlwarp "github.com/bcp-innovations/hyperlane-cosmos/x/warp"
	hlwarpkeeper "github.com/bcp-innovations/hyperlane-cosmos/x/warp/keeper"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"
)

// AppModule wraps hyperlane-cosmos's x/warp AppModule so its gRPC MsgServer
// uses Atoshi's GuardedMsgServer while keeping genesis, CLI, codec, and query
// behavior identical to upstream.
type AppModule struct {
	hlwarp.AppModule

	warpKeeper  hlwarpkeeper.Keeper
	coreKeeper  CoreMailboxReader
	erc20Keeper ERC20Registrar
	authority   string
	baseDenom   string
	atoxDenom   string
}

// NewAppModule constructs a hardened x/warp AppModule.
func NewAppModule(
	cdc codec.Codec,
	warpKeeper hlwarpkeeper.Keeper,
	coreKeeper CoreMailboxReader,
	erc20Keeper ERC20Registrar,
	authority string,
	baseDenom string,
	atoxDenom string,
) AppModule {
	return AppModule{
		AppModule:   hlwarp.NewAppModule(cdc, warpKeeper),
		warpKeeper:  warpKeeper,
		coreKeeper:  coreKeeper,
		erc20Keeper: erc20Keeper,
		authority:   authority,
		baseDenom:   baseDenom,
		atoxDenom:   atoxDenom,
	}
}

// RegisterServices registers Atoshi's GuardedMsgServer and upstream's QueryServer.
func (am AppModule) RegisterServices(cfg module.Configurator) {
	hlwarptypes.RegisterMsgServer(
		cfg.MsgServer(),
		NewMsgServer(
			am.warpKeeper,
			am.coreKeeper,
			am.erc20Keeper,
			am.authority,
			am.baseDenom,
			am.atoxDenom,
		),
	)
	hlwarptypes.RegisterQueryServer(cfg.QueryServer(), hlwarpkeeper.NewQueryServerImpl(am.warpKeeper))
}
