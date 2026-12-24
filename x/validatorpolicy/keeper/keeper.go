package keeper

import (
	"context"
	"encoding/binary"
	"fmt"

	addresscodec "cosmossdk.io/core/address"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/atoshi-chain/atoshi/v20/x/validatorpolicy/types"
)

// StakingKeeper is the slice of staking used by admission checks and queries.
type StakingKeeper interface {
	ValidatorAddressCodec() addresscodec.Codec
	GetAllValidators(ctx context.Context) ([]stakingtypes.Validator, error)
	GetValidator(ctx context.Context, addr sdk.ValAddress) (stakingtypes.Validator, error)
	MaxValidators(ctx context.Context) (uint32, error)
	Jail(ctx context.Context, consAddr sdk.ConsAddress) error
	PowerReduction(ctx context.Context) math.Int
}

// SelfBondReader is implemented by the Atoshi staking wrapper.
type SelfBondReader interface {
	SelfBondTokens(ctx context.Context, validator stakingtypes.Validator) (math.Int, error)
	SelfBondConsensusPower(ctx context.Context, validator stakingtypes.Validator) (int64, error)
}

type Keeper struct {
	storeKey  storetypes.StoreKey
	cdc       codec.BinaryCodec
	authority sdk.AccAddress
	staking   StakingKeeper
	selfBond  SelfBondReader
}

func NewKeeper(storeKey storetypes.StoreKey, cdc codec.BinaryCodec, authority sdk.AccAddress) Keeper {
	return Keeper{storeKey: storeKey, cdc: cdc, authority: authority}
}

func (k *Keeper) SetStakingKeeper(sk StakingKeeper, selfBond SelfBondReader) {
	k.staking = sk
	k.selfBond = selfBond
}

func (k Keeper) IsAdmissionEnabled(ctx context.Context) bool {
	store := sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey)
	bz := store.Get(types.KeyPrefixParams)
	if len(bz) == 0 {
		return false
	}
	var params types.Params
	if err := k.cdc.Unmarshal(bz, &params); err != nil {
		panic(fmt.Errorf("unmarshal validatorpolicy params: %w", err))
	}
	return params.AdmissionEnabled
}

// SetAdmissionEnabled turns the shared switch on. There is no path back to off.
func (k Keeper) SetAdmissionEnabled(ctx context.Context, enabled bool) error {
	if !enabled {
		return fmt.Errorf("admission switch cannot be turned off")
	}
	return k.setParams(ctx, types.Params{AdmissionEnabled: true})
}

func (k Keeper) setParams(ctx context.Context, params types.Params) error {
	bz, err := k.cdc.Marshal(&params)
	if err != nil {
		return err
	}
	sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey).Set(types.KeyPrefixParams, bz)
	return nil
}

func (k Keeper) GetParams(ctx context.Context) types.Params {
	return types.Params{AdmissionEnabled: k.IsAdmissionEnabled(ctx)}
}

func admissionKey(operator sdk.ValAddress) []byte {
	return append(append([]byte{}, types.KeyPrefixAdmission...), operator.Bytes()...)
}

func (k Keeper) IsAdmitted(ctx context.Context, operator sdk.ValAddress) bool {
	return sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey).Has(admissionKey(operator))
}

func (k Keeper) IsAdmittedAddr(ctx context.Context, operator string) (bool, error) {
	addr, err := k.staking.ValidatorAddressCodec().StringToBytes(operator)
	if err != nil {
		return false, err
	}
	return k.IsAdmitted(ctx, addr), nil
}

func (k Keeper) SetAdmission(ctx context.Context, operator sdk.ValAddress, height int64) {
	var bz [8]byte
	binary.BigEndian.PutUint64(bz[:], uint64(height))
	sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey).Set(admissionKey(operator), bz[:])
}

func (k Keeper) RemoveAdmission(ctx context.Context, operator sdk.ValAddress) {
	sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey).Delete(admissionKey(operator))
}

func (k Keeper) GetAdmissions(ctx context.Context) []types.Admission {
	store := sdk.UnwrapSDKContext(ctx).KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, types.KeyPrefixAdmission)
	defer iter.Close()

	var out []types.Admission
	for ; iter.Valid(); iter.Next() {
		operator := sdk.ValAddress(iter.Key()[len(types.KeyPrefixAdmission):])
		height := int64(binary.BigEndian.Uint64(iter.Value()))
		out = append(out, types.Admission{Operator: operator.String(), ApprovedHeight: height})
	}
	return out
}

func (k Keeper) AdmissionCount(ctx context.Context) int {
	return len(k.GetAdmissions(ctx))
}

func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) error {
	if err := k.setParams(ctx, gs.Params); err != nil {
		return err
	}
	for _, admission := range gs.Admissions {
		addr, err := sdk.ValAddressFromBech32(admission.Operator)
		if err != nil {
			return err
		}
		k.SetAdmission(ctx, addr, admission.ApprovedHeight)
	}
	return nil
}

func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return &types.GenesisState{
		Params:     k.GetParams(ctx),
		Admissions: k.GetAdmissions(ctx),
	}
}
