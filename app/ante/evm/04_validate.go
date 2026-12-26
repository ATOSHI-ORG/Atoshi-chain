// Copyright Tharsis Labs Ltd.(Evmos)
// SPDX-License-Identifier:ENCL-1.0(https://github.com/evmos/evmos/blob/main/LICENSE)
package evm

import (
	"bytes"
	"errors"
	"math/big"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdktypes "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/gogoproto/proto"

	evmtypes "github.com/atoshi-chain/atoshi/v20/x/evm/types"
)

// ValidateMsg validates an Ethereum specific message type and returns an error
// if invalid. It checks the following requirements:
// - nil MUST be passed as the from address
// - If the transaction is a contract creation or call, the corresponding operation must be enabled in the EVM parameters
func ValidateMsg(
	evmParams evmtypes.Params,
	txData evmtypes.TxData,
	from sdktypes.AccAddress,
) error {
	if from != nil {
		return errorsmod.Wrapf(errortypes.ErrInvalidRequest, "invalid from address; expected nil; got: %q", from.String())
	}

	return checkDisabledCreateCall(
		txData,
		&evmParams.AccessControl,
	)
}

// checkDisabledCreateCall checks if the transaction is a contract creation or call,
// and if those actions are disabled through governance.
func checkDisabledCreateCall(
	txData evmtypes.TxData,
	permissions *evmtypes.AccessControl,
) error {
	to := txData.GetTo()
	blockCreate := permissions.Create.AccessType == evmtypes.AccessTypeRestricted
	blockCall := permissions.Call.AccessType == evmtypes.AccessTypeRestricted

	// return error if contract creation or call are disabled
	// and the transaction is trying to create a contract or call a contract.
	if blockCreate && to == nil {
		return errorsmod.Wrap(evmtypes.ErrCreateDisabled, "failed to create new contract")
	} else if blockCall && to != nil {
		return errorsmod.Wrap(evmtypes.ErrCallDisabled, "failed to perform a call")
	}
	return nil
}

// ValidateTxEncoding rejects an Ethereum tx whose bytes are not exactly the
// Cosmos envelope that BuildTx produces for its signed messages.
//
// The signature only covers the Ethereum payload. Everything around it -- unknown
// protobuf fields, extra fee coins, over-long address strings in an access list
// -- can be padded by anyone, takes block space, and is charged no gas
// (GHSA-vpqf-rvwx-h9gr). Rebuilding the messages from the decoded Ethereum txs
// rather than re-encoding them as received is what covers the nested padding.
func ValidateTxEncoding(msgs []sdktypes.Msg, txBytes []byte) error {
	canonical, err := encodeCanonicalEnvelope(msgs)
	if err != nil {
		return errorsmod.Wrap(err, "failed to encode the canonical tx envelope")
	}
	if !bytes.Equal(txBytes, canonical) {
		return errorsmod.Wrap(errortypes.ErrInvalidRequest, "ethereum tx envelope is not canonically encoded")
	}
	return nil
}

// encodeCanonicalEnvelope mirrors MsgEthereumTx.BuildTx, summing fee and gas over
// all messages as CheckTxFee expects.
func encodeCanonicalEnvelope(msgs []sdktypes.Msg) ([]byte, error) {
	option, err := codectypes.NewAnyWithValue(&evmtypes.ExtensionOptionsEthereumTx{})
	if err != nil {
		return nil, err
	}

	anys := make([]*codectypes.Any, 0, len(msgs))
	totalFee, totalGas := new(big.Int), uint64(0)
	for _, msg := range msgs {
		ethMsg, txData, err := evmtypes.UnpackEthMsg(msg)
		if err != nil {
			return nil, err
		}
		clean := &evmtypes.MsgEthereumTx{}
		if err := clean.FromEthereumTx(ethMsg.AsTransaction()); err != nil {
			return nil, err
		}
		msgAny, err := codectypes.NewAnyWithValue(clean)
		if err != nil {
			return nil, err
		}
		anys = append(anys, msgAny)
		totalFee.Add(totalFee, txData.Fee())
		totalGas += txData.GetGas()
	}

	// NewIntFromBigInt panics above this, and no coin can carry it.
	if totalFee.BitLen() > sdkmath.MaxBitLen {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest, "fee exceeds the maximum coin amount")
	}
	var fees sdktypes.Coins
	if totalFee.Sign() > 0 {
		fees = evmtypes.ConvertCoinsFrom18Decimals(sdktypes.Coins{
			sdktypes.NewCoin(evmtypes.GetEVMCoinDenom(), sdkmath.NewIntFromBigInt(totalFee)),
		})
	}

	return proto.Marshal(&tx.Tx{
		Body:     &tx.TxBody{Messages: anys, ExtensionOptions: []*codectypes.Any{option}},
		AuthInfo: &tx.AuthInfo{Fee: &tx.Fee{Amount: fees, GasLimit: totalGas}},
	})
}

// ValidateTx validates an Ethereum specific transaction type and returns an error if invalid.
//
// FIXME: this shouldn't be required if the tx was an Ethereum transaction type.
func ValidateTx(tx sdktypes.Tx) (*tx.Fee, error) {
	if t, ok := tx.(sdktypes.HasValidateBasic); ok {
		err := t.ValidateBasic()
		// ErrNoSignatures is fine with eth tx
		if err != nil && !errors.Is(err, errortypes.ErrNoSignatures) {
			return nil, errorsmod.Wrap(err, "tx basic validation failed")
		}
	}

	// For eth type cosmos tx, some fields should be verified as zero values,
	// since we will only verify the signature against the hash of the MsgEthereumTx.Data
	wrapperTx, ok := tx.(protoTxProvider)
	if !ok {
		return nil, errorsmod.Wrapf(errortypes.ErrUnknownRequest, "invalid tx type %T, didn't implement interface protoTxProvider", tx)
	}

	protoTx := wrapperTx.GetProtoTx()
	body := protoTx.Body
	if body.Memo != "" || body.TimeoutHeight != uint64(0) || len(body.NonCriticalExtensionOptions) > 0 {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest,
			"for eth tx body Memo TimeoutHeight NonCriticalExtensionOptions should be empty")
	}

	if len(body.ExtensionOptions) != 1 {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest, "for eth tx length of ExtensionOptions should be 1")
	}

	authInfo := protoTx.AuthInfo
	if len(authInfo.SignerInfos) > 0 {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest, "for eth tx AuthInfo SignerInfos should be empty")
	}

	if authInfo.Fee.Payer != "" || authInfo.Fee.Granter != "" {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest, "for eth tx AuthInfo Fee payer and granter should be empty")
	}

	sigs := protoTx.Signatures
	if len(sigs) > 0 {
		return nil, errorsmod.Wrap(errortypes.ErrInvalidRequest, "for eth tx Signatures should be empty")
	}

	return authInfo.Fee, nil
}

// CheckTxFee checks if the Amount and GasLimit fields of the txFeeInfo input
// are equal to the txFee coins and the txGasLimit value.
// The function expects txFeeInfo to contains coins in the original decimal
// representation.
func CheckTxFee(txFeeInfo *tx.Fee, txFee *big.Int, txGasLimit uint64) error {
	if txFeeInfo == nil {
		return nil
	}

	convertedAmount := sdkmath.NewIntFromBigInt(evmtypes.ConvertAmountFrom18DecimalsBigInt(txFee))

	baseDenom := evmtypes.GetEVMCoinDenom()
	if !txFeeInfo.Amount.AmountOf(baseDenom).Equal(convertedAmount) {
		return errorsmod.Wrapf(errortypes.ErrInvalidRequest, "invalid AuthInfo Fee Amount (%s != %s)", txFeeInfo.Amount, convertedAmount)
	}

	if txFeeInfo.GasLimit != txGasLimit {
		return errorsmod.Wrapf(errortypes.ErrInvalidRequest, "invalid AuthInfo Fee GasLimit (%d != %d)", txFeeInfo.GasLimit, txGasLimit)
	}

	return nil
}
