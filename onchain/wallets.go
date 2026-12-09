package onchain

import (
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Wallets caches the parsed wallet of each private key; the zero value is ready.
type Wallets struct{ cache utils.Cache[*Wallet] }

// Of returns the wallet of a private key (CodeAccKeyError when it does not parse).
func (w *Wallets) Of(secret string) (*Wallet, *errs.Error) {
	return w.cache.Get(secret, nil, func() (*Wallet, *errs.Error) {
		res, err := NewWallet(secret)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "%s", err.Error())
		}
		return res, nil
	})
}
