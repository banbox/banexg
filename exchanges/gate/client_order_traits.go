package gate

import "github.com/banbox/banexg"

var _ banexg.ClientOrderTraitsCapability = (*Gate)(nil)

// ClientOrderTraits declares the venue's client order id facts.
// Reuse: gate/readme.md says futures accepts duplicate text ids while errors.go maps REPEATED_CREATION; spot behaviour is not
// verified, so one value cannot be stated: unknown.
// Lookup: orderIDArg turns ParamClientOrderId into the t- prefixed text used as the order id path, gate/biz_order.go.
func (*Gate) ClientOrderTraits() banexg.ClientOrderTraits {
	return banexg.ClientOrderTraits{Reuse: banexg.ClientIDReuseUnknown, LookupByClientID: true}
}
