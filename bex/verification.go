package bex

import "github.com/banbox/banexg"

// verification is the recorded verification of every registered adapter against the real venue. docs/support.md
// carries the same table for readers; TestVerificationMatchesSupportDoc keeps both equal.
var verification = map[string]struct{ Level, Scope string }{
	"alpaca":      {banexg.VerifyTestnet, "Paper account, free IEX data. Paid feeds not verified."},
	"aster":       {banexg.VerifyNone, "Orders, agent approval, transfers, private streams not verified."},
	"backpack":    {banexg.VerifyNone, "Private API checked against docs and stubs only."},
	"binance":     {banexg.VerifyTestnet, "Spot testnet only. Futures, leverage, positions, funding not verified."},
	"bingx":       {banexg.VerifyNone, "Private API not verified; ccxt cross-check incomplete."},
	"bitget":      {banexg.VerifyNone, "Private API tested against stubs only."},
	"bybit":       {banexg.VerifyNone, "No live private verification recorded."},
	"china":       {banexg.VerifyNotApplicable, "Local instrument, fee and margin rules; no quotes, no orders."},
	"coinbase":    {banexg.VerifyNone, "Private API not verified against a real account."},
	"cryptocom":   {banexg.VerifyNone, "Private API not verified; default contract fees are placeholders."},
	"ctrader":     {banexg.VerifyNone, "Only public endpoints run live; account and trading paths use a fake server."},
	"databento":   {banexg.VerifyNotApplicable, "Only the bad-key reply was run live."},
	"deribit":     {banexg.VerifyTestnet, "Private REST and streams verified on testnet."},
	"dydx":        {banexg.VerifyPartly, "Testnet accepted signed orders/cancels; funded paths (balances, fills, positions) not verified."},
	"edgex":       {banexg.VerifyNone, "Signing matches official SDKs; live orders not verified."},
	"eodhd":       {banexg.VerifyNotApplicable, "Bars, quotes, corporate actions, fundamentals run with the demo token; catalog and calendar not."},
	"extended":    {banexg.VerifyNone, "Order payloads match official SDK; private API not verified."},
	"gate":        {banexg.VerifyTestnet, "USDT perp on testnet. Spot fills, hedge mode, unified account, BTC perp not verified."},
	"grvt":        {banexg.VerifyNone, "Public API verified on testnet; private API not verified."},
	"htx":         {banexg.VerifyNone, "Private API not verified; some payloads inferred from ccxt."},
	"hyperliquid": {banexg.VerifyNone, "Signing matches official SDK vectors; read-only live smoke tests; no live orders."},
	"ig":          {banexg.VerifyNone, "Only the bad-key reply was run live."},
	"kis":         {banexg.VerifyNone, "Only the instrument file download was run live."},
	"kraken":      {banexg.VerifyNone, "Private API not verified."},
	"kucoin":      {banexg.VerifyNone, "Private REST and streams not verified."},
	"lighter":     {banexg.VerifyNone, "Signing matches official SDK; no order was ever sent."},
	"longbridge":  {banexg.VerifyNone, "Nothing run live."},
	"massive":     {banexg.VerifyNotApplicable, "No authenticated endpoint was run live."},
	"mexc":        {banexg.VerifyNone, "Private REST and streams not verified. No trigger orders."},
	"oanda":       {banexg.VerifyNone, "Nothing run live."},
	"okx":         {banexg.VerifyTestnet, "Demo spot only (orders, algo orders, private streams). Derivative trading not verified."},
	"pacifica":    {banexg.VerifyNone, "Signing matches official SDK; private and trading endpoints not verified."},
	"paradex":     {banexg.VerifyPartly, "Testnet login, private reads and stream auth verified; orders not verified."},
	"saxo":        {banexg.VerifyTestnet, "SIM forex orders and streams. Stock quotes/bars and token refresh not verified."},
	"tiger":       {banexg.VerifyNone, "Nothing run live; response shapes built from SDK field names."},
	"tqsdk":       {banexg.VerifyNone, "Tested against a fake server only."},
	"tradovate":   {banexg.VerifyNone, "Only handshake and bad-credential replies were run live."},
	"tushare":     {banexg.VerifyNotApplicable, "Nothing run live."},
	"ustreasury":  {banexg.VerifyNotApplicable, "Public Treasury sources have live tests; FRED not verified with a real key."},
	"webull":      {banexg.VerifyNone, "Nothing run live."},
	"zerodha":     {banexg.VerifyNone, "Only the instrument dump was run live."},
}

// VerificationOf returns the verification level and scope of a registered venue; "" when unknown.
func VerificationOf(name string) (level, scope string) {
	v := verification[name]
	return v.Level, v.Scope
}
