package banexg

import "github.com/banbox/banexg/errs"

// OnchainExchange is an optional capability of wallet-signed (on-chain / DEX) adapters.
// Callers must type-assert; centralized exchanges do not implement it.
// Credentials map to a wallet: ApiKey = account (master) wallet address, Secret = the
// private key that signs requests (usually an approved API/agent wallet). Trading and
// market data go through the regular BanExchange methods; this interface only covers the
// operations that exist because funds are custodied by a smart contract or L1.
type OnchainExchange interface {
	// WalletAddress returns the signer wallet address derived from the secret key.
	WalletAddress() string
	// AccountAddress returns the account the signer acts for (master wallet or ApiKey).
	AccountAddress() string
	// ApproveAgent authorizes agentAddr to trade for the account. Must be signed by the master key.
	ApproveAgent(agentAddr, name string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
	// TransferInternal moves funds between the venue's internal ledgers (e.g. "spot" <-> "perp").
	TransferInternal(coin string, amount float64, from, to string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
	// Withdraw sends funds from the venue back to an on-chain address.
	Withdraw(coin string, amount float64, toAddr string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
}
