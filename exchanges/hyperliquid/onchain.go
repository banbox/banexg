package hyperliquid

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.OnchainExchange = (*Hyperliquid)(nil)

// WalletAddress returns the signer address derived from the secret key of the default account.
func (e *Hyperliquid) WalletAddress() string {
	acc, err := e.GetAccount("")
	if err != nil || acc.Creds == nil {
		return ""
	}
	w, err := e.wallet(acc.Creds.Secret)
	if err != nil {
		return ""
	}
	return w.Address()
}

// AccountAddress returns the account the signer acts for: ApiKey, or the signer itself.
func (e *Hyperliquid) AccountAddress() string {
	addr, err := e.accountAddr(nil)
	if err != nil {
		return ""
	}
	return addr
}

func (e *Hyperliquid) post(action omap, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	rsp, err := e.postAction(action, params)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"status": rsp.Status, "response": string(rsp.Response)}, nil
}

// ApproveAgent authorizes agentAddr as an API wallet of the account. Must be signed by the master key.
func (e *Hyperliquid) ApproveAgent(agentAddr, name string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	action := omap{{"type", "approveAgent"}, {"agentAddress", strings.ToLower(agentAddr)}, {"agentName", name}, {"nonce", e.nextNonce()}}
	return e.post(action, params)
}

// TransferInternal moves USDC between the spot and perp balances ("spot" <-> "perp") of the account.
func (e *Hyperliquid) TransferInternal(coin string, amount float64, from, to string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if !strings.EqualFold(coin, usdc) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "only USDC can be transferred between spot and perp")
	}
	if amount <= 0 || from == to || !(from == "spot" && to == "perp" || from == "perp" && to == "spot") {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid transfer %v %s -> %s, expect spot<->perp", amount, from, to)
	}
	text := fmtNum(amount)
	vault, err := e.vaultAddr(params)
	if err != nil {
		return nil, err
	}
	if vault != "" {
		text += " subaccount:" + vault
	}
	action := omap{{"type", "usdClassTransfer"}, {"amount", text}, {"toPerp", to == "perp"}, {"nonce", e.nextNonce()}}
	return e.post(action, params)
}

// Withdraw sends USDC to an Arbitrum address through the bridge (withdraw3). With params[ParamInternal]
// true it instead sends USDC to another Hyperliquid account (usdSend).
func (e *Hyperliquid) Withdraw(coin string, amount float64, toAddr string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if !strings.EqualFold(coin, usdc) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "only USDC can be withdrawn or sent")
	}
	if amount <= 0 || len(toAddr) != 42 || !strings.HasPrefix(toAddr, "0x") {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid amount or destination address")
	}
	typ := "withdraw3"
	if utils.GetMapVal(params, ParamInternal, false) {
		typ = "usdSend"
	}
	action := omap{{"type", typ}, {"destination", strings.ToLower(toAddr)}, {"amount", fmtNum(amount)}, {"time", e.nextNonce()}}
	return e.post(action, params)
}
