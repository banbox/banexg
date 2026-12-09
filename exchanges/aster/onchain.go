package aster

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

var _ banexg.OnchainExchange = (*Aster)(nil)

// Optional params of ApproveAgent / Withdraw.
const (
	ParamExpired      = "expired"      // agent expiry in ms, default one year
	ParamCanSpotTrade = "canSpotTrade" // default true
	ParamCanPerpTrade = "canPerpTrade" // default true
	ParamCanWithdraw  = "canWithdraw"  // default false, requires ipWhitelist
	ParamIpWhitelist  = "ipWhitelist"  // space separated IPs or CIDRs
	ParamChainId      = "chainId"      // withdraw chain: 1 ETH, 56 BSC (default), 42161 Arbitrum
	ParamFee          = "fee"          // withdraw fee, default the estimated gas cost
)

var withdrawChains = map[string]string{"1": "ETH", "56": "BSC", "42161": "Arbitrum"}

func (e *Aster) creds(params map[string]interface{}) (*banexg.Credential, *errs.Error) {
	_, creds, err := e.GetAccountCreds(e.GetAccName(params))
	return creds, err
}

// WalletAddress returns the signer address derived from the secret key of the default account.
func (e *Aster) WalletAddress() string {
	creds, err := e.creds(nil)
	if err != nil {
		return ""
	}
	w, err := e.wallet(creds.Secret)
	if err != nil {
		return ""
	}
	return onchain.ChecksumAddress(w.Address())
}

// AccountAddress returns the account the signer acts for: ApiKey, or the signer itself.
func (e *Aster) AccountAddress() string {
	creds, err := e.creds(nil)
	if err != nil {
		return ""
	}
	return cmp.Or(creds.ApiKey, e.WalletAddress())
}

func (e *Aster) postJson(method string, args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	content, err := e.CallApi(method, method, args)
	if err != nil {
		return nil, err
	}
	var res map[string]interface{}
	if err2 := utils.UnmarshalString(content, &res, utils.JsonNumDefault); err2 != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err2)
	}
	return res, nil
}

// ApproveAgent registers agentAddr as an API wallet of the account (registerAndApproveAgent).
// The secret of the calling account must be the master wallet key.
func (e *Aster) ApproveAgent(agentAddr, name string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	creds, err := e.creds(args)
	if err != nil {
		return nil, err
	}
	w, err := e.wallet(creds.Secret)
	if err != nil {
		return nil, err
	}
	user := userOf(creds, w) // of the account that signs, not of the default one
	expired := utils.PopMapVal(args, ParamExpired, time.UnixMilli(e.MilliSeconds()).AddDate(1, 0, 0).UnixMilli())
	body := map[string]interface{}{
		"user": user, "nonce": e.nextNonce(), "agentName": name, "agentAddress": agentAddr, "expired": expired,
		"signatureChainId": chainIDMainWallet, "canSpotTrade": utils.PopMapVal(args, ParamCanSpotTrade, true),
		"canPerpTrade": utils.PopMapVal(args, ParamCanPerpTrade, true), "canWithdraw": utils.PopMapVal(args, ParamCanWithdraw, false),
		"ipWhitelist": utils.PopMapVal(args, ParamIpWhitelist, ""),
	}
	// the signed message is the fixed field order of the docs, not the sorted request query
	msg := ""
	for _, k := range []string{"user", "nonce", "agentName", "agentAddress", "expired", "signatureChainId",
		"canSpotTrade", "canPerpTrade", "canWithdraw", "ipWhitelist"} {
		msg += fmt.Sprintf("&%s=%v", k, body[k])
	}
	sig, err2 := signMsg(w, chainIDMainWallet, msg[1:])
	if err2 != nil {
		return nil, errs.New(errs.CodeRunTime, err2)
	}
	body["signature"] = sig
	if code, ok := args[banexg.ParamAccount]; ok {
		body[banexg.ParamAccount] = code
	}
	return e.postJson(MethodRegisterAgent, body)
}

// TransferInternal moves an asset between the spot and perp ledgers ("spot" <-> "perp").
func (e *Aster) TransferInternal(coin string, amount float64, from, to string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	var kind string
	switch {
	case from == "spot" && to == "perp":
		kind = "SPOT_FUTURE"
	case from == "perp" && to == "spot":
		kind = "FUTURE_SPOT"
	}
	if amount <= 0 || kind == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid transfer %v %s -> %s, expect spot<->perp", amount, from, to)
	}
	args := utils.SafeParams(params)
	args["asset"], args["kindType"] = strings.ToUpper(coin), kind
	args["amount"] = strconv.FormatFloat(amount, 'f', -1, 64)
	args["clientTranId"] = "banexg" + strconv.FormatInt(e.nextNonce(), 10)
	return e.postJson(MethodWalletTransfer, args)
}

// Withdraw sends funds from the spot ledger to the account's own address on chain params[ParamChainId].
func (e *Aster) Withdraw(coin string, amount float64, toAddr string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	chainID := fmt.Sprint(utils.PopMapVal(args, ParamChainId, "56"))
	chain, ok := withdrawChains[chainID]
	if amount <= 0 || len(toAddr) != 42 || !strings.HasPrefix(toAddr, "0x") || !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid amount, address or chainId (one of 1, 56, 42161)")
	}
	coin = strings.ToUpper(coin)
	fee := ""
	if v, ok := args[ParamFee]; ok {
		fee = utils.ParamStr(v)
		delete(args, ParamFee)
	} else {
		est, err := e.postJson(MethodWithdrawFee, map[string]interface{}{"chainId": chainID, "asset": coin})
		if err != nil {
			return nil, err
		}
		fee = utils.ParamStr(est["gasCost"])
	}
	creds, err := e.creds(args)
	if err != nil {
		return nil, err
	}
	w, err := e.wallet(creds.Secret)
	if err != nil {
		return nil, err
	}
	nonce := e.nextNonce()
	amtText := strconv.FormatFloat(amount, 'f', -1, 64)
	sig, err2 := signWithdraw(w, e.Hosts.TestNet, toAddr, chain, coin, amtText, fee, nonce)
	if err2 != nil {
		return nil, errs.New(errs.CodeRunTime, err2)
	}
	args["chainId"], args["asset"], args["amount"], args["fee"] = chainID, coin, amtText, fee
	args["receiver"], args["userNonce"], args["userSignature"] = toAddr, strconv.FormatInt(nonce, 10), sig
	return e.postJson(MethodWithdraw, args)
}
