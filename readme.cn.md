[English](readme.md)

# BanExg
一套 Go API，统一访问加密货币交易所与 DEX、股票和期货券商、外汇/CFD 经纪商以及数据供应商的行情与交易。已注册 41 个场所，不依赖 CGO。

[![DeepWiki问答](https://deepwiki.com/badge.svg)](https://deepwiki.com/banbox/banexg)

## 支持的场所
| 市场 | 场所 |
| --- | --- |
| 加密货币 CEX | `binance` `okx` `bybit` `bitget` `gate` `kucoin` `mexc` `htx` `kraken` `coinbase` `bingx` `cryptocom` `deribit` `backpack` |
| 加密货币 DEX | `hyperliquid` `aster` `lighter` `paradex` `extended` `grvt` `edgex` `pacifica` `dydx` |
| 股票 / ETF（券商） | `alpaca`（美股）`longbridge`（港美）`tiger` `webull` `kis`（韩国）`zerodha`（印度）`saxo` |
| 期货 | `tradovate`（CME 等）`tqsdk`（国内）`zerodha`（印度）`china`（国内期货本地规则，不联网） |
| 外汇 / CFD | `oanda` `ctrader` `ig` `saxo` |
| 债券与利率（仅数据） | `ustreasury` |
| 仅数据 | `massive`（美股）`eodhd`（全球日终）`tushare`（A 股）`databento`（期货历史） |

各场所能做什么（行情、websocket、交易、持仓、资金费率、历史归档等）、覆盖市场、所需凭证和测试环境见 **[docs/support.md](docs/support.md)**（英文）。

> **验证状态。** 大多数私有接口和交易接口**没有**在真实场所验证过，只做了离线测试。
> 仅以下场所在测试环境实际下过单：`binance`（现货）、`okx`（现货）、`gate`（USDT 永续）、`deribit`、`alpaca`（模拟账户）、`saxo`（SIM 外汇）。
> `paradex` 和 `dydx` 为部分验证。依赖任何场所前，请查看 [docs/support.md](docs/support.md) 并先用小额测试。

另外支持：单实例多账户、websocket 断线自动重连并恢复订阅、websocket 录制与回放（用于回测）。

## 安装
```sh
go get github.com/banbox/banexg
```
通过 `bex` 注册表创建场所；各适配器位于 `exchanges/<name>/`。

## 快速开始

### 读取 K 线
```go
package main

import (
	"fmt"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/bex"
)

func main() {
	// 场所不具备该能力时 NewAs 返回错误
	exg, err := bex.NewAs[banexg.DataSource]("binance", map[string]interface{}{
		banexg.OptMarketType: banexg.MarketLinear, // U 本位合约；默认现货
	})
	if err != nil {
		panic(err)
	}
	defer exg.Close()
	bars, err := exg.FetchOHLCV("ETH/USDT:USDT", "1d", 0, 10, nil)
	if err != nil {
		panic(err)
	}
	for _, k := range bars {
		fmt.Println(k.Time, k.Open, k.High, k.Low, k.Close, k.Volume) // Time: UTC 毫秒
	}
}
```

### 能力接口
所有场所都是 `banexg.Venue`（身份、市场与币种目录 `AllMarkets`/`CurrencyByCode`、精度与手续费、录制回放）；其余都是适配器真正支持才实现的小接口（`OrderTrader`、`PositionFetcher`、`FundingFetcher`、`OrderBookWatcher`、`AccountDownloadCapability`、`ArchiveURLCapability`、`MarketHistoryProvider` ……），没有全能接口。按需断言：`f, ok := v.(banexg.FundingFetcher)`、`banexg.As[T](v)` 或 `bex.NewAs[T](name, opts)`。`banexg.LastPrices(v, symbols, params)` 优先用场所的 `LastPriceFetcher`，没有则回退 tickers。

### 下单
```go
exg, err := bex.NewAs[banexg.TradingVenue]("binance", map[string]interface{}{
	banexg.OptEnv:       "test", // 测试环境：使用测试网密钥
	banexg.OptApiKey:    os.Getenv("API_KEY"),
	banexg.OptApiSecret: os.Getenv("API_SECRET"),
})
if err != nil {
	panic(err)
}
defer exg.Close()
order, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 50000,
	map[string]interface{}{
		banexg.ParamClientOrderId: "demo-1",
		banexg.ParamPostOnly:      true,
	})
switch {
case err == nil:
	fmt.Println(order.ID, order.Status)
case err.Code == errs.CodeExecutionUnknown:
	// 订单可能已存在。不要重发，先查询。
	open, qErr := exg.FetchOpenOrders("BTC/USDT", 0, 100, nil)
	fmt.Println(open, qErr) // 不在挂单中不代表没成交：还要查 FetchOrders / 持仓
default:
	fmt.Println(err.Short())
}
```

### 发现场所及其选项
```go
// 可交易股票的场所；无需创建实例或凭证
for _, e := range bex.Find[banexg.OrderTrader](banexg.AssetStock) {
	fmt.Println(e.Name)
}
fmt.Println(bex.Supports[banexg.FundingFetcher]("hyperliquid"))

info, err := bex.Describe("alpaca")
if err != nil {
	panic(err)
}
fmt.Println(info.Capabilities, info.Creds, info.TimeFrames)
for _, o := range info.Options { // 该场所的构造选项
	fmt.Println(o.Key, o.Doc)
}
for _, p := range info.Params[banexg.ApiCreateOrder] { // 该方法的额外参数
	fmt.Println(p.Key, p.Doc)
}
```

### 场所专属选项、参数与能力
构造选项放在构造 map 中，单次调用的设置放在 `params` 中。只有部分场所具备的能力是独立接口，用类型断言获取。
```go
exg, err := bex.NewAs[banexg.TradingVenue]("alpaca", map[string]interface{}{
	banexg.OptEnv:  "test",
	banexg.OptFeed: "iex", // 见 Describe("alpaca")
})
if err != nil {
	panic(err)
}
bars, err := exg.FetchOHLCV("AAPL.US", "1h", 0, 10, map[string]interface{}{banexg.ParamFeed: "iex"})
fmt.Println(len(bars), err)

if w, ok := exg.(banexg.OHLCVWatcher); ok {
	ch, err := w.WatchOHLCVs([][2]string{{"AAPL.US", "1m"}}, nil)
	if err == nil {
		fmt.Println(<-ch)
	}
}
if s, ok := exg.(banexg.MarginModeSetter); ok { // alpaca 为 false
	_, err = s.SetMarginMode("BTC/USDT:USDT", banexg.MarginIsolated, nil)
}
```

## 通用约定

### 品种代码
一律使用统一 symbol；`LoadMarkets` 列出全部品种，`GetMarket(symbol)` 返回精度和限制。

| 资产 | 格式 | 示例 |
| --- | --- | --- |
| 加密现货 | `BASE/QUOTE` | `BTC/USDT` |
| 永续 | `BASE/QUOTE:SETTLE` | `BTC/USDT:USDT`（正向）、`BTC/USD:BTC`（反向） |
| 交割合约 / 期权 | `...-YYMMDD[-STRIKE-C\|P]` | `BTC/USD:BTC-261225`、`BTC/USD:BTC-270129-105000-C` |
| 股票 / ETF | `CODE.MARKET` | `AAPL.US`、`0700.HK`、`600519.SH`、`005930.KS`、`RELIANCE.NS` |
| 场内期货 | 品种 + 合约月份 | `ES2612`（tradovate、databento）、`rb2701`（国内） |
| 外汇 / CFD | `BASE/QUOTE` | `EUR/USD`、`XAU/USD` |
| 债券 | CUSIP | `912810QX9`（利率历史用 FRED 序列号，如 `DGS10`） |

### 凭证与环境
* 选项：`OptApiKey`、`OptApiSecret`、`OptPassword`（passphrase）、`OptUID`（账户 ID）、`OptToken`（访问令牌）。某场所需要哪些见 `bex.Describe(name).Creds`（其中 `Secret` 对应 `OptApiSecret`）和 [docs/support.md](docs/support.md)。钱包签名的 DEX 用 `OptApiSecret` 传私钥。
* 多账户：`OptAccCreds: map[string]map[string]interface{}{"a1": {"ApiKey": "..", "ApiSecret": ".."}}`，默认账户用 `OptAccName` 指定，单次调用用 `params[banexg.ParamAccount]`。
* `OptNoTrade: true` 禁止交易类请求（只读账户）。
* `OptEnv: "test"` 选择测试网 / 模拟盘 / demo。并非每个场所都有，没有的会直接报错：见 [docs/support.md](docs/support.md) 中的表格。
* 其他常用选项：`OptProxy`、`OptMarketType`（`MarketSpot/MarketMargin/MarketLinear/MarketInverse/MarketOption`）、`OptContractType`（`MarketSwap/MarketFuture`）、`OptTimeInForce`、`OptFees`、`OptHttpTimeout`。

### 订单
* 类型：`market`、`limit`、`stop_market`、`stop_limit`、`take_profit_market`、`take_profit_limit`、`trailing_stop_market`（`banexg.OdType*`）；方向 `buy` / `sell`。没有场所支持全部类型。
* `*_market` 类型忽略价格；`limit` 和 `*_limit` 必须给价格。只做 maker 用 `ParamPostOnly`，不是订单类型。
* 股票、ETF、期货默认有效期为 `DAY`，其余为 `GTC`。
* 场所无法表达的通用选项会返回错误，不会被静默丢弃。适配器不认识的参数通常原样发给场所。

| 参数（`banexg.Param...`） | 含义 |
| --- | --- |
| `ClientOrderId`、`TimeInForce`、`PostOnly`、`ReduceOnly` | 常用订单标志；客户端订单号格式因场所而异 |
| `PositionSide`、`MarginMode`、`PositionId` | 双向持仓方向、全仓/逐仓、外汇/CFD 要平的持仓 |
| `TriggerPrice`、`TriggerBy`、`TriggerDirection` | 触发单（`TriggerBy*`：last、mark、index 等） |
| `StopLossPrice`、`TakeProfitPrice`、`StopLossDistance`、`TakeProfitDistance` | 止损止盈 |
| `TrailingDistance`（价差）、`CallbackRate`（百分比）、`ActivationPrice` | 跟踪止损 |
| `Cost`、`Slippage`（0.01 = 1%）、`PriceBound` | 按金额下市价单、价格保护 |
| `GoodTillDate`（UTC 毫秒）、`Session` | 股票/期货的到期时间与交易时段 |

`take_profit_*` 一定是止盈触发，`stop_*` 一定是止损触发。

### 交易规则、费用、保证金与日历
各市场的差异以品种元数据表达，调用方不需要按场所名写分支。零值一律表示“未知”，与“无限制”可区分。

| 字段 / 接口 | 含义 |
| --- | --- |
| `Market.ExgReal` / `ListingMIC()`、`Market.Product`、`Underlying` | 所有适配器的 `ExgReal` 都是上市交易所的 ISO 10383 MIC（场外、加密、指数公司指数为空）；`Product` 是交易所写法的品种根，上市期货的 `Underlying` 与它相同 |
| `StockSpec.LotSize`、`Precision.Amount` | 股票数量单位是股：`Precision.Amount` 是股数步长（不是每手股数），`LotSize` 是整手，买入最小量/递增量在 `Rules.MinBuyQty/BuyQtyStep`，零股规则在 `Rules.OddLot`；`Market.CheckBoardLot` |
| `ParamQuoteOnly`、`ParamSettledCash`、`ParamUpdateSpeed` | 可对任何场所传的中性提示参数：有对应行为的场所生效，其余场所不会收到 |
| `Market.Rules`（`*TradeRules`） | `SellLockDays`（T+N）、`ShortSell`、`PriceLimit` 与 `LimitUpPct/LimitDownPct`、`OddLot`、`MinBuyQty/BuyQtyStep`、`CloseMode`（今/昨仓平仓方式）、`SettleDays`、`Delivery`、`StampDuty/TransferFee` |
| `Market.FeeSpec`（`*FeeSpec`） | 结构化费用：按成交额 / 每单位 / 每张 / 每单，开仓、平仓、平今费率，最低收费，币种；`Market.MakerTaker()` 区分“零”与“未知” |
| `Market.MarginSpec`（`*MarginSpec`） | 多空初始 / 维持保证金率，每张保证金金额 |
| `Market.ListingMIC()`、`Market.Product`、`Market.Calendar` | 上市交易所的 ISO 10383 MIC、衍生品品种根（交易所写法）、跟随的交易所日历 |
| `CalendarProvider`、`CalendarSpanProvider` | 交易日历（约定见 `asset_session.go`：时段列在结算日下、升序去重）及来源确知的日期范围 |
| `PriceLimitFetcher`、`Ticker.UpperLimit/LowerLimit` | 每日涨跌停价 |
| `FundamentalsFetcher` | 财报与估值，`FinReport.Items` 使用 `fin_dict.go` 的标准字段名（`banexg.Fin*`） |

交易所公开规则（A 股各板块、国内期货各交易所、港股、美股）集中在 `exchange_rules.go`，加载市场时自动合并；各适配器实际填充的字段见其 readme。

### 错误处理
调用返回 `*errs.Error`（成功时为 nil），按 `err.Code` 分支。请保持该类型：把 nil 的 `*errs.Error` 赋给 `error` 变量后，该变量不等于 nil。

| 错误码（`errs.Code...`） | 含义 |
| --- | --- |
| `ExecutionUnknown` | 交易请求没有得到确认（超时、网络故障、5xx）。**不要盲目重发**，先按客户端订单号对账（见 `docs/error_codes.md`）。库不会自动重试。 |
| `NotSupport`、`ParamInvalid`、`ParamRequired` | 场所不支持，或参数错误 |
| `CredsRequired`、`Unauthorized`、`NoTrade` | 缺少或被拒的凭证、只读账户 |
| `RateLimit`、`TemporarilyBanned` | 降低请求频率 |
| `InsufficientFunds`、`InsufficientMargin`、`OrderRejected`、`OrderNotFound`、`PrecisionViolation` | 订单结果类 |
| `ClockSkew` | 场所拒绝了请求时间（未执行）；请校准本机时钟 |
| `SandboxNotSupport` | 没有对应的测试环境 |

下单前用 `PrecPrice` / `PrecAmount` 取整。场所原始字段在各结果的 `Info` 中（`Info.Get("key")`、`Info.Map()`、`Info.Raw()`）。

## 更多
* [docs/support.md](docs/support.md)：支持矩阵；`exchanges/<name>/`：各场所说明（品种、参数、限制）
* [docs/execution.md](docs/execution.md)：可选的实盘执行核验
* [docs/contribute.md](docs/contribute.md)：参与贡献；[docs/exg_roadmap.md](docs/exg_roadmap.md)：路线图

## 联系方式
邮箱：`anyongjin163@163.com`  
微信：`phiilo_null`
