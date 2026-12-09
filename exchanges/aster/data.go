package aster

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
)

const (
	// signature domain chain ids of the AsterSignTransaction typed data
	chainIDMain = 1666
	chainIDTest = 714
	// main-wallet actions (approve agent) are signed with chain 56 and declare it in signatureChainId
	chainIDMainWallet = 56
	zeroAddress       = "0x0000000000000000000000000000000000000000"
)

// Method names of the endpoints that binance does not define.
const (
	MethodRegisterAgent  = "aster:registerAndApproveAgent"
	MethodWalletTransfer = "aster:walletTransfer"
	MethodWithdraw       = "aster:userWithdraw"
	MethodWithdrawFee    = "aster:withdrawEstimateFee"
)

// privateHosts are the host keys whose endpoints need the agent signature.
var privateHosts = map[string]bool{
	binance.HostFApiPrivate:   true,
	binance.HostFApiPrivateV2: true,
	binance.HostPrivate:       true,
}

var venueSpec = banexg.VenueSpec{
	Params: map[string][]banexg.ParamDoc{
		banexg.ApiApproveAgent: {
			{Key: ParamExpired, Doc: "agent expiry in unix ms, default one year"},
			{Key: ParamCanSpotTrade, Doc: "default true"},
			{Key: ParamCanPerpTrade, Doc: "default true"},
			{Key: ParamCanWithdraw, Doc: "default false, requires ipWhitelist"},
			{Key: ParamIpWhitelist, Doc: "space separated IPs or CIDRs"},
		},
		banexg.ApiWithdraw: {
			{Key: ParamChainId, Doc: "withdraw chain: 1 ETH, 56 BSC (default), 42161 Arbitrum"},
			{Key: ParamFee, Doc: "withdraw fee in the asset, default the estimated gas cost"},
		},
		banexg.ApiCreateOrder: {
			{Key: banexg.ParamTriggerBy, Doc: "futures: last or mark"},
			{Key: banexg.ParamCallbackRate, Doc: "trailing percent"},
		},
	},
}
