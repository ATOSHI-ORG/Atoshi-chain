package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
)

func RegisterLegacyAminoCodec(cdc *codec.LegacyAmino) {
	cdc.RegisterConcrete(&MsgClaimMigrationTokens{}, "atoshi/tokenomics/MsgClaimMigrationTokens", nil)
	cdc.RegisterConcrete(&MsgUpdateParams{}, "atoshi/tokenomics/MsgUpdateParams", nil)
	cdc.RegisterConcrete(&MsgSpendSlashPool{}, "atoshi/tokenomics/MsgSpendSlashPool", nil)
	cdc.RegisterConcrete(&MsgForceJail{}, "atoshi/tokenomics/MsgForceJail", nil)
	cdc.RegisterConcrete(&MsgSetBridgeOutQuota{}, "atoshi/tokenomics/MsgSetBridgeOutQuota", nil)
	cdc.RegisterConcrete(&MsgSeedLegacyDebts{}, "atoshi/tokenomics/MsgSeedLegacyDebts", nil)
	cdc.RegisterConcrete(&MsgSetNativeContractGuard{}, "atoshi/tokenomics/MsgSetNativeContractGuard", nil)
	cdc.RegisterConcrete(&MsgSetWarpTokenMetadata{}, "atoshi/tokenomics/MsgSetWarpTokenMetadata", nil)
}

// RegisterInterfaces registers tokenomics Msg types so the SDK can decode and
// route them through the standard tx pipeline.
func RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	registry.RegisterImplementations((*sdk.Msg)(nil),
		&MsgClaimMigrationTokens{},
		&MsgUpdateParams{},
		&MsgSpendSlashPool{},
		&MsgForceJail{},
		&MsgSetBridgeOutQuota{},
		&MsgSeedLegacyDebts{},
		&MsgSetNativeContractGuard{},
		&MsgSetWarpTokenMetadata{},
	)
	msgservice.RegisterMsgServiceDesc(registry, &_Msg_serviceDesc)
}
