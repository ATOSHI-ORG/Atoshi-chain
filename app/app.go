// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	reflectionv1 "cosmossdk.io/api/cosmos/reflection/v1"
	"cosmossdk.io/client/v2/autocli"
	"cosmossdk.io/core/appmodule"
	runtimeservices "github.com/cosmos/cosmos-sdk/runtime/services"
	"github.com/cosmos/gogoproto/proto"

	"github.com/gorilla/mux"
	"github.com/rakyll/statik/fs"
	"github.com/spf13/cast"

	abci "github.com/cometbft/cometbft/abci/types"
	tmos "github.com/cometbft/cometbft/libs/os"
	dbm "github.com/cosmos/cosmos-db"

	errorsmod "cosmossdk.io/errors"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/cosmos/cosmos-sdk/client/grpc/node"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/server/api"
	"github.com/cosmos/cosmos-sdk/server/config"
	testdata_pulsar "github.com/cosmos/cosmos-sdk/testutil/testdata/testpb"
	"github.com/cosmos/cosmos-sdk/types/msgservice"

	clienthelpers "cosmossdk.io/client/v2/helpers"
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/evidence"
	evidencekeeper "cosmossdk.io/x/evidence/keeper"
	evidencetypes "cosmossdk.io/x/evidence/types"
	"cosmossdk.io/x/feegrant"
	feegrantkeeper "cosmossdk.io/x/feegrant/keeper"
	feegrantmodule "cosmossdk.io/x/feegrant/module"
	"cosmossdk.io/x/upgrade"
	upgradekeeper "cosmossdk.io/x/upgrade/keeper"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/mempool"
	"github.com/cosmos/cosmos-sdk/types/module"
	sigtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/version"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authcodec "github.com/cosmos/cosmos-sdk/x/auth/codec"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	txmodule "github.com/cosmos/cosmos-sdk/x/auth/tx/config"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	authzmodule "github.com/cosmos/cosmos-sdk/x/authz/module"
	"github.com/cosmos/cosmos-sdk/x/bank"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/consensus"
	distr "github.com/cosmos/cosmos-sdk/x/distribution"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govclient "github.com/cosmos/cosmos-sdk/x/gov/client"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/cosmos/cosmos-sdk/x/params"
	paramsclient "github.com/cosmos/cosmos-sdk/x/params/client"
	paramskeeper "github.com/cosmos/cosmos-sdk/x/params/keeper"
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	"github.com/cosmos/cosmos-sdk/x/slashing"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	sdkstaking "github.com/cosmos/cosmos-sdk/x/staking"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/ibc-go/modules/capability"
	capabilitykeeper "github.com/cosmos/ibc-go/modules/capability/keeper"
	capabilitytypes "github.com/cosmos/ibc-go/modules/capability/types"
	ibctransfer "github.com/cosmos/ibc-go/v8/modules/apps/transfer"
	ibctransfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	ibc "github.com/cosmos/ibc-go/v8/modules/core"
	ibcclienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	ibcconnectiontypes "github.com/cosmos/ibc-go/v8/modules/core/03-connection/types"
	porttypes "github.com/cosmos/ibc-go/v8/modules/core/05-port/types"
	ibcexported "github.com/cosmos/ibc-go/v8/modules/core/exported"
	ibckeeper "github.com/cosmos/ibc-go/v8/modules/core/keeper"
	ibctm "github.com/cosmos/ibc-go/v8/modules/light-clients/07-tendermint"
	ibctesting "github.com/cosmos/ibc-go/v8/testing"
	ibctestingtypes "github.com/cosmos/ibc-go/v8/testing/types"

	ratelimit "github.com/cosmos/ibc-apps/modules/rate-limiting/v8"
	ratelimitkeeper "github.com/cosmos/ibc-apps/modules/rate-limiting/v8/keeper"
	ratelimittypes "github.com/cosmos/ibc-apps/modules/rate-limiting/v8/types"

	ica "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts"
	icahost "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/host"
	icahostkeeper "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/host/keeper"
	icahosttypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/host/types"
	icatypes "github.com/cosmos/ibc-go/v8/modules/apps/27-interchain-accounts/types"

	consensusparamkeeper "github.com/cosmos/cosmos-sdk/x/consensus/keeper"
	consensusparamtypes "github.com/cosmos/cosmos-sdk/x/consensus/types"

	"github.com/atoshi-chain/atoshi/v20/encoding"
	"github.com/atoshi-chain/atoshi/v20/x/evm/core/vm"

	// unnamed import of statik for swagger UI support
	_ "github.com/atoshi-chain/atoshi/v20/client/docs/statik"
	"github.com/atoshi-chain/atoshi/v20/utils"

	atoshitypes "github.com/atoshi-chain/atoshi/v20/types"
	"github.com/atoshi-chain/atoshi/v20/x/epochs"
	epochskeeper "github.com/atoshi-chain/atoshi/v20/x/epochs/keeper"
	epochstypes "github.com/atoshi-chain/atoshi/v20/x/epochs/types"
	"github.com/atoshi-chain/atoshi/v20/x/evm"
	evmkeeper "github.com/atoshi-chain/atoshi/v20/x/evm/keeper"
	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
	inflation "github.com/atoshi-chain/atoshi/v20/x/inflation/v1"
	inflationkeeper "github.com/atoshi-chain/atoshi/v20/x/inflation/v1/keeper"
	inflationtypes "github.com/atoshi-chain/atoshi/v20/x/inflation/v1/types"

	"github.com/atoshi-chain/atoshi/v20/app/ante"
	ethante "github.com/atoshi-chain/atoshi/v20/app/ante/evm"
	"github.com/atoshi-chain/atoshi/v20/app/post"
	v20 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20"
	v20_1 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20_1"
	v20_2 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20_2"
	v20_3 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20_3"
	v20_4 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20_4"
	v20_5 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v20_5"
	v22_0_0 "github.com/atoshi-chain/atoshi/v20/app/upgrades/v22_0_0"
	srvflags "github.com/atoshi-chain/atoshi/v20/server/flags"
	"github.com/atoshi-chain/atoshi/v20/x/erc20"
	erc20keeper "github.com/atoshi-chain/atoshi/v20/x/erc20/keeper"
	erc20types "github.com/atoshi-chain/atoshi/v20/x/erc20/types"
	"github.com/atoshi-chain/atoshi/v20/x/feemarket"
	feemarketkeeper "github.com/atoshi-chain/atoshi/v20/x/feemarket/keeper"
	feemarkettypes "github.com/atoshi-chain/atoshi/v20/x/feemarket/types"
	oracle "github.com/atoshi-chain/atoshi/v20/x/oracle"
	oraclekeeper "github.com/atoshi-chain/atoshi/v20/x/oracle/keeper"
	oracletypes "github.com/atoshi-chain/atoshi/v20/x/oracle/types"
	"github.com/atoshi-chain/atoshi/v20/x/staking"
	stakingkeeper "github.com/atoshi-chain/atoshi/v20/x/staking/keeper"
	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy"
	validatorpolicykeeper "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/keeper"
	validatorpolicytypes "github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
	"github.com/atoshi-chain/atoshi/v20/x/warpguard"
	hlcore "github.com/bcp-innovations/hyperlane-cosmos/x/core"
	hlcorekeeper "github.com/bcp-innovations/hyperlane-cosmos/x/core/keeper"
	hlcoretypes "github.com/bcp-innovations/hyperlane-cosmos/x/core/types"
	hlwarpkeeper "github.com/bcp-innovations/hyperlane-cosmos/x/warp/keeper"
	hlwarptypes "github.com/bcp-innovations/hyperlane-cosmos/x/warp/types"

	atox "github.com/atoshi-chain/atoshi/v20/x/atox"
	atoxkeeper "github.com/atoshi-chain/atoshi/v20/x/atox/keeper"
	atoxtypes "github.com/atoshi-chain/atoshi/v20/x/atox/types"
	atoxwrapper "github.com/atoshi-chain/atoshi/v20/x/atox/wrapper"
	bridgeadapter "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter"
	bakeeper "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/keeper"
	batypes "github.com/atoshi-chain/atoshi/v20/x/bridgeadapter/types"
	energy "github.com/atoshi-chain/atoshi/v20/x/energy"
	energykeeper "github.com/atoshi-chain/atoshi/v20/x/energy/keeper"
	energytypes "github.com/atoshi-chain/atoshi/v20/x/energy/types"
	tokenomics "github.com/atoshi-chain/atoshi/v20/x/tokenomics"
	tokenomicskeeper "github.com/atoshi-chain/atoshi/v20/x/tokenomics/keeper"
	tokenomicstypes "github.com/atoshi-chain/atoshi/v20/x/tokenomics/types"
	"github.com/atoshi-chain/atoshi/v20/x/vesting"
	vestingkeeper "github.com/atoshi-chain/atoshi/v20/x/vesting/keeper"
	vestingtypes "github.com/atoshi-chain/atoshi/v20/x/vesting/types"

	// NOTE: override ICS20 keeper to support IBC transfers of ERC20 tokens
	"github.com/atoshi-chain/atoshi/v20/x/ibc/transfer"
	transferkeeper "github.com/atoshi-chain/atoshi/v20/x/ibc/transfer/keeper"

	memiavlstore "github.com/crypto-org-chain/cronos/store"

	// Force-load the tracer engines to trigger registration due to Go-Ethereum v1.10.15 changes
	_ "github.com/atoshi-chain/atoshi/v20/x/evm/core/tracers/js"
	_ "github.com/atoshi-chain/atoshi/v20/x/evm/core/tracers/native"
)

func init() {
	var err error
	DefaultNodeHome, err = clienthelpers.GetNodeHomeDirectory(".atoshid")
	if err != nil {
		panic(err)
	}

	// manually update the power reduction by replacing micro (u) -> atto (a) atoshi
	sdk.DefaultPowerReduction = atoshitypes.PowerReduction
	// modify fee market parameter defaults through global
	feemarkettypes.DefaultMinGasPrice = MainnetMinGasPrices
	feemarkettypes.DefaultMinGasMultiplier = MainnetMinGasMultiplier
	// modify default min commission to 5%
	stakingtypes.DefaultMinCommissionRate = math.LegacyNewDecWithPrec(5, 2)
}

// Name defines the application binary name
const Name = "atoshid"

var (
	// DefaultNodeHome default home directories for the application daemon
	DefaultNodeHome string

	// module account permissions
	maccPerms = map[string][]string{
		authtypes.FeeCollectorName:        {authtypes.Burner},
		distrtypes.ModuleName:             nil,
		stakingtypes.BondedPoolName:       {authtypes.Burner, authtypes.Staking},
		stakingtypes.NotBondedPoolName:    {authtypes.Burner, authtypes.Staking},
		govtypes.ModuleName:               {authtypes.Burner},
		ibctransfertypes.ModuleName:       {authtypes.Minter, authtypes.Burner},
		icatypes.ModuleName:               nil,
		evmtypes.ModuleName:               {authtypes.Minter, authtypes.Burner}, // used for secure addition and subtraction of balance using module account
		inflationtypes.ModuleName:         {authtypes.Minter},
		erc20types.ModuleName:             {authtypes.Minter, authtypes.Burner},
		oracletypes.ModuleName:            nil,
		tokenomicstypes.ModuleName:        {authtypes.Minter},
		tokenomicstypes.MinerPoolName:     {authtypes.Minter},
		tokenomicstypes.ProjectPoolName:   {authtypes.Minter},
		tokenomicstypes.MigrationPoolName: {authtypes.Minter},
		// No permissions on purpose: slash_pool only holds confiscated
		// validator self-stake and releases it via governance MsgSpendSlashPool.
		tokenomicstypes.SlashPoolName: nil,
		// Minter to emit ATOX as block rewards; Burner because the ATOX transfer
		// fee is burned, which is what recycles it back into the mining pool.
		atoxtypes.ModuleName:       {authtypes.Minter, authtypes.Burner},
		atoxtypes.ExchangePoolName: nil,
		// No permissions on purpose. x/core never mints or burns; the account
		// only holds interchain gas-paymaster fees that relayers pay in and the
		// IGP owner claims out. Granting Minter to a bridge module would let a
		// compromised mailbox print the gas token.
		hlcoretypes.ModuleName: nil,
		// x/warp needs Minter+Burner for Synthetic tokens ("hyperlane/<id>",
		// such as the 100B legacy Meme token). Native ATOS (liao) and ATOX
		// (aatox) are strictly hard-banned in x/warpguard and cannot be
		// registered or transferred through x/warp.
		hlwarptypes.ModuleName:           {authtypes.Minter, authtypes.Burner},
		energytypes.ModuleName:           nil,
		energytypes.LockedEnergyPoolName: nil,
		ratelimittypes.ModuleName:        nil,
	}
)

var (
	_ servertypes.Application = (*Atoshi)(nil)
	_ ibctesting.TestingApp   = (*Atoshi)(nil)
	_ runtime.AppI            = (*Atoshi)(nil)
)

// Evmos implements an extended ABCI application. It is an application
// that may process transactions through Ethereum's EVM running atop of
// Tendermint consensus.
type Atoshi struct {
	*baseapp.BaseApp

	// encoding
	cdc               *codec.LegacyAmino
	appCodec          codec.Codec
	interfaceRegistry types.InterfaceRegistry
	txConfig          client.TxConfig

	invCheckPeriod uint

	// keys to access the substores
	keys    map[string]*storetypes.KVStoreKey
	tkeys   map[string]*storetypes.TransientStoreKey
	memKeys map[string]*storetypes.MemoryStoreKey

	// keepers
	AccountKeeper         authkeeper.AccountKeeper
	BankKeeper            bankkeeper.Keeper
	CapabilityKeeper      *capabilitykeeper.Keeper
	StakingKeeper         stakingkeeper.Keeper
	ValidatorPolicyKeeper validatorpolicykeeper.Keeper
	SlashingKeeper        slashingkeeper.Keeper
	DistrKeeper           distrkeeper.Keeper
	GovKeeper             govkeeper.Keeper
	UpgradeKeeper         upgradekeeper.Keeper
	ParamsKeeper          paramskeeper.Keeper
	FeeGrantKeeper        feegrantkeeper.Keeper
	AuthzKeeper           authzkeeper.Keeper
	IBCKeeper             *ibckeeper.Keeper // IBC Keeper must be a pointer in the app, so we can SetRouter on it correctly
	ICAHostKeeper         icahostkeeper.Keeper
	EvidenceKeeper        evidencekeeper.Keeper
	TransferKeeper        transferkeeper.Keeper
	ConsensusParamsKeeper consensusparamkeeper.Keeper
	RateLimitKeeper       ratelimitkeeper.Keeper

	// make scoped keepers public for test purposes
	ScopedIBCKeeper      capabilitykeeper.ScopedKeeper
	ScopedTransferKeeper capabilitykeeper.ScopedKeeper

	// Ethermint keepers
	EvmKeeper       *evmkeeper.Keeper
	FeeMarketKeeper feemarketkeeper.Keeper

	// Evmos keepers
	InflationKeeper     inflationkeeper.Keeper
	Erc20Keeper         erc20keeper.Keeper
	EpochsKeeper        epochskeeper.Keeper
	VestingKeeper       vestingkeeper.Keeper
	OracleKeeper        oraclekeeper.Keeper
	TokenomicsKeeper    tokenomicskeeper.Keeper
	AtoxKeeper          atoxkeeper.Keeper
	HyperlaneKeeper     *hlcorekeeper.Keeper
	WarpKeeper          hlwarpkeeper.Keeper
	BridgeAdapterKeeper bakeeper.Keeper
	EnergyKeeper        energykeeper.Keeper

	// the module manager
	mm                 *module.Manager
	BasicModuleManager module.BasicManager

	// the configurator
	configurator module.Configurator

	// simulation manager
	sm *module.SimulationManager

	// queryMultistore used on versionDB build
	qms storetypes.MultiStore

	tpsCounter *tpsCounter
}

// SimulationManager implements runtime.AppI
func (*Atoshi) SimulationManager() *module.SimulationManager {
	panic("unimplemented")
}

// NewAtoshi returns a reference to a new initialized Ethermint application.
func NewAtoshi(
	logger log.Logger,
	db dbm.DB,
	traceStore io.Writer,
	loadLatest bool,
	skipUpgradeHeights map[int64]bool,
	homePath string,
	invCheckPeriod uint,
	appOpts servertypes.AppOptions,
	atoshiAppOptions AtoshiOptionsFn,
	baseAppOptions ...func(*baseapp.BaseApp),
) *Atoshi {
	encodingConfig := encoding.MakeConfig()
	appCodec := encodingConfig.Codec
	cdc := encodingConfig.Amino
	interfaceRegistry := encodingConfig.InterfaceRegistry

	// setup memiavl if it's enabled in config
	baseAppOptions = memiavlstore.SetupMemIAVL(logger, homePath, appOpts, false, false, baseAppOptions)

	// Setup Mempool and Proposal Handlers.
	//
	// Audit Issue-13 (round2) — POST-DEPLOYMENT REVERT (see audit
	// response round 3): the audit recommended switching from
	// mempool.NoOpMempool to mempool.DefaultPriorityMempool so the
	// priority value EnergyDeductDecorator computes in the ante chain
	// actually affects mempool ordering. That worked for pure-Cosmos
	// txs, but PriorityNonceMempool.Insert() calls
	// SignerExtractor.GetSigners(tx) which the default adapter only
	// implements for Cosmos-style txs. For EVM transactions wrapped
	// as MsgEthereumTx, the default extractor returns 0 signers and
	// PriorityNonceMempool rejects the tx with the cryptic error
	// "tx must have at least one signer" — every MetaMask transaction
	// fails with no tx hash, no logs at the dApp side.
	//
	// Evmos / Ethermint forks have historically used NoOpMempool by
	// design precisely because of this incompatibility. The proper
	// long-term fix is a custom SignerExtractor that handles both
	// Cosmos signatures AND MsgEthereumTx's eth signature recovery —
	// tracked as a separate workstream after audit round 3.
	//
	// In the meantime we revert to NoOpMempool to keep MetaMask
	// working. The priority computed in x/energy/ante/decorator.go
	// is still useful: CometBFT's own mempool gossips txs in roughly
	// arrival order and the ante chain's priority is exposed via
	// ResponseCheckTx.priority — block proposers running in priority-
	// aware mode can still use it, though the default NoOpMempool
	// does not.
	baseAppOptions = append(baseAppOptions, func(app *baseapp.BaseApp) {
		mp := mempool.NoOpMempool{}
		app.SetMempool(mp)
		handler := baseapp.NewDefaultProposalHandler(mp, app)
		app.SetPrepareProposal(handler.PrepareProposalHandler())
		app.SetProcessProposal(handler.ProcessProposalHandler())
	})

	// NOTE we use custom transaction decoder that supports the sdk.Tx interface instead of sdk.StdTx
	bApp := baseapp.NewBaseApp(
		Name,
		logger,
		db,
		encodingConfig.TxConfig.TxDecoder(),
		baseAppOptions...,
	)
	bApp.SetCommitMultiStoreTracer(traceStore)
	bApp.SetVersion(version.Version)
	bApp.SetInterfaceRegistry(interfaceRegistry)

	if err := atoshiAppOptions(bApp.ChainID()); err != nil {
		panic(err)
	}

	keys, memKeys, tkeys := StoreKeys()

	app := &Atoshi{
		BaseApp:           bApp,
		cdc:               cdc,
		appCodec:          appCodec,
		interfaceRegistry: interfaceRegistry,
		invCheckPeriod:    invCheckPeriod,
		keys:              keys,
		tkeys:             tkeys,
		memKeys:           memKeys,
	}

	// init params keeper and subspaces
	app.ParamsKeeper = initParamsKeeper(appCodec, cdc, keys[paramstypes.StoreKey], tkeys[paramstypes.TStoreKey])

	// get authority address
	authAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()

	// set the BaseApp's parameter store
	app.ConsensusParamsKeeper = consensusparamkeeper.NewKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[consensusparamtypes.StoreKey]),
		authAddr,
		runtime.EventService{},
	)
	bApp.SetParamStore(app.ConsensusParamsKeeper.ParamsStore)

	// add capability keeper and ScopeToModule for ibc module
	app.CapabilityKeeper = capabilitykeeper.NewKeeper(appCodec, keys[capabilitytypes.StoreKey], memKeys[capabilitytypes.MemStoreKey])

	scopedIBCKeeper := app.CapabilityKeeper.ScopeToModule(ibcexported.ModuleName)
	scopedTransferKeeper := app.CapabilityKeeper.ScopeToModule(ibctransfertypes.ModuleName)
	scopedICAHostKeeper := app.CapabilityKeeper.ScopeToModule(icahosttypes.SubModuleName)

	// Applications that wish to enforce statically created ScopedKeepers should call `Seal` after creating
	// their scoped modules in `NewApp` with `ScopeToModule`
	app.CapabilityKeeper.Seal()

	// use custom Ethermint account for contracts
	app.AccountKeeper = authkeeper.NewAccountKeeper(
		appCodec, runtime.NewKVStoreService(keys[authtypes.StoreKey]),
		authtypes.ProtoBaseAccount, maccPerms,
		authcodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		sdk.GetConfig().GetBech32AccountAddrPrefix(),
		authAddr,
	)
	baseBankKeeper := bankkeeper.NewBaseKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[banktypes.StoreKey]),
		app.AccountKeeper,
		app.BlockedAddrs(),
		authAddr,
		logger,
	)
	app.BankKeeper = baseBankKeeper

	// optional: enable sign mode textual by overwriting the default tx config (after setting the bank keeper)
	enabledSignModes := append(authtx.DefaultSignModes, sigtypes.SignMode_SIGN_MODE_TEXTUAL) //nolint:gocritic
	txConfigOpts := authtx.ConfigOptions{
		EnabledSignModes:           enabledSignModes,
		TextualCoinMetadataQueryFn: txmodule.NewBankKeeperCoinMetadataQueryFn(app.BankKeeper),
	}
	txConfig, err := authtx.NewTxConfigWithOptions(
		appCodec,
		txConfigOpts,
	)
	if err != nil {
		panic(err)
	}
	app.txConfig = txConfig

	stakingKeeper := stakingkeeper.NewKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[stakingtypes.StoreKey]),
		app.AccountKeeper,
		app.BankKeeper,
		authAddr,
		authcodec.NewBech32Codec(sdk.GetConfig().GetBech32ValidatorAddrPrefix()),
		authcodec.NewBech32Codec(sdk.GetConfig().GetBech32ConsensusAddrPrefix()),
	)
	app.ValidatorPolicyKeeper = validatorpolicykeeper.NewKeeper(
		keys[validatorpolicytypes.StoreKey],
		appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
	)
	app.ValidatorPolicyKeeper.SetStakingKeeper(stakingKeeper, stakingKeeper)
	stakingKeeper.SetPolicySource(
		app.ValidatorPolicyKeeper.IsAdmissionEnabled,
		app.ValidatorPolicyKeeper.SetAdmissionEnabled,
		func(ctx context.Context, valAddr sdk.ValAddress) (bool, error) {
			return app.ValidatorPolicyKeeper.IsAdmitted(ctx, valAddr), nil
		},
		func(ctx context.Context) (int, error) {
			return app.ValidatorPolicyKeeper.AdmissionCount(ctx), nil
		},
	)
	app.DistrKeeper = distrkeeper.NewKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[distrtypes.StoreKey]),
		app.AccountKeeper,
		app.BankKeeper,
		stakingKeeper,
		authtypes.FeeCollectorName,
		authAddr,
	)
	app.SlashingKeeper = slashingkeeper.NewKeeper(
		appCodec,
		app.LegacyAmino(),
		runtime.NewKVStoreService(keys[slashingtypes.StoreKey]),
		stakingKeeper,
		authAddr,
	)
	app.FeeGrantKeeper = feegrantkeeper.NewKeeper(appCodec, runtime.NewKVStoreService(keys[feegrant.StoreKey]), app.AccountKeeper)
	app.UpgradeKeeper = *upgradekeeper.NewKeeper(skipUpgradeHeights, runtime.NewKVStoreService(keys[upgradetypes.StoreKey]), appCodec, homePath, app.BaseApp, authAddr)

	app.AuthzKeeper = authzkeeper.NewKeeper(runtime.NewKVStoreService(keys[authzkeeper.StoreKey]), appCodec, app.MsgServiceRouter(), app.AccountKeeper)

	tracer := cast.ToString(appOpts.Get(srvflags.EVMTracer))

	// Create Ethermint keepers
	app.FeeMarketKeeper = feemarketkeeper.NewKeeper(
		appCodec, authtypes.NewModuleAddress(govtypes.ModuleName),
		keys[feemarkettypes.StoreKey],
		tkeys[feemarkettypes.TransientKey],
		app.GetSubspace(feemarkettypes.ModuleName),
	)

	evmKeeper := evmkeeper.NewKeeper(
		appCodec, keys[evmtypes.StoreKey], tkeys[evmtypes.TransientKey], authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper, app.BankKeeper, stakingKeeper, app.FeeMarketKeeper,
		// FIX: Temporary solution to solve keeper interdependency while new precompile module
		// is being developed.
		&app.Erc20Keeper,
		tracer, app.GetSubspace(evmtypes.ModuleName),
	)
	app.EvmKeeper = evmKeeper

	// Create IBC Keeper
	app.IBCKeeper = ibckeeper.NewKeeper(
		appCodec, keys[ibcexported.StoreKey], app.GetSubspace(ibcexported.ModuleName), stakingKeeper, app.UpgradeKeeper, scopedIBCKeeper, authAddr,
	)

	govConfig := govtypes.Config{
		MaxMetadataLen: 5000,
	}
	govKeeper := govkeeper.NewKeeper(
		appCodec, runtime.NewKVStoreService(keys[govtypes.StoreKey]), app.AccountKeeper, app.BankKeeper,
		newGovSelfStakeKeeper(*stakingKeeper), app.DistrKeeper, app.MsgServiceRouter(), govConfig, authAddr,
	)

	// Evmos Keeper
	app.InflationKeeper = inflationkeeper.NewKeeper(
		keys[inflationtypes.StoreKey], appCodec, authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper, app.BankKeeper, app.DistrKeeper, stakingKeeper,
		authtypes.FeeCollectorName,
	)

	app.OracleKeeper = oraclekeeper.NewKeeper(
		keys[oracletypes.StoreKey],
		appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
	)

	hyperlaneKeeper := hlcorekeeper.NewKeeper(
		appCodec,
		authcodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		runtime.NewKVStoreService(keys[hlcoretypes.ModuleName]),
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		app.BankKeeper,
	)
	app.HyperlaneKeeper = &hyperlaneKeeper

	// Register Hyperlane x/warp (claims AppRouter IDs 1=collateral and
	// 2=synthetic; bridgeadapter uses ID 10). All MsgServer mutations are
	// gated by x/warpguard so only governance can register routes and native
	// ATOS/ATOX are unconditionally forbidden.
	app.WarpKeeper = hlwarpkeeper.NewKeeper(
		appCodec,
		authcodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		runtime.NewKVStoreService(keys[hlwarptypes.ModuleName]),
		authAddr,
		app.BankKeeper,
		app.HyperlaneKeeper,
		[]int32{
			int32(hlwarptypes.HYP_TOKEN_TYPE_COLLATERAL),
			int32(hlwarptypes.HYP_TOKEN_TYPE_SYNTHETIC),
		},
	)

	// Constructed before tokenomics: block rewards are ATOX and tier releases
	// fund the ATOX conversion pool, so the tokenomics keeper needs this one.
	app.AtoxKeeper = atoxkeeper.NewKeeper(
		appCodec,
		keys[atoxtypes.StoreKey],
		app.AccountKeeper,
		app.BankKeeper,
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		atoshitypes.BaseDenom,
		atoshitypes.AtoxBaseDenom,
	)

	app.TokenomicsKeeper = tokenomicskeeper.NewKeeper(
		keys[tokenomicstypes.StoreKey],
		appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		authtypes.FeeCollectorName,
		app.AccountKeeper,
		app.BankKeeper,
		stakingKeeper,
		app.DistrKeeper,
		app.OracleKeeper,
		app.AtoxKeeper,
	)
	app.TokenomicsKeeper.SetSlashingKeeper(app.SlashingKeeper)

	// The validator self-stake floor lives in x/tokenomics params; the staking
	// msg server enforces it so the EVM staking precompile cannot skip it.
	stakingKeeper.SetMinSelfDelegationSource(func(ctx sdk.Context) math.Int {
		return app.TokenomicsKeeper.GetValidatorMinSelfDelegation(ctx)
	})

	// Wire the commission ceiling back into staking now that tokenomics holds
	// the parameter. It has to be the pointer and it has to be before
	// `app.StakingKeeper = *stakingKeeper` below: that assignment copies the
	// struct, and the precompile takes its own copy from the field, so a copy
	// made before this call would carry a nil source and silently enforce
	// nothing. The direction is forced -- tokenomics is constructed with
	// stakingKeeper above, so staking cannot receive tokenomics at
	// construction.
	stakingKeeper.SetCommissionCeilingKeeper(app.TokenomicsKeeper)

	// After atox and tokenomics: the adapter releases into the ATOX conversion
	// pool and reads what tier judgments authorized.
	app.BridgeAdapterKeeper = bakeeper.NewKeeper(
		appCodec,
		keys[batypes.StoreKey],
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		app.AtoxKeeper,
		app.TokenomicsKeeper,
		app.HyperlaneKeeper,
		app.BankKeeper,
	)

	// Close the tier-release round trip: x/bridgeadapter already holds the
	// tokenomics keeper, so the forward-dispatch dependency is injected the other
	// way after construction rather than through NewKeeper, which would be an
	// import cycle.
	app.TokenomicsKeeper.SetTierDispatcher(app.BridgeAdapterKeeper)
	app.AtoxKeeper.SetBridgeQuotaKeeper(app.BridgeAdapterKeeper)

	// V2 governance control surfaces: x/tokenomics msgs drive the bridge-out
	// quota, the ATOS/ATOX contract guard and warp denom metadata. Must be set
	// before the module manager copies app.TokenomicsKeeper below.
	app.TokenomicsKeeper.SetV2Controllers(app.BridgeAdapterKeeper, app.EvmKeeper, app.BankKeeper)

	// Register as a Hyperlane app so the mailbox can route verified receipts
	// here. The router keys on the recipient address's type field, and this
	// module id is what distinguishes our receipts from a warp transfer.
	app.HyperlaneKeeper.AppRouter().RegisterModule(batypes.AppModuleID, &app.BridgeAdapterKeeper)

	app.EnergyKeeper = energykeeper.NewKeeper(
		appCodec,
		keys[energytypes.StoreKey],
		app.AccountKeeper,
		app.BankKeeper,
		// Staked and unbonding ATOS count toward energy eligibility, so the
		// energy module needs aggregate delegation reads. app.StakingKeeper is
		// only assigned below (it needs hooks from modules built after this
		// one), so pass the local pointer created above.
		stakingKeeper,
		// Adapter shim: x/energy's FeemarketKeeper interface exposes
		// just GetMinGasPrice(ctx) so it doesn't need to import
		// x/feemarket/types. x/feemarket's keeper provides the full
		// Params via GetParams(ctx); we adapt here to keep the energy
		// module decoupled from feemarket internals.
		feemarketKeeperShim{k: app.FeeMarketKeeper},
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		// Take the denom from the same source the EVM uses, not the compile-time
		// constant. Energy decides fee eligibility and charges the ATOS shortfall
		// in this denom, so if it ever diverged from the chain's actual fee denom
		// the module would bill users in a coin they do not hold — which is
		// exactly what happens on the inherited six-decimal chain configs, where
		// the fee denom is asatos. Reading it here makes the two agree by
		// construction for every registered chain id.
		//
		// Passed as a getter, NOT called here. atoshiAppOptions does populate the
		// coin info at line ~400, but it is not always the real one: cmd/atoshid's
		// NewRootCmd builds a throwaway app with NoOpAtoshiOptions just to read
		// the encoding config, leaving the global nil. Calling it here therefore
		// panicked on every atoshid invocation, including `atoshid version`.
		evmtypes.GetEVMCoinDenom,
	)

	// Wire the energy snapshot updater into bank's send restriction chain.
	// Every transfer of the base denom (MsgSend, EVM, IBC, module<->account)
	// flows through SendCoins, which invokes this restriction, which refreshes
	// last_balance_snapshot for both the sender and the receiver. Without this
	// hook, snapshots only update on the explicit OnBalanceChange call sites
	// in delegation flows, so receiving wallets accrue energy against a stale
	// (often zero) snapshot.
	app.BankKeeper.AppendSendRestriction(app.EnergyKeeper.SendRestriction)

	// The atox restriction settles both parties' conversion index before their
	// ATOX balances move, and collects the transfer fee. Registering it on bank
	// rather than behind a dedicated message is deliberate: MsgSend, IBC, Authz
	// and the ERC20 precompile that EVM wallets use all funnel through
	// bank.SendCoins, so none of them can route around the index or the fee.
	app.BankKeeper.AppendSendRestriction(app.AtoxKeeper.SendRestriction)

	// Protocol-level native ATOS contract guard: when enabled (e.g. post-V2
	// upgrade), blocks native ATOS from entering any non-whitelisted EVM smart
	// contract via MsgSend or the native WEVMOS/WATOS ERC-20 precompile, while
	// leaving EOA transfers, staking/module pools, and all Meme/ERC-20 tokens
	// (including x/warp hyperlane/* tokens) completely unrestricted.
	app.BankKeeper.AppendSendRestriction(app.EvmKeeper.NativeContractSendRestriction)

	// register the staking hooks
	// NOTE: stakingKeeper above is passed by reference, so that it will contain these hooks
	// NOTE: Distr, Slashing and Claim must be created before calling the Hooks method to avoid returning a Keeper without its table generated
	//
	// x/energy is in here because staked ATOS counts toward energy eligibility
	// but delegating never reaches the bank send-restriction that keeps the
	// eligibility snapshot fresh: the Evmos SDK's DelegateCoins writes balances
	// through setBalance/addCoins and skips the restriction chain entirely.
	// Without this hook a delegation is invisible to x/energy until the holder
	// happens to make a transfer. See x/energy/keeper/staking_hooks.go.
	stakingKeeper.SetHooks(
		stakingtypes.NewMultiStakingHooks(
			newBlockSafeDistrHooks(app.DistrKeeper),
			app.SlashingKeeper.Hooks(),
			app.EnergyKeeper.Hooks(),
		),
	)

	// The hooks above fire before an unbonding entry is written or removed.
	stakingKeeper.SetUnbondingObserver(func(ctx sdk.Context, delegator sdk.AccAddress) {
		app.EnergyKeeper.RefreshStaked(ctx, delegator)
	})

	// A subsidized tx is free only if its message would succeed.
	app.EnergyKeeper.SetSubsidyDryRun(func(ctx sdk.Context, msg sdk.Msg) error {
		handler := app.MsgServiceRouter().Handler(msg)
		if handler == nil {
			return fmt.Errorf("no handler for %s", sdk.MsgTypeURL(msg))
		}
		_, err := handler(ctx, msg)
		return err
	})

	app.StakingKeeper = *stakingKeeper

	app.VestingKeeper = vestingkeeper.NewKeeper(
		keys[vestingtypes.StoreKey], authtypes.NewModuleAddress(govtypes.ModuleName), appCodec,
		app.AccountKeeper, app.BankKeeper, app.DistrKeeper, app.EvmKeeper, app.StakingKeeper, *govKeeper, // NOTE: app.govKeeper not defined yet, use govKeeper
	)

	app.Erc20Keeper = erc20keeper.NewKeeper(
		keys[erc20types.StoreKey], appCodec, authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper, app.BankKeeper, app.EvmKeeper, app.StakingKeeper,
		app.AuthzKeeper, &app.TransferKeeper,
	)

	// The token-pair precompiles must move coins through the fee-inclusive Msg
	// server, the same one the Msg router is bound to below.
	//
	// Left alone, precompiles/erc20 builds its own with
	// bankkeeper.NewMsgServerImpl(bankKeeper) -- the stock server, no fee. ATOX
	// is a registered token pair, so that made ERC20 transfer() a fee-free way
	// to move it, while transferFrom() went out through authz and therefore the
	// router and did pay. Pinned by
	// x/atox/keeper.TestTransferFee_BothMsgSendPaths.
	app.Erc20Keeper.SetBankMsgServer(atoxwrapper.NewMsgServer(
		bankkeeper.NewMsgServerImpl(baseBankKeeper), baseBankKeeper, app.AtoxKeeper,
	))

	// Create the rate limit keeper
	app.RateLimitKeeper = *ratelimitkeeper.NewKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[ratelimittypes.StoreKey]),
		app.GetSubspace(ratelimittypes.ModuleName),
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		app.BankKeeper,
		app.IBCKeeper.ChannelKeeper,
		app.IBCKeeper.ChannelKeeper, // ICS4Wrapper
	)

	app.TransferKeeper = transferkeeper.NewKeeper(
		appCodec, keys[ibctransfertypes.StoreKey], app.GetSubspace(ibctransfertypes.ModuleName),
		app.RateLimitKeeper, // ICS4 Wrapper: ratelimit IBC middleware
		app.IBCKeeper.ChannelKeeper, app.IBCKeeper.PortKeeper,
		app.AccountKeeper, app.BankKeeper, scopedTransferKeeper,
		app.Erc20Keeper, // Add ERC20 Keeper for ERC20 transfers
		authAddr,
	)

	epochsKeeper := epochskeeper.NewKeeper(appCodec, keys[epochstypes.StoreKey])
	app.EpochsKeeper = *epochsKeeper.SetHooks(
		epochskeeper.NewMultiEpochHooks(
			// insert epoch hooks receivers here
			app.InflationKeeper.Hooks(),
		),
	)

	app.GovKeeper = *govKeeper.SetHooks(
		govtypes.NewMultiGovHooks(
			app.VestingKeeper.Hooks(),
		),
	)

	// We call this after setting the hooks to ensure that the hooks are set on the keeper
	evmKeeper.WithStaticPrecompiles(
		evmkeeper.NewAvailableStaticPrecompiles(
			*stakingKeeper,
			app.DistrKeeper,
			app.BankKeeper,
			app.Erc20Keeper,
			app.VestingKeeper,
			app.AuthzKeeper,
			app.TransferKeeper,
			app.IBCKeeper.ChannelKeeper,
			app.GovKeeper,
			app.SlashingKeeper,
			app.EvidenceKeeper,
			app.BridgeAdapterKeeper,
			app.AtoxKeeper,
		),
	)

	// Override the ICS20 app module
	transferModule := transfer.NewAppModule(app.TransferKeeper)

	// Create the app.ICAHostKeeper
	app.ICAHostKeeper = icahostkeeper.NewKeeper(
		appCodec, app.keys[icahosttypes.StoreKey],
		app.GetSubspace(icahosttypes.SubModuleName),
		app.IBCKeeper.ChannelKeeper,
		app.IBCKeeper.ChannelKeeper,
		app.IBCKeeper.PortKeeper,
		app.AccountKeeper,
		scopedICAHostKeeper,
		bApp.MsgServiceRouter(),
		authAddr,
	)
	app.ICAHostKeeper.WithQueryRouter(bApp.GRPCQueryRouter())

	// create host IBC module
	icaHostIBCModule := icahost.NewIBCModule(app.ICAHostKeeper)

	/*
		Create Transfer Stack

		transfer stack contains (from bottom to top):
			- ERC-20 Middleware
		 	- Recovery Middleware
			- IBC Transfer

		SendPacket, since it is originating from the application to core IBC:
		 	transferKeeper.SendPacket -> claim.SendPacket -> recovery.SendPacket -> erc20.SendPacket -> channel.SendPacket

		RecvPacket, message that originates from core IBC and goes down to app, the flow is the other way
			channel.RecvPacket -> erc20.OnRecvPacket -> recovery.OnRecvPacket -> claim.OnRecvPacket -> transfer.OnRecvPacket
	*/

	// create IBC module from top to bottom of stack
	var transferStack porttypes.IBCModule

	transferStack = transfer.NewIBCModule(app.TransferKeeper)
	transferStack = ratelimit.NewIBCMiddleware(app.RateLimitKeeper, transferStack)
	transferStack = erc20.NewIBCMiddleware(app.Erc20Keeper, transferStack)

	// Create static IBC router, add transfer route, then set and seal it
	ibcRouter := porttypes.NewRouter()
	ibcRouter.
		AddRoute(icahosttypes.SubModuleName, icaHostIBCModule).
		AddRoute(ibctransfertypes.ModuleName, transferStack)

	app.IBCKeeper.SetRouter(ibcRouter)

	// create evidence keeper with router
	evidenceKeeper := evidencekeeper.NewKeeper(
		appCodec,
		runtime.NewKVStoreService(keys[evidencetypes.StoreKey]),
		&app.StakingKeeper,
		app.SlashingKeeper,
		app.AccountKeeper.AddressCodec(),
		runtime.ProvideCometInfoService(),
	)
	// If evidence needs to be handled for the app, set routes in router here and seal
	app.EvidenceKeeper = *evidenceKeeper

	/****  Module Options ****/

	// NOTE: Any module instantiated in the module manager that is later modified
	// must be passed by reference here.
	app.mm = module.NewManager(
		// SDK app modules
		genutil.NewAppModule(
			app.AccountKeeper, app.StakingKeeper,
			app, app.txConfig,
		),
		auth.NewAppModule(appCodec, app.AccountKeeper, authsims.RandomGenesisAccounts, app.GetSubspace(authtypes.ModuleName)),
		// Bank's Msg server is bound to the fee-inclusive wrapper while its store
		// migrations keep the concrete keeper they type-assert for. Using plain
		// bank.NewAppModule here would either panic at startup or leave MsgSend
		// untaxed while the erc20 precompile was taxed.
		atoxwrapper.NewBankAppModule(
			bank.NewAppModule(appCodec, baseBankKeeper, app.AccountKeeper, app.GetSubspace(banktypes.ModuleName)),
			baseBankKeeper,
			app.AtoxKeeper,
			app.GetSubspace(banktypes.ModuleName),
		),
		capability.NewAppModule(appCodec, *app.CapabilityKeeper, false),
		gov.NewAppModule(appCodec, &app.GovKeeper, app.AccountKeeper, app.BankKeeper, app.GetSubspace(govtypes.ModuleName)),
		slashing.NewAppModule(appCodec, app.SlashingKeeper, app.AccountKeeper, app.BankKeeper, app.StakingKeeper, app.GetSubspace(slashingtypes.ModuleName), app.interfaceRegistry),
		newDistrSelfStakeModule(
			distr.NewAppModule(appCodec, app.DistrKeeper, app.AccountKeeper, app.BankKeeper, app.StakingKeeper, app.GetSubspace(distrtypes.ModuleName)),
			app.DistrKeeper,
			app.StakingKeeper,
			app.GetSubspace(distrtypes.ModuleName),
		),
		staking.NewAppModule(appCodec, &app.StakingKeeper, app.AccountKeeper, app.BankKeeper, app.GetSubspace(stakingtypes.ModuleName)),
		upgrade.NewAppModule(&app.UpgradeKeeper, app.AccountKeeper.AddressCodec()),
		evidence.NewAppModule(app.EvidenceKeeper),
		params.NewAppModule(app.ParamsKeeper),
		feegrantmodule.NewAppModule(appCodec, app.AccountKeeper, app.BankKeeper, app.FeeGrantKeeper, app.interfaceRegistry),
		authzmodule.NewAppModule(appCodec, app.AuthzKeeper, app.AccountKeeper, app.BankKeeper, app.interfaceRegistry),
		consensus.NewAppModule(appCodec, app.ConsensusParamsKeeper),

		// ibc modules
		ibc.NewAppModule(app.IBCKeeper),
		ica.NewAppModule(nil, &app.ICAHostKeeper),
		transferModule,
		ibctm.NewAppModule(),
		ratelimit.NewAppModule(appCodec, app.RateLimitKeeper),
		// Ethermint app modules
		evm.NewAppModule(app.EvmKeeper, app.AccountKeeper, app.GetSubspace(evmtypes.ModuleName)),
		feemarket.NewAppModule(app.FeeMarketKeeper, app.GetSubspace(feemarkettypes.ModuleName)),
		// Evmos app modules
		inflation.NewAppModule(app.InflationKeeper, app.AccountKeeper, *app.StakingKeeper.Keeper,
			app.GetSubspace(inflationtypes.ModuleName)),
		erc20.NewAppModule(app.Erc20Keeper, app.AccountKeeper,
			app.GetSubspace(erc20types.ModuleName)),
		epochs.NewAppModule(appCodec, app.EpochsKeeper),
		vesting.NewAppModule(app.VestingKeeper, app.AccountKeeper, app.BankKeeper, *app.StakingKeeper.Keeper),
		oracle.NewAppModule(app.OracleKeeper),
		tokenomics.NewAppModule(app.TokenomicsKeeper),
		atox.NewAppModule(app.AtoxKeeper),
		hlcore.NewAppModule(appCodec, app.HyperlaneKeeper),
		warpguard.NewAppModule(
			appCodec,
			app.WarpKeeper,
			app.HyperlaneKeeper,
			&app.Erc20Keeper,
			authAddr,
			atoshitypes.BaseDenom,
			atoshitypes.AtoxBaseDenom,
		),
		bridgeadapter.NewAppModule(app.BridgeAdapterKeeper),
		energy.NewAppModule(app.EnergyKeeper),
		validatorpolicy.NewAppModule(app.ValidatorPolicyKeeper),
	)

	// BasicModuleManager defines the module BasicManager which is in charge of setting up basic,
	// non-dependant module elements, such as codec registration and genesis verification.
	// By default, it is composed of all the modules from the module manager.
	// Additionally, app module basics can be overwritten by passing them as an argument.
	app.BasicModuleManager = module.NewBasicManagerFromManager(
		app.mm,
		map[string]module.AppModuleBasic{
			genutiltypes.ModuleName: genutil.NewAppModuleBasic(genutiltypes.DefaultMessageValidator),
			stakingtypes.ModuleName: staking.AppModuleBasic{AppModuleBasic: &sdkstaking.AppModuleBasic{}},
			govtypes.ModuleName: gov.NewAppModuleBasic(
				[]govclient.ProposalHandler{
					paramsclient.ProposalHandler,
				},
			),
			ibctransfertypes.ModuleName: transfer.AppModuleBasic{AppModuleBasic: &ibctransfer.AppModuleBasic{}},
		},
	)
	app.BasicModuleManager.RegisterLegacyAminoCodec(cdc)
	app.BasicModuleManager.RegisterInterfaces(interfaceRegistry)

	// NOTE: upgrade module is required to be prioritized
	app.mm.SetOrderPreBlockers(
		upgradetypes.ModuleName,
	)

	// During begin block slashing happens after distr.BeginBlocker so that
	// there is nothing left over in the validator fee pool, to keep the
	// CanWithdrawInvariant invariant.
	// NOTE: staking module is required if HistoricalEntries param > 0.
	// NOTE: capability module's beginblocker must come before any modules using capabilities (e.g. IBC)
	app.mm.SetOrderBeginBlockers(
		capabilitytypes.ModuleName,
		// Note: epochs' begin should be "real" start of epochs, we keep epochs beginblock at the beginning
		epochstypes.ModuleName,
		oracletypes.ModuleName,
		tokenomicstypes.ModuleName,
		energytypes.ModuleName,
		feemarkettypes.ModuleName,
		evmtypes.ModuleName,
		distrtypes.ModuleName,
		slashingtypes.ModuleName,
		evidencetypes.ModuleName,
		stakingtypes.ModuleName,
		ibcexported.ModuleName,
		authz.ModuleName,
		feegrant.ModuleName,
	)

	// NOTE: fee market module must go last in order to retrieve the block gas used.
	app.mm.SetOrderEndBlockers(
		govtypes.ModuleName,
		stakingtypes.ModuleName,
		oracletypes.ModuleName,
		tokenomicstypes.ModuleName,
		// After tokenomics: its EndBlocker is what advances tier release state, so
		// the conversion sweep sees the current index in the same block.
		atoxtypes.ModuleName,
		energytypes.ModuleName,
		evmtypes.ModuleName,
		feemarkettypes.ModuleName,
		feegrant.ModuleName,
	)

	// NOTE: The genutils module must occur after staking so that pools are
	// properly initialized with tokens from genesis accounts.
	// NOTE: Capability module must occur first so that it can initialize any capabilities
	// so that other modules that want to create or claim capabilities afterwards in InitChain
	// can do so safely.
	app.mm.SetOrderInitGenesis(
		// SDK modules
		capabilitytypes.ModuleName,
		authtypes.ModuleName,
		banktypes.ModuleName,
		distrtypes.ModuleName,
		validatorpolicytypes.ModuleName,
		stakingtypes.ModuleName,
		slashingtypes.ModuleName,
		govtypes.ModuleName,
		ibcexported.ModuleName,
		// Ethermint modules
		evmtypes.ModuleName,
		// NOTE: feemarket module needs to be initialized before genutil module:
		// gentx transactions use MinGasPriceDecorator.AnteHandle
		feemarkettypes.ModuleName,
		genutiltypes.ModuleName,
		evidencetypes.ModuleName,
		ibctransfertypes.ModuleName,
		icatypes.ModuleName,
		authz.ModuleName,
		feegrant.ModuleName,
		upgradetypes.ModuleName,
		// Evmos modules
		inflationtypes.ModuleName,
		erc20types.ModuleName,
		epochstypes.ModuleName,
		ratelimittypes.ModuleName,
		oracletypes.ModuleName,
		tokenomicstypes.ModuleName,
		atoxtypes.ModuleName,
		energytypes.ModuleName,
		hlcoretypes.ModuleName,
		hlwarptypes.ModuleName,
		// After hyperlane: genesis draws this app's recipient address from the
		// core app router's sequence.
		batypes.ModuleName,
	)

	app.configurator = module.NewConfigurator(app.appCodec, app.MsgServiceRouter(), app.GRPCQueryRouter())
	err = app.mm.RegisterServices(app.configurator)
	if err != nil {
		panic(err)
	}

	// add test gRPC service for testing gRPC queries in isolation
	// testdata.RegisterTestServiceServer(app.GRPCQueryRouter(), testdata.TestServiceImpl{})

	// create the simulation manager and define the order of the modules for deterministic simulations
	//
	// NOTE: this is not required apps that don't use the simulator for fuzz testing
	// transactions
	overrideModules := map[string]module.AppModuleSimulation{
		authtypes.ModuleName: auth.NewAppModule(app.appCodec, app.AccountKeeper, authsims.RandomGenesisAccounts, app.GetSubspace(authtypes.ModuleName)),
	}
	app.sm = module.NewSimulationManagerFromAppModules(app.mm.Modules, overrideModules)

	autocliv1.RegisterQueryServer(app.GRPCQueryRouter(), runtimeservices.NewAutoCLIQueryService(app.mm.Modules))

	reflectionSvc, err := runtimeservices.NewReflectionService()
	if err != nil {
		panic(err)
	}
	reflectionv1.RegisterReflectionServiceServer(app.GRPCQueryRouter(), reflectionSvc)
	// add test gRPC service for testing gRPC queries in isolation
	testdata_pulsar.RegisterQueryServer(app.GRPCQueryRouter(), testdata_pulsar.QueryImpl{})

	app.sm.RegisterStoreDecoders()

	// initialize stores
	app.MountKVStores(keys)
	app.MountTransientStores(tkeys)
	app.MountMemoryStores(memKeys)

	// load state streaming if enabled
	if err := app.RegisterStreamingServices(appOpts, keys); err != nil {
		fmt.Printf("failed to load state streaming: %s", err)
		os.Exit(1)
	}

	// wire up the versiondb's `StreamingService` and `MultiStore`.
	if cast.ToBool(appOpts.Get("versiondb.enable")) {
		if cast.ToString(appOpts.Get("streaming.abci.plugin")) != "" {
			panic("versiondb.enable and streaming.abci.plugin cannot be used together")
		}
		app.qms, err = app.setupVersionDB(homePath, keys, tkeys, memKeys)
		//nolint:nolintlint
		if err != nil {
			panic(errorsmod.Wrap(err, "error on versionDB setup"))
		}
	}

	// initialize BaseApp
	app.SetInitChainer(app.InitChainer)
	app.SetPreBlocker(app.PreBlocker)
	app.SetBeginBlocker(app.BeginBlocker)

	maxGasWanted := cast.ToUint64(appOpts.Get(srvflags.EVMMaxTxGasWanted))

	app.setAnteHandler(app.txConfig, maxGasWanted)
	app.setPostHandler()
	app.SetEndBlocker(app.EndBlocker)
	app.setupUpgradeHandlers()

	// At startup, after all modules have been registered, check that all prot
	// annotations are correct.
	protoFiles, err := proto.MergedRegistry()
	if err != nil {
		panic(err)
	}
	err = msgservice.ValidateProtoAnnotations(protoFiles)
	if err != nil {
		// Once we switch to using protoreflect-based antehandlers, we might
		// want to panic here instead of logging a warning.
		fmt.Fprintln(os.Stderr, err.Error())
	}

	if loadLatest {
		if err := app.LoadLatestVersion(); err != nil {
			logger.Error("error on loading last version", "err", err)
			os.Exit(1)
		}

		// queryMultiStore will be only defined when using versionDB
		// when defined, we check if the iavl & versionDB versions match
		if app.qms != nil {
			v1 := app.qms.LatestVersion()
			v2 := app.LastBlockHeight()
			// Prevent creating gaps in versiondb
			// - if versiondb lag behind iavl, when commit new blocks, it creates gap in versiondb.
			// 	 This can happen because cms is committed before versiondb.
			// - if versiondb is beyond iavl, and when commit new blocks, versiondb will write some duplicated data.
			//	 This is actually not harmful, if the rewritten data is identical to the old ones.
			// 	 This can happen with memiavl async-commit.
			// The latter case is not harmful, so we can relax the checking to improve UX.
			if v1 > 0 && v1 < v2 {
				tmos.Exit(fmt.Sprintf("latest version of version-db (%d) lags behind iavl's latest version (%d)", v1, v2))
			}
		}
	}

	app.ScopedIBCKeeper = scopedIBCKeeper
	app.ScopedTransferKeeper = scopedTransferKeeper

	// Finally start the tpsCounter.
	app.tpsCounter = newTPSCounter(logger)
	go func() {
		// Unfortunately golangci-lint is so pedantic
		// so we have to ignore this error explicitly.
		_ = app.tpsCounter.start(context.Background())
	}()

	return app
}

// Name returns the name of the App
func (app *Atoshi) Name() string { return app.BaseApp.Name() }

func (app *Atoshi) setAnteHandler(txConfig client.TxConfig, maxGasWanted uint64) {
	options := ante.HandlerOptions{
		Cdc:                    app.appCodec,
		AccountKeeper:          app.AccountKeeper,
		BankKeeper:             app.BankKeeper,
		ExtensionOptionChecker: atoshitypes.HasDynamicFeeExtensionOption,
		EvmKeeper:              app.EvmKeeper,
		StakingKeeper:          app.StakingKeeper,
		FeegrantKeeper:         app.FeeGrantKeeper,
		DistributionKeeper:     app.DistrKeeper,
		IBCKeeper:              app.IBCKeeper,
		FeeMarketKeeper:        app.FeeMarketKeeper,
		SignModeHandler:        txConfig.SignModeHandler(),
		SigGasConsumer:         ante.SigVerificationGasConsumer,
		MaxTxGasWanted:         maxGasWanted,
		TxFeeChecker:           ethante.NewDynamicFeeChecker(app.FeeMarketKeeper),
		EnergyKeeper:           &app.EnergyKeeper,
		TokenomicsKeeper:       app.TokenomicsKeeper,
	}

	if err := options.Validate(); err != nil {
		panic(err)
	}

	app.SetAnteHandler(ante.NewAnteHandler(options))
}

func (app *Atoshi) setPostHandler() {
	options := post.HandlerOptions{
		FeeCollectorName: authtypes.FeeCollectorName,
		BankKeeper:       app.BankKeeper,
		EnergyKeeper:     &app.EnergyKeeper,
	}

	if err := options.Validate(); err != nil {
		panic(err)
	}

	app.SetPostHandler(post.NewPostHandler(options))
}

// BeginBlocker runs the Tendermint ABCI BeginBlock logic. It executes state changes at the beginning
// of the new block for every registered module. If there is a registered fork at the current height,
// BeginBlocker will schedule the upgrade plan and perform the state migration (if any).
func (app *Atoshi) BeginBlocker(ctx sdk.Context) (sdk.BeginBlock, error) {
	return app.mm.BeginBlock(ctx)
}

// EndBlocker updates every end block
func (app *Atoshi) EndBlocker(ctx sdk.Context) (sdk.EndBlock, error) {
	// x/staking has no hook for a completed unbonding, and x/energy must recount
	// those delegators or their returned ATOS counts twice.
	matured, err := app.matureUnbondingDelegators(ctx)
	if err != nil {
		return sdk.EndBlock{}, err
	}
	res, err := app.mm.EndBlock(ctx)
	if err != nil {
		return res, err
	}
	for _, addr := range matured {
		app.EnergyKeeper.RefreshStaked(ctx, addr)
	}
	return res, nil
}

// The DeliverTx method is intentionally decomposed to calculate the transactions per second.
func (app *Atoshi) FinalizeBlock(req *abci.RequestFinalizeBlock) (res *abci.ResponseFinalizeBlock, err error) {
	defer func() {
		// res can be nil if BaseApp.FinalizeBlock panicked — guard against the
		// nil deref so the original panic stack isn't masked by a secondary
		// "invalid memory address" panic when we iterate TxResults.
		if res == nil {
			return
		}
		// TODO: Record the count along with the code and or reason so as to display
		// in the transactions per second live dashboards.
		for _, txRes := range res.TxResults {
			if txRes.IsErr() {
				app.tpsCounter.incrementFailure()
			} else {
				app.tpsCounter.incrementSuccess()
			}
		}
	}()
	res, err = app.BaseApp.FinalizeBlock(req)
	return
}

// InitChainer updates at chain initialization
func (app *Atoshi) InitChainer(ctx sdk.Context, req *abci.RequestInitChain) (*abci.ResponseInitChain, error) {
	var genesisState atoshitypes.GenesisState
	if err := json.Unmarshal(req.AppStateBytes, &genesisState); err != nil {
		panic(err)
	}

	if err := app.UpgradeKeeper.SetModuleVersionMap(ctx, app.mm.GetVersionMap()); err != nil {
		panic(err)
	}

	res, err := app.mm.InitGenesis(ctx, app.appCodec, genesisState)
	if err != nil {
		return nil, err
	}
	// Restore V2 protocol switches/quotas carried outside module genesis.
	if err := app.initV2GuardFromAppState(ctx, genesisState); err != nil {
		return nil, err
	}
	return res, nil
}

func (app *Atoshi) PreBlocker(ctx sdk.Context, _ *abci.RequestFinalizeBlock) (*sdk.ResponsePreBlock, error) {
	return app.mm.PreBlock(ctx)
}

// LoadHeight loads state at a particular height
func (app *Atoshi) LoadHeight(height int64) error {
	return app.LoadVersion(height)
}

// ModuleAccountAddrs returns all the app's module account addresses.
func (app *Atoshi) ModuleAccountAddrs() map[string]bool {
	modAccAddrs := make(map[string]bool)

	accs := make([]string, 0, len(maccPerms))
	for k := range maccPerms {
		accs = append(accs, k)
	}
	sort.Strings(accs)

	for _, acc := range accs {
		modAccAddrs[authtypes.NewModuleAddress(acc).String()] = true
	}

	return modAccAddrs
}

// BlockedAddrs returns all the addresses that are not
// allowed to receive external tokens.
//
// These include:
//   - module accounts
//   - Ethereum's native precompiles
//   - the static precompiled contracts available through evmOS
func (app *Atoshi) BlockedAddrs() map[string]bool {
	blockedAddrs := make(map[string]bool)

	accs := make([]string, 0, len(maccPerms))
	for k := range maccPerms {
		accs = append(accs, k)
	}
	sort.Strings(accs)

	for _, acc := range accs {
		blockedAddrs[authtypes.NewModuleAddress(acc).String()] = true
	}

	blockedPrecompilesHex := evmtypes.AvailableStaticPrecompiles
	for _, addr := range vm.PrecompiledAddressesBerlin {
		blockedPrecompilesHex = append(blockedPrecompilesHex, addr.Hex())
	}

	for _, precompile := range blockedPrecompilesHex {
		blockedAddrs[utils.EthHexToCosmosAddr(precompile).String()] = true
	}

	return blockedAddrs
}

// LegacyAmino returns Evmos's amino codec.
//
// NOTE: This is solely to be used for testing purposes as it may be desirable
// for modules to register their own custom testing types.
func (app *Atoshi) LegacyAmino() *codec.LegacyAmino {
	return app.cdc
}

// AppCodec returns Evmos's app codec.
//
// NOTE: This is solely to be used for testing purposes as it may be desirable
// for modules to register their own custom testing types.
func (app *Atoshi) AppCodec() codec.Codec {
	return app.appCodec
}

// DefaultGenesis returns a default genesis from the registered AppModuleBasic's,
// with bank denom metadata for the native coin filled in.
func (app *Atoshi) DefaultGenesis() atoshitypes.GenesisState {
	gen := app.BasicModuleManager.DefaultGenesis(app.appCodec)
	WithNativeDenomMetadata(app.appCodec, gen, app.ChainID())
	return gen
}

// WithNativeDenomMetadata adds bank denom metadata for both native coins --
// ATOS and ATOX -- to a default genesis, skipping any the operator already
// supplied an entry for.
//
// x/bank's default genesis carries no metadata, and nothing registers any for
// the native denom afterwards -- SetDenomMetaData is only reached when
// governance registers an ERC20 token pair. So `atoshid init` produced a
// genesis whose denom_metadata was an empty list.
//
// That is not cosmetic. erc20's default genesis already registers a token pair
// for the native denom, and the ERC20 precompile answers decimals(), name() and
// symbol() from bank metadata; with none present it falls back to inferring the
// unit from the denom's leading SI prefix, and "liao" has none, so all three
// revert. Wallets, explorers and DEXes read decimals(). See
// precompiles/erc20/query.go.
//
// Kept as a genesis default rather than an InitGenesis side effect so that the
// value stays visible and editable in genesis.json, and so exported state
// round-trips unchanged.
// WithNativeDenomMetadataOf is the value-returning form, for the genesis
// producers in cmd/atoshid that build from module.BasicManager.DefaultGenesis
// and never reach (*Atoshi).DefaultGenesis.
func WithNativeDenomMetadataOf(gen map[string]json.RawMessage, cdc codec.Codec, chainID string) map[string]json.RawMessage {
	WithNativeDenomMetadata(cdc, gen, chainID)
	return gen
}

// WithNativeDenomMetadata adds the native coin's bank denom metadata to a
// default genesis, unless the operator already supplied an entry for it.
//
// x/bank's default genesis carries no metadata, and nothing registers any for
// the native denom afterwards -- SetDenomMetaData is only reached when
// governance registers an ERC20 token pair. So `atoshid init` produced a
// genesis whose denom_metadata was an empty list.
//
// That is not cosmetic. erc20's default genesis already registers a token pair
// for the native denom, and the ERC20 precompile answers decimals(), name() and
// symbol() from bank metadata; with none present it falls back to inferring the
// unit from the denom's leading SI prefix, and "liao" has none, so all three
// revert. Wallets, explorers and DEXes read decimals(). See
// precompiles/erc20/query.go.
//
// The denom comes from ChainsCoinInfo keyed on the chain id -- the same table
// AtoshiAppOptions uses -- and NOT from evmtypes.GetEVMCoinDenom(). That global
// is populated by the configurator during app construction and is still nil
// while `atoshid init` runs, so reading it here panicked before the command
// could write a genesis at all. An unknown chain id is left alone rather than
// guessed at: the operator gets a genesis with no metadata, which
// docs/check_genesis.py reports, instead of one silently carrying the wrong
// denom.
//
// Kept as a genesis default rather than an InitGenesis side effect so that the
// value stays visible and editable in genesis.json, and so exported state
// round-trips unchanged.
func WithNativeDenomMetadata(cdc codec.Codec, gen atoshitypes.GenesisState, chainID string) {
	raw, ok := gen[banktypes.ModuleName]
	if !ok {
		return
	}

	coinInfo, found := evmtypes.ChainsCoinInfo[strings.Split(chainID, "-")[0]]
	if !found {
		return
	}

	var bankGen banktypes.GenesisState
	cdc.MustUnmarshalJSON(raw, &bankGen)

	// Keyed on the display denom, not the base denom: BaseDenom and
	// BaseDenomTestnet are both "liao", so comparing base denoms matches every
	// chain and would label mainnet ATOX as ATOXtest.
	atoxDisplay := atoshitypes.AtoxDisplayDenom
	if coinInfo.DisplayDenom == atoshitypes.DisplayDenomTestnet {
		atoxDisplay = atoshitypes.AtoxDisplayDenomTestnet
	}

	wanted := []banktypes.Metadata{
		{
			Description: fmt.Sprintf("The native staking and gas token of the Atoshi chain. 1 %s = 10^%d %s.",
				coinInfo.DisplayDenom, coinInfo.Decimals, coinInfo.Denom),
			Base: coinInfo.Denom,
			// NOTE: denom units MUST be in increasing exponent order.
			DenomUnits: []*banktypes.DenomUnit{
				{Denom: coinInfo.Denom, Exponent: 0},
				{Denom: coinInfo.DisplayDenom, Exponent: uint32(coinInfo.Decimals)},
			},
			Name:    coinInfo.DisplayDenom,
			Symbol:  coinInfo.DisplayDenom,
			Display: coinInfo.DisplayDenom,
		},
		// ATOX needs an entry just as much as ATOS does. It is the coin staking
		// rewards are actually paid in -- x/tokenomics mints it per block into the
		// fee collector and x/distribution splits it among validators and
		// delegators -- so every wallet and explorer that renders a reward balance
		// reads this. Without it they cannot know ATOX has 18 decimals and would
		// show the raw aatox integer instead of an ATOX amount.
		{
			Description: fmt.Sprintf("The mining-reward token of the Atoshi chain, convertible to %s as tier releases land. 1 %s = 10^%d %s.",
				coinInfo.DisplayDenom, atoxDisplay, atoshitypes.AtoxBaseDenomUnit, atoshitypes.AtoxBaseDenom),
			Base: atoshitypes.AtoxBaseDenom,
			DenomUnits: []*banktypes.DenomUnit{
				{Denom: atoshitypes.AtoxBaseDenom, Exponent: 0},
				{Denom: atoxDisplay, Exponent: atoshitypes.AtoxBaseDenomUnit},
			},
			Name:    atoxDisplay,
			Symbol:  atoxDisplay,
			Display: atoxDisplay,
		},
	}

	present := make(map[string]bool, len(bankGen.DenomMetadata))
	for _, md := range bankGen.DenomMetadata {
		present[md.Base] = true
	}
	for _, md := range wanted {
		if !present[md.Base] {
			bankGen.DenomMetadata = append(bankGen.DenomMetadata, md)
		}
	}

	gen[banktypes.ModuleName] = cdc.MustMarshalJSON(&bankGen)
}

// InterfaceRegistry returns Evmos's InterfaceRegistry
func (app *Atoshi) InterfaceRegistry() types.InterfaceRegistry {
	return app.interfaceRegistry
}

// GetKey returns the KVStoreKey for the provided store key.
//
// NOTE: This is solely to be used for testing purposes.
func (app *Atoshi) GetKey(storeKey string) *storetypes.KVStoreKey {
	return app.keys[storeKey]
}

// GetTKey returns the TransientStoreKey for the provided store key.
//
// NOTE: This is solely to be used for testing purposes.
func (app *Atoshi) GetTKey(storeKey string) *storetypes.TransientStoreKey {
	return app.tkeys[storeKey]
}

// GetMemKey returns the MemStoreKey for the provided mem key.
//
// NOTE: This is solely used for testing purposes.
func (app *Atoshi) GetMemKey(storeKey string) *storetypes.MemoryStoreKey {
	return app.memKeys[storeKey]
}

// GetSubspace returns a param subspace for a given module name.
//
// NOTE: This is solely to be used for testing purposes.
func (app *Atoshi) GetSubspace(moduleName string) paramstypes.Subspace {
	subspace, _ := app.ParamsKeeper.GetSubspace(moduleName)
	return subspace
}

// RegisterAPIRoutes registers all application module routes with the provided
// API server.
func (app *Atoshi) RegisterAPIRoutes(apiSvr *api.Server, apiConfig config.APIConfig) {
	clientCtx := apiSvr.ClientCtx

	// Register new tx routes from grpc-gateway.
	authtx.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	// Register new tendermint queries routes from grpc-gateway.
	cmtservice.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	// Register node gRPC service for grpc-gateway.
	node.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)

	// Register legacy and grpc-gateway routes for all modules.
	app.BasicModuleManager.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)

	// register swagger API from root so that other applications can override easily
	if apiConfig.Swagger {
		RegisterSwaggerAPI(clientCtx, apiSvr.Router)
	}
}

func (app *Atoshi) RegisterTxService(clientCtx client.Context) {
	authtx.RegisterTxService(app.GRPCQueryRouter(), clientCtx, app.BaseApp.Simulate, app.interfaceRegistry)
}

// RegisterTendermintService implements the Application.RegisterTendermintService method.
func (app *Atoshi) RegisterTendermintService(clientCtx client.Context) {
	cmtservice.RegisterTendermintService(
		clientCtx,
		app.BaseApp.GRPCQueryRouter(),
		app.interfaceRegistry,
		app.Query,
	)
}

// RegisterNodeService registers the node gRPC service on the provided
// application gRPC query router.
func (app *Atoshi) RegisterNodeService(clientCtx client.Context, cfg config.Config) {
	node.RegisterNodeService(clientCtx, app.GRPCQueryRouter(), cfg)
}

// IBC Go TestingApp functions

// GetBaseApp implements the TestingApp interface.
func (app *Atoshi) GetBaseApp() *baseapp.BaseApp {
	return app.BaseApp
}

// GetStakingKeeper implements the TestingApp interface.
func (app *Atoshi) GetStakingKeeper() ibctestingtypes.StakingKeeper {
	return app.StakingKeeper
}

// GetStakingKeeperSDK implements the TestingApp interface.
func (app *Atoshi) GetStakingKeeperSDK() stakingkeeper.Keeper {
	return app.StakingKeeper
}

// GetIBCKeeper implements the TestingApp interface.
func (app *Atoshi) GetIBCKeeper() *ibckeeper.Keeper {
	return app.IBCKeeper
}

// GetScopedIBCKeeper implements the TestingApp interface.
func (app *Atoshi) GetScopedIBCKeeper() capabilitykeeper.ScopedKeeper {
	return app.ScopedIBCKeeper
}

// GetTxConfig implements the TestingApp interface.
func (app *Atoshi) GetTxConfig() client.TxConfig {
	return app.txConfig
}

// AutoCliOpts returns the autocli options for the app.
func (app *Atoshi) AutoCliOpts() autocli.AppOptions {
	modules := make(map[string]appmodule.AppModule, 0)
	for _, m := range app.mm.Modules {
		if moduleWithName, ok := m.(module.HasName); ok {
			moduleName := moduleWithName.Name()
			if appModule, ok := moduleWithName.(appmodule.AppModule); ok {
				modules[moduleName] = appModule
			}
		}
	}

	return autocli.AppOptions{
		Modules:               modules,
		ModuleOptions:         runtimeservices.ExtractAutoCLIOptions(app.mm.Modules),
		AddressCodec:          authcodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		ValidatorAddressCodec: authcodec.NewBech32Codec(sdk.GetConfig().GetBech32ValidatorAddrPrefix()),
		ConsensusAddressCodec: authcodec.NewBech32Codec(sdk.GetConfig().GetBech32ConsensusAddrPrefix()),
	}
}

// RegisterSwaggerAPI registers swagger route with API Server
func RegisterSwaggerAPI(_ client.Context, rtr *mux.Router) {
	statikFS, err := fs.New()
	if err != nil {
		panic(err)
	}

	staticServer := http.FileServer(statikFS)
	rtr.PathPrefix("/swagger/").Handler(http.StripPrefix("/swagger/", staticServer))
}

// GetMaccPerms returns a copy of the module account permissions
func GetMaccPerms() map[string][]string {
	dupMaccPerms := make(map[string][]string)
	for k, v := range maccPerms {
		dupMaccPerms[k] = v
	}

	return dupMaccPerms
}

// initParamsKeeper init params keeper and its subspaces
func initParamsKeeper(
	appCodec codec.BinaryCodec, legacyAmino *codec.LegacyAmino, key, tkey storetypes.StoreKey,
) paramskeeper.Keeper {
	paramsKeeper := paramskeeper.NewKeeper(appCodec, legacyAmino, key, tkey)

	// SDK subspaces
	paramsKeeper.Subspace(authtypes.ModuleName)
	paramsKeeper.Subspace(banktypes.ModuleName)
	paramsKeeper.Subspace(stakingtypes.ModuleName)
	paramsKeeper.Subspace(distrtypes.ModuleName)
	paramsKeeper.Subspace(slashingtypes.ModuleName)
	paramsKeeper.Subspace(govtypes.ModuleName).WithKeyTable(govv1.ParamKeyTable()) //nolint: staticcheck
	// IBC subspaces
	keyTable := ibcclienttypes.ParamKeyTable()
	keyTable.RegisterParamSet(&ibcconnectiontypes.Params{})
	paramsKeeper.Subspace(ibcexported.ModuleName).WithKeyTable(keyTable)
	paramsKeeper.Subspace(ibctransfertypes.ModuleName).WithKeyTable(ibctransfertypes.ParamKeyTable())
	paramsKeeper.Subspace(icahosttypes.SubModuleName).WithKeyTable(icahosttypes.ParamKeyTable())
	// FIX: do we need a keytable?
	paramsKeeper.Subspace(ratelimittypes.ModuleName)
	// ethermint subspaces
	paramsKeeper.Subspace(evmtypes.ModuleName).WithKeyTable(evmtypes.ParamKeyTable()) //nolint: staticcheck
	paramsKeeper.Subspace(feemarkettypes.ModuleName).WithKeyTable(feemarkettypes.ParamKeyTable())
	// evmos subspaces
	paramsKeeper.Subspace(inflationtypes.ModuleName)
	paramsKeeper.Subspace(erc20types.ModuleName)
	return paramsKeeper
}

func (app *Atoshi) setupUpgradeHandlers() {
	// v20 upgrade handler
	app.UpgradeKeeper.SetUpgradeHandler(
		v20.UpgradeName,
		v20.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.AccountKeeper,
			app.EvmKeeper,
		),
	)

	// v20.1: refresh stale energy snapshots after wiring SendRestriction
	// into bank. See app/upgrades/v20_1/constants.go for the change set.
	app.UpgradeKeeper.SetUpgradeHandler(
		v20_1.UpgradeName,
		v20_1.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.EnergyKeeper,
		),
	)

	// v20.2: bundles post-audit fixes. The handler force-disables
	// x/inflation (audit Question 4) on live chains; all other audit
	// fixes are code-only and take effect on binary swap.
	app.UpgradeKeeper.SetUpgradeHandler(
		v20_2.UpgradeName,
		v20_2.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.InflationKeeper,
		),
	)

	// v20.3: adds two governance-tunable delegation-duration params
	// (default + max hard cap). Handler sets both to 86400 (24h) on
	// live chains so state has explicit values rather than relying on
	// the msg_server compiled-constant fallback.
	app.UpgradeKeeper.SetUpgradeHandler(
		v20_3.UpgradeName,
		v20_3.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.EnergyKeeper,
		),
	)

	// v20.4: the response to the 2026-10-26 bridge incident. Most of it is
	// code and rides along with the binary; the handler retunes the rate
	// limits from observed traffic (and fills in the four fields this
	// release adds, which would otherwise come up zero), recovers the ATOX
	// stranded at the token contract's own address, and claws back the ATOS
	// the replay over-issued. The two fund movements log and continue on
	// failure rather than aborting the upgrade -- see the handler.
	app.UpgradeKeeper.SetUpgradeHandler(
		v20_4.UpgradeName,
		v20_4.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.BankKeeper,
			app.StakingKeeper,
			app.BridgeAdapterKeeper,
			app.ICAHostKeeper,
			app.EvmKeeper,
		),
	)

	// v20.5: the response to the 2026-11-22 precompile mint and the audit
	// after it. The fixes are code; the handler revokes the vesting grants the
	// old tx.origin-based vesting approve could have planted.
	app.UpgradeKeeper.SetUpgradeHandler(
		v20_5.UpgradeName,
		v20_5.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.AuthzKeeper,
		),
	)

	// v22.0.0: V2 10T token relaunch & security hardening (cleanly based on v20.5.0).
	// Adds Hyperlane x/warp store, enables native ATOS contract guard, enables
	// self-bond consensus power (max 27 validators) & 1% self-bond double-sign
	// slashing into slash_pool, switches bridgeadapter to 1:1 peg + bridgeOutQuota,
	// and updates tokenomics price_base to $0.0003.
	app.UpgradeKeeper.SetUpgradeHandler(
		v22_0_0.UpgradeName,
		v22_0_0.CreateUpgradeHandler(
			app.mm, app.configurator,
			app.AccountKeeper,
			app.EvmKeeper,
			app.StakingKeeper,
			app.SlashingKeeper,
			app.BridgeAdapterKeeper,
			app.TokenomicsKeeper,
			app.ValidatorPolicyKeeper,
			app.EnergyKeeper,
			GetMaccPerms(),
		),
	)

	// When a planned update height is reached, the old binary will panic
	// writing on disk the height and name of the update that triggered it
	// This will read that value, and execute the preparations for the upgrade.
	upgradeInfo, err := app.UpgradeKeeper.ReadUpgradeInfoFromDisk()
	if err != nil {
		panic(fmt.Errorf("failed to read upgrade info from disk: %w", err))
	}

	if app.UpgradeKeeper.IsSkipHeight(upgradeInfo.Height) {
		return
	}

	var storeUpgrades *storetypes.StoreUpgrades

	switch upgradeInfo.Name {
	case v22_0_0.UpgradeName:
		storeUpgrades = &storetypes.StoreUpgrades{
			Added: []string{hlwarptypes.ModuleName, validatorpolicytypes.StoreKey},
		}
	default:
		// no-op
	}

	if storeUpgrades != nil {
		// configure store loader that checks if version == upgradeHeight and applies store upgrades
		app.SetStoreLoader(upgradetypes.UpgradeStoreLoader(upgradeInfo.Height, storeUpgrades))
	}
}

// feemarketKeeperShim adapts the concrete x/feemarket keeper into the
// minimal interface that x/energy needs (GetMinGasPrice). Lives here
// in app/ so x/energy/types doesn't need to import x/feemarket — keeps
// the energy module independent of feemarket's internals.
type feemarketKeeperShim struct {
	k feemarketkeeper.Keeper
}

func (s feemarketKeeperShim) GetMinGasPrice(ctx sdk.Context) math.LegacyDec {
	return s.k.GetParams(ctx).MinGasPrice
}
