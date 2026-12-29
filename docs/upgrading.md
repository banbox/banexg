# 升级指南

- [从 v1.0.5 升级](#从-v105-升级)
- [从 v1.0.4 升级](#从-v104-升级)
- [从 v1.0.3 升级](#从-v103-升级)
- [从 v1.0.2 升级](#从-v102-升级)
- [从 v1.0.1 升级](#从-v101-升级)
- 更早版本升级到 v1.0 系列：另读第 1–8 节（文中“上一发布版本”指 v1.0 之前的版本）。

## 从 v1.0.5 升级

需要调用方处理的破坏性变化：

1. `Currency.Precision` 的推断规则变化（不少于 8 位），已持久化的账本小数位要沿用。
2. 默认读取场所服务器时间；签名用场所时钟，时间类拒绝改为 `CodeClockSkew`。
3. 下单结果未知的情形扩大，并统一带 `OrderUnknown`。
4. K 线价格类型：没有对应序列时返回 `CodeNotSupport`，旧键 `price` 被拒绝。
5. 部分 K 线起点改为 UTC，已落库数据需要重新下载。
6. 资金费历史的 `since`/`limit` 语义统一。
7. 批量行情、批量资金费不再返回未加载市场的行。
8. Bybit 部分下单组合被拒绝或改变含义。
9. 引入 `banexgtest` 的测试进程不能再访问非回环地址。

### 币种精度（破坏性）

- `Currency.Precision` 一律为小数位数（`PrecMode=DecimalPlace`）：场所币种列表含该币种时取列表精度，否则取市场声明的最细步长；不少于 8 位（`MinCurrencyDecimals`），不多于 18 位。结果与市场加载顺序无关。
- 场所币种列表现在只覆盖它包含的币种，市场里出现而列表没有的币种仍在目录中（原来有列表时只保留列表内的币种）。
- Binance、Bybit 由充提接口得到的 `Currency.Precision` 与 `ChainNetwork.Precision` 现按小数位数解释。
- 由 `Currency.Precision` 派生并已持久化的值（如 `money_scale`）可能与现值不同。**已持久化的小数位继续有效，不要按新值改写或舍入**。调用方：
  1. 打开已有账本时，按结算币取账本里存的小数位（同一币种多个值取最大），用 `Currency.LedgerDecimals(stored)` 作为该币种下所有品种（含新增品种）的小数位；
  2. 没有账本记录时传 `-1`，取当前精度；
  3. 与配置中声明值、已存描述的一致性比较都在套用上述结果之后进行。

### 服务器时间（破坏性）

- 私有请求、签名、nonce（含 `Exchange.Nonce()`）与过期时间使用 `VenueMilliSeconds()`（本地时间加测得的偏移）；`MilliSeconds()` 仍是本地时间。
- 实例在第一个私有请求前向场所的公开时间接口发起测量（新增的出网请求；出网白名单需包含对应主机：Kraken 现货账户也读合约主机，Lighter 读 REST 域名根路径，对应新增的 host 键 `root`）。偏移每 10 分钟及被拒时重测，`ClockOffset()` 可读，`Options["TimeSync"]=false`（`banexg.OptTimeSync`）关闭。
- 实现 `ServerClockFetcher` 的场所：Binance、Aster、OKX、Bybit、KuCoin、HTX、MEXC、Deribit、GRVT、Backpack、Coinbase、Kraken、Gate、Bitget、BingX、Lighter、Paradex、edgeX、dYdX、Hyperliquid（未成文接口）。Crypto.com、Pacifica、Extended 没有时间接口。
- 时间类拒绝返回新错误码 `errs.CodeClockSkew`（原为各场所各自的错误码）；请求未被执行。只读请求在还有重试次数时重签一次，交易请求不重发。
- 测量取 3 次采样的中位数并按往返时间的一半补偿。以下结果不采信，继续用上一次可信偏移（从未测到则用本机时间）：报错或无法解析、不像时间的值（秒、零、2020 年以前或 2100 年以后）、时间倒退、采样彼此不一致、偏移超过 24 小时；偏移或其变化超过 30 秒须第二轮采样确认。
- 只有实例的第一次测量会被等待（上限 5 秒且不超过调用方的 context），之后都在后台进行。撤单、`reduceOnly`/`closePosition` 请求从不等待测量；自定义撤单路径可先调 `HurryClock()`。
- 需要确认偏移可信时调用 `SyncClock(ctx)`：没有可信偏移返回 `errs.CodeClockSkew` 及原因。普通请求不会因此失败。
- `FetchServerTime`：`ServerTimeBy` 读到不像毫秒时间的值返回 `CodeInvalidResponse`；HTX、KuCoin、MEXC 按市场类型读现货或合约接口；Kraken 改读合约接口（毫秒，原为现货的秒）。多数包 `MethodServerTime` 常量的字符串值有变化；HTX 的该常量不再注册到接口表，请调用 `FetchServerTime`。
- SDK 用本地时间打戳的订单簿置 `LocalStamp=true`。

### 下单结果未知（破坏性）

- `CreateOrder` 的请求一旦可能到达场所，无法证明被拒绝的失败（无应答、408/5xx、HTTP 成功但应答无法解析或缺订单号）一律返回 `CodeExecutionUnknown`，且 `Error.Data` 是 `*banexg.OrderUnknown{ClientOrderID}`（用 `banexg.UnknownOrderOf(err)` 读取）。订单可能已存在：不得当作新订单重下，先按 client order id 查询。场所明确拒绝仍是原错误码。调用方没有传 client order id 且适配器不生成时该字段为空。
- 撤单等其他交易请求的应答无法解析同样返回 `CodeExecutionUnknown`。
- 原来返回其他错误码、现为 `CodeExecutionUnknown` 的情形：Binance 下单应答缺订单号、OKX 下单应答为空或缺 `algoId`、IG 受理后确认失败、Tradovate 请求超时或网络错误。
- 仅校验的现货/杠杆下单（Binance `params.test`）场所应答为空即成功，返回的订单没有 ID。

### K 线价格类型（破坏性）

- 唯一参数名是 `params["priceType"]`（`banexg.ParamPriceType`），取值 `mark`、`index`、`premiumIndex`（别名 `premium`、`premium_index`）；空或 `last` 为成交 K 线。
- 加密货币场所没有对应序列时返回 `CodeNotSupport` 且不发请求，旧键 `price` 返回 `CodeParamInvalid`；成交 K 线不会冒充其他序列。价格类 K 线的 `Volume`/`Quote` 恒为 0。IG、OANDA、Saxo 的 `priceType` 仍是 `mid`/`bid`/`ask`（见各自 readme）；其余股票、期货与数据源适配器不读该参数，返回成交 K 线。
- 新增支持：BingX（mark）、MEXC、Paradex、GRVT、edgeX（mark、index）、Pacifica（mark）、HTX 合约（mark、index、premiumIndex，仅最新 2000 根）。

### 日线起点与被污染的价格序列（需要重新下载）

本库无法修复已落库的数据。下表中的旧数据应删除并重新下载；代码中用 `banexg.KlineRevisions(exgID)` 查询同一张表，`KlineRevision.Affects(market, timeframe, priceType)` 判断某条序列是否受影响，`banexg.MisalignedKline(timeframe, openMS)` 识别起点错位的成交 K 线。当前起点：不足一天的周期在 UTC 整倍数上，日及以上在 UTC 00:00。

| 场所 | 市场 | 周期 | 旧起点 → 新起点（UTC） | 生效版本 |
|---|---|---|---|---|
| bitget | 现货、合约 | 6h、12h | 04:00 起的网格 → 00:00 起 | v1.0.2 |
| bitget | 现货、合约 | 1d、3d、1w、1M | 前一日 16:00 → 00:00 | v1.0.2 |
| htx | 现货、合约 | 1d、1w（仅现货）、1M | 前一日 16:00 → 00:00 | v1.0.6 |
| deribit | 全部 | 3h、6h | 02:00 起的网格 → 00:00 起 | v1.0.6 |
| deribit | 全部 | 12h、1d | 08:00 起的网格 → 00:00 起 | v1.0.6 |
| bingx | 现货 | 1M（5 天以前的） | 上月末 16:00 → 当月 1 日 00:00 | v1.0.6（此前的发布版本读不到这段历史） |

价格序列：直到 v1.0.5，bingx、coinbase、cryptocom、deribit、dydx、edgex、grvt、htx、hyperliquid、kucoin、lighter、mexc、pacifica、paradex 忽略 `priceType`，`mark`/`index`/`premiumIndex` 请求返回的是成交 K 线，存下的这些序列应整段删除。另外，用旧键 `price`（而不是 `banexg.ParamPriceType`）请求的调用方在**所有场所**拿到的都是成交 K 线。

### K 线回补

- 场所只保留有限历史时，早于保留期的 `since` 返回保留范围内最早的数据而不是报错（回补不中断），调用方按首条时间判断缺口：Kraken 现货 720 根、HTX 现货 2000 根（合约 mark/index/premiumIndex K 线同样仅最新 2000 根）、Hyperliquid 5000 根、Gate 10000 根 K 线与 180 天资金费、OKX/Bitget 资金费约 3 个月。
- BingX 带 `since` 时从 `since` 起向后分页（未给 `limit` 时 500 根）；现货早于 5 天的部分读历史接口，其中大于 4h 的周期由 4h 合成。
- Deribit 3h 及以上周期由 1h 合成，请求数相应增加。
- Bitget 单次请求不超过 90 天的跨度；HTX 分页边界修正且遵守 `until`；Hyperliquid 第一根不早于 `since`。

### 资金费历史（破坏性）

- 结果按时间升序。`since>0`：从第一条 `>= since` 的记录开始；`limit<=0` 取到 `until`（缺省当前）的全部记录，`limit>0` 取最早的 `limit` 条。`since<=0`：最新的 `limit` 条（缺省一般为 100）。
- 行为因此改变的场所包括 binance、bingx、cryptocom、deribit、dydx、edgex、extended、grvt、htx、hyperliquid、kucoin、lighter、pacifica：例如 Extended、KuCoin 带 `since` 和 `limit` 时原来返回最新的部分。只传很早的 `since` 而不传 `limit` 会产生多次请求；按页向后读的场所超过 2000 次请求仍未读到 `since` 时返回 `CodeRunTime`（edgeX 原来静默截断）。
- Paradex 历史仍是 v1.0.2 起的小时结算，本版未变。

### 批量行情与批量资金费（破坏性）

- Binance、Bitget、Bybit、KuCoin、OKX（永续）的 `FetchFundingRates` 与 Bybit、HTX、OKX 的 `FetchTickers` 丢弃没有对应已加载市场的行（退市、预上市、其他类型）。新增 `banexg.FilterByMarketType`。
- Binance `FetchTickers` 现按传入的 `symbols` 过滤。
- Bybit 期权 `FetchTickers` 不传 `symbols` 时覆盖所有有期权市场的基础币；`FetchGreeks` 须传 `symbols`、`baseCoin` 或 `symbol`，否则 `CodeParamRequired`。
- Crypto.com `FetchFundingRates` 并发读取，出错时同时返回已读到的部分与错误。Deribit 改为每个结算币一次请求。

### 订单簿与行情时间

- Binance、Deribit、KuCoin 只提供固定深度，现按请求的 `limit` 裁剪返回（新增 `OrderBook.Trim`）。
- edgeX REST 订单簿 `TimeStamp` 用应答里的场所时间；Extended、Lighter 标记 `LocalStamp`。
- `Ticker.TimeStamp` 优先取场所给出的时间（Bybit 为应答 `time`，HTX 现货列表为外层 `ts`，KuCoin 合约为 `allTickers` 的 `ts`）。场所在行情应答里不给时间时，取读取时的本地时间，此时“时间戳的年龄”只表示应答的年龄，不代表最后成交的年龄：Gate、Backpack、Coinbase、Kraken 现货、Binance 现货 `bookTicker`、Hyperliquid、Lighter、dYdX（未取到最新成交时）、Extended、IG、KIS；Alpaca、Massive、Webull、Tiger、Zerodha、BingX 仅在应答缺字段时回退本地时间。

### 下单与推送

- Binance/Aster 期权订单走 eapi，只接受 `limit`；`sor`、`marginMode`、非 `BOTH` 的 `positionSide`、`workingType`、`callbackRate`、`goodTillDate`、`activationPrice`、`closePosition` 返回 `CodeNotSupport`。期权订单应答按 eapi 文档解析（数值为字符串或数字，撤单应答用 `createDate`）。
- Bybit 合约的平仓单（`reduceOnly`，或双向持仓下卖 `long`/买 `short`）带单个 `stopLossPrice`/`takeProfitPrice` 时成为条件单本身，两者同时给出拒绝；非平仓单上的价格仍是附带的止盈止损。现货不支持 `reduceOnly`。
- Bybit 现货（含杠杆现货）市价单不支持附带止盈止损（官方只文档化限价单）：带 `takeProfitPrice`/`stopLossPrice` 或原生 `takeProfit`/`stopLoss`/`tpOrderType`/`slOrderType`/`tpLimitPrice`/`slLimitPrice` 时返回 `CodeNotSupport`，不发请求。改用限价单附带，或另下条件单。
- Bybit 期权不支持条件单（stop/take_profit 类型与 `triggerPrice` 返回 `CodeNotSupport`），没有 K 线推送；成交推送只含已订阅的合约，退订一个合约不影响同基础币的其他合约。
- Bybit 单向持仓账户收到带 `positionSide` 的平仓单时，以 `positionIdx=0` 加 `reduceOnly` 重发。
- 错误码：Binance `-2008` 与 Aster “no agent found” 为 `CodeAccKeyError`；GRVT 登录失败按 HTTP 状态区分限频、超时、服务端错误与密钥错误。

### 账户凭证与新增接口

- Hyperliquid `VaultAddress`、Pacifica `ApiConfigKey` 现可按账户条目设置（其次顶层选项），edgeX `SignerKey` 行为不变；`AccountOpt(accID, key)` 为通用读取方式。
- `ParamDoc` 新增 `Required`（私有接口必填）与 `Markets`（限定市场类型），已标记 edgeX `SignerKey`、Lighter `ApiKeyIndex`、Kraken 合约密钥；Hyperliquid、Pacifica 的 `CredKeys` 增加可选的 `ApiKey`。
- 其他新增：`banexg.FundingBackward`/`TrimFunding`/`FundingWant`、`PopPriceType`、`ClearVolume`、`MergeKlines`、`OrderSend`、`SetProxyFunc`、`(*Exchange).HasWsChanRef`/`WsChanRefKeys`、`banexg.DefaultTimeSync`。

### 其他

- `utils.WriteCacheFile` 在用户缓存目录不存在时创建它（权限 0700），新建的系统账户不再写缓存失败。
- `utils.TFToSecSafe` 不再缓存调用方传入字符串的底层内存（复用缓冲区时会查到别的周期）。
- **测试（破坏性）**：引入 `banexgtest` 的测试进程默认关闭时间同步，任何指向非回环地址的请求或域名解析都会使进程崩溃；需要访问场所时设 `BANEXG_LIVE=1`（或 `OKX_LIVE=1`）。

### 验证范围

- 默认 `go test ./...` 用本地桩离线验证，不访问场所。
- 仅用公开只读接口对真实场所检查过：上列时间接口的偏移测量、各加密场所的日线与 mark/index K 线、Bitget/HTX/Deribit/BingX 的 K 线起点、资金费历史的 `since`/`limit` 语义。
- **未用真实账户验证**：任何私有接口、下单与撤单、用场所时钟签名、时间类拒绝码、WebSocket 私有推送。

## 从 v1.0.4 升级

### Binance Vision 归档下载超时

单次尝试连续 30 秒收不到响应头或数据即中止，换另一个下载地址重试（原来只能等单次总超时）；单次总超时由 2 分钟放宽到 10 分钟，慢速链路上的大文件不再被截断。仍最多尝试 6 次，全部停滞时返回 `CodeTimeout`（约 3.5 分钟，原来约 12.5 分钟）；传入的 `ctx` 取消后立即返回。公开接口不变。

## 从 v1.0.3 升级

### 账户余额：Total 一律是权益，UPol 一律是其中的浮盈亏

`Asset.Total` 含未实现盈亏，`Asset.UPol` 是 `Total` 里已含的那部分（场所不报告时为 0），账户现金是 `Total - UPol`，`Free + Used = Total` 不变。以下场所此前不符合，数值有变化（离线单测验证，未用真实账户）：

| 场所 | 旧 | 新 |
|---|---|---|
| bingx 永续（REST） | `Total` 是钱包余额（不含 `UPol`），`Used` 为占用加冻结保证金 | `Total` = `equity`，`Used` = `Total - Free` |
| extended | `Total` 是钱包余额，`Used` 为初始保证金 | `Total` = `equity`，`Used` = `Total - Free` |
| paradex | 结算币 `Total` 是代币余额，`Used` 为初始保证金 | `Total` = `account_value`，`Used` = `Total - Free` |
| saxo | `Total` 是 `CashBalance` | `Total` = `TotalValue - NonMarginPositionsValue`（全额买入的持仓仍按持仓计） |
| okx（REST 与推送） | 不填 `UPol` | `UPol` = `upl` |

未覆盖（余额推送只带钱包余额或场所不给逐币浮盈亏，`UPol` 为 0 且 `Total` 可能不含浮盈亏）：bingx 合约的 `WatchBalance` 推送、kraken 合约（flex 账户）、lighter。

## 从 v1.0.2 升级

### 期权口径（破坏性）

所有场所的加密期权（含币本位）统一为：数量是**基础币数量**，价格是**每 1 基础币的权利金**，`Cost = Filled × Average`。调用方不需要乘任何乘数（与 U 本位合约同一条规则，与 `Market.Inverse` 无关）。`Market.ContractSize` 只是场所一张对应的基础币数量。

| 场所 | 旧 | 新 |
|---|---|---|
| binance | 数量为张、价格为每张权利金（DOGE 一张 1000、XRP 100，其余 1） | 数量 × unit、价格 ÷ unit：下单、订单、盘口、K 线、ticker、逐笔、标记价、精度与限额 |
| okx | 数量为张，`ContractSize` 忽略 `ctMult`（恒为 1，实际一张 0.01 BTC 等） | `ContractSize = ctVal × ctMult`，数量换算为币（BTC-USD 币本位族同样换算） |
| bybit、deribit | 已是基础币 | 不变 |

- `banexg.SizeMul`、`FillCost`、`FillTracker` 不再把 `Inverse` 的期权当反向合约（deribit、okx 币本位期权）。
- binance 期权此前下单发往 U 本位合约端点、客户端订单号参数名错误、订单响应无法解析，现已修复；`WatchTrades` 原先订到无数据的路由且推送进错通道，`WatchMarkPrices` 原先订不到数据，现改按标的订阅（须传 symbols）。下单与订单解析未用真实账户验证。
- bybit 期权 ticker 的 `QuoteVolume`、deribit 币本位期权 ticker 的 `QuoteVolume` 现为 0（场所只给标的名义价值 / USD 额，不是权利金成交额）。
- okx 币本位期权 ticker 的 `QuoteVolume` 原为张数，现为币数 × 最新价。
- **需重下**：binance unit≠1 期权（DOGE、XRP）的 K 线（价格与成交量都变）；okx 期权 K 线不受影响（原本就按币）。

### pacifica、extended 成交量（破坏性）

两家的 K 线与 24 小时成交量把每笔成交按买卖双方各计一次，恰为公开逐笔之和的 2 倍；现在除以 2，与逐笔及其他场所一致。影响 `FetchOHLCV`、K 线推送（pacifica，含 `TradeNum`）与 ticker 的 `BaseVolume/QuoteVolume`。已落库的这两家 K 线成交量是旧值的 2 倍，需重新下载。

其余此前未核对的场所（okx、bitget、bingx、hyperliquid、kraken、aster、backpack、lighter、dydx、paradex、grvt、edgex）成交量与逐笔一致。

### Binance 合约下单返回值

- U 本位下单响应即使带 `newOrderRespType=RESULT`，已成交订单也只有 `executedQty`，没有 `avgPrice`/`cumQuote`，此前 `CreateOrder` 返回的市价单 `Average`、`Cost` 为 0。现在合约（U 本位、币本位）的 `CreateOrder`/`EditOrder`/`CancelOrder` 返回值有成交量而缺均价时，多一次订单查询补齐；查询失败不影响下单结果，此时两项仍为 0，可再 `FetchOrder`。手续费仍需 `FetchOrder` + `ParamCompleteOrder`。

### 账户余额的 Used

余额统一为 `Free + Used = Total`（口径见 [exg_workflow.md](exg_workflow.md)“字段语义口径”第 10 条），`Total` 与 `Free` 多数场所不变：

| 场所 | 变化 |
|---|---|
| binance（及 aster）U 本位、币本位 | `Used` 原为维持保证金，现为 `Total - Free`（即持仓与挂单的初始保证金）；新增填充 `Equity`、`Margin`（初始保证金）、`MarginFree`。`ParamSettledCash` 下 `Free` 不超过钱包余额。联合保证金模式 `Free` 可大于 `Total`，此时 `Used` 为初始保证金 |
| okx | `Used` 原为 `frozenBal`，现为 `Total - Free`；推送中 `availBal` 为 0 时 `Free` 现为 0（原误取 `cashBal`） |
| bybit | `Free` 在浮亏时按权益扣减；`Used` 为 `Total - Free`（含未计入 `Free` 的浮盈） |
| bitget、gate、kucoin、mexc 合约 | `Used` 改为 `Total - Free`（bitget 原来缺持仓保证金） |

binance 私有推送的余额也满足同一恒等式（原来合约只把钱包余额写进 `Free`、现货只改 `Free`，`Total/Used` 与 `Balances.Free/Used/Total` 三个 map 停在旧值）：合约账户更新只带钱包余额，现在收到后读一次 REST 快照再推送（进行中的读取合并后续事件；读取失败时推送按钱包变化推算的估计值；回放模式只推估计值）。场所不推送挂单占用的变化。每次推送是新对象，不再改写已推出的对象。

需要维持保证金的调用方读 `Position.MaintMargin` 或 `Info`。账户的现金部分（不含浮盈亏）是 `Total - UPol`，不要在 `Free + Used` 上再加 `UPol`。

### 手续费币种

`Fee` 只有一个币种，不同币种的金额不相加。新增 `banexg.SumFees`：同币种求和；混合币种时 `Currency` 为空、`Cost` 为 0，逐笔读 `Order.Trades[i].Fee`；`QuoteCost` 在任一收费成交无法换算时为 0。`MergeMyTrades` 改用它（原来把不同币种相加、记为最后一个币种）。

- binance `FetchOrder` + `ParamCompleteOrder`：手续费币种不是结算币（BNB 抵扣）时原来返回 `CodeInvalidData`，现在按成交的 `commissionAsset` 返回。
- binance 现货下单返回的 `Fee`：多币种成交不再相加；BNB 等第三种币的 `QuoteCost` 现为 0（原来、以及 ws 成交推送原来，都误填了 BNB 数量）。

### binance 新建算法单的查询

场所在接受算法单后数秒内（实测最长 3.7 秒）查询返回“订单不存在”（最终一致性）。同一实例创建后 10 秒内的这类应答，`FetchOrder` 现返回 `CodeExecutionUnknown`（原为 `CodeOrderNotFound`，易被当成未下单）；稍后再查即可，适配器不在内部等待重试。其他实例或进程查询仍得到 `CodeOrderNotFound`。

### binance 期权不支持的调用

期权品种在目录里也标记为 `Linear`，以下调用原来发往 U 本位端点（或返回现货余额），现返回明确错误：`SetLeverage`、`SetMarginMode`（`CodeNotSupport`），`FetchFundingRate`（`CodeUnsupportMarket`），期权市场的 `FetchBalance`（`CodeNotSupport`，期权账户未实现）。期权 `postOnly` 下单现在同时发送 `postOnly=true` 与 `timeInForce=GTX`，订单按任一项识别为 post only。未用真实账户验证。

### 合约订单手续费

- deribit：订单对象没有手续费字段（buy/sell 结果里的即时成交除外）。`FetchOrder` 现支持 `ParamCompleteOrder`，读 `get_user_trades_by_order`（24 小时前的读历史记录）填 `Order.Fee` 与 `Trades`。未用真实账户验证。
- gate：REST 合约订单行只有费率，没有金额。`FetchOrder` 现支持 `ParamCompleteOrder`：多一次私有请求读该订单成交，填 `Order.Fee` 与 `Trades`；成交与已成交量对不上时报错（稍后重查）。`futures.orders` 推送（及行内带 `fee` 时）填 `Order.Fee`，`WatchMyTrades` 按增量给出手续费。未用真实账户验证。

## 从 v1.0.1 升级

### 成交量单位（破坏性）

口径见 [exg_workflow.md](exg_workflow.md)“字段语义口径”第 1 条：`Kline.Volume/BuyVolume`、`Ticker.BaseVolume` 为基础币数量（反向合约也是币数，不是张数），`Quote`、`Ticker.QuoteVolume` 为计价币成交额。订单、成交与盘口数量不变。

### 需重新下载的历史数据

已落库的数据不会自动改正，需删除后重新下载。“旧值”指 v1.0.1 返回的值。

| 场所 / 数据 | 旧值 | 受影响路径 |
|---|---|---|
| binance 币本位 K 线 | `Quote` = 币数 | Vision 归档下载（`FetchOHLCVArchive`）；REST 下载的正确 |
| binance 币本位 K 线 | `Volume` = 张数；`Quote`、`BuyVolume`、`TradeNum` = 0 | 实时 K 线 |
| binance 现货、U 本位 K 线 | `Quote`、`BuyVolume`、`TradeNum` = 0 | 实时 K 线 |
| bybit、mexc 反向 K 线 | `Volume` 与 `Quote` 对调（张数 / 币数） | REST、实时 K 线 |
| htx 反向 K 线 | `Volume` = 张数 | REST、实时 K 线 |
| gate 反向 K 线 | `Volume` = 张数（现为估算的币数） | REST、实时 K 线 |
| gate 合约 K 线（正向与反向） | `Quote` = 0 | 实时 K 线 |
| kucoin 反向 K 线 | `Volume` = 张数（现为估算的币数）；`Quote` = 0（REST）或张数（实时） | REST、实时 K 线 |
| bitget 6h、12h、1d、3d、1w、1M K 线（现货与合约） | 按 UTC+8 切分（现按 UTC） | REST |
| cryptocom K 线 | 带 `since` 的请求在其后超过一页（`min(300, limit)` 根）时只返回靠后的数据，可能有缺口 | REST 向后翻页 |
| paradex 资金费历史 | 每几秒一条的 8 小时费率采样（现为每小时结算费率） | `FetchFundingRateHistory` |
| backpack 资金费历史 | 含尚未结束周期的预估值 | `FetchFundingRateHistory` |

ticker 同样改正：binance 币本位原来 `QuoteVolume` = 0；bybit、mexc 反向原来 `BaseVolume` 与 `QuoteVolume` 对调；htx 反向原来 `BaseVolume` 为面值成交额、`QuoteVolume` 再乘了一次面值。

### 资金费

- paradex `FetchFundingRateHistory` 改为**每小时结算**：`Timestamp` 是整点，`FundingRate` 是该小时实付费率（`Info.fundingIntervalHours` = 1），区间内求和即持仓实际支付。每条结算需一次请求；不带 `since` 默认最近 100 条，带 `since` 而 `limit <= 0` 则一直读到当前。`FetchFundingRate` 仍返回 8 小时费率。
- backpack 不再返回进行中的周期。lighter 在所请求区间尚无结算时返回空列表而不是报错。
- binance 币本位 `FetchFundingRate` 修复解码失败。

### 资金流水（`FetchIncomeHistory`）分页

统一约定（见 `IncomeFetcher`）：结果按时间**升序**；`since > 0` 返回自 `since`（含）起最早的 `limit` 条，用末条时间继续向后翻页（同一毫秒的行会重复，按 `TranID`/`TradeID` 去重）；`since <= 0` 返回最新的 `limit` 条。

| 场所 | 旧行为 |
|---|---|
| okx、bitget | 降序（新到旧），带 `since` 时返回区间内最新的 `limit` 条 |
| bybit | 降序；只带 `since` 时只覆盖其后 24 小时 |
| hyperliquid | 升序但返回最新的 `limit` 条，且每类只读一页 |

带 `since` 时，okx、bitget 需读完整个区间，bybit 按 7 天窗口逐段读到 `until` 或当前，请求数随跨度增加。binance 新增支持 `ParamUntil`。

### 币本位订单与手续费（binance）

`ParamCompleteOrder` 现支持币本位永续（原返回 `CodeNotSupport`）：手续费来自逐笔成交，币种为保证金币，`Fee.QuoteCost` = 手续费 × 成交价，`Cost` 为合约面值。普通订单查询仍不含手续费；`VerifyExecution` 仍只支持 U 本位。未用真实账户验证。

### K 线

- paradex 新增 `4h`、`1d`（由 1h 按 UTC 聚合）。场所省略的无成交周期，在结束 1 秒后以前收盘价补为零成交量的平线，序列连续。
- cryptocom 带 `since` 时从 `since` 起连续返回。
- gate 早于 10000 根历史上限、bingx 现货 1m 早于 7 天保留期的部分按历史起点处理：截断或返回空列表，不再报错。
- hyperliquid、lighter、pacifica 在小 `limit` 遇到长段无数据时放宽请求窗口，请求数大幅减少。
- binance 期权 K 线原先解码失败，现可用。

### 市场与币种元数据

- okx 衍生品的 `Market.Base/Quote/Settle` 原为空，现按统一 symbol 填充。
- 从市场推断币种时（场所不提供币种列表），结算币与 base/quote 不同也会列出；精度取各市场中最细的步长，不再受市场遍历顺序影响。
- grvt `Market.Created` 恒为 0（未知）：原值是合约创建时间，早于它仍有 K 线。

### 时间

- `FetchServerTime`（`ServerClockFetcher`）：除 binance 外，新增 backpack、bingx、bitget、bybit、coinbase、deribit、dydx、gate、htx、hyperliquid、kraken、kucoin、mexc、okx、paradex。
- 用本地时钟打时间戳的订单簿现标记 `OrderBook.LocalStamp`：dydx、edgex，以及 bybit、coinbase、kraken 在场所未给时间时。edgex REST 订单簿的 `TimeStamp` 原为 0。

### Go API

新增 `banexg.PageIncomes`、`AggKlines`、`EstBaseVolume`、`(*Exchange).RequestServerTime`；删除 `binance.BnbOptionKline`。

## 1. 包路径与构造

| 旧 | 新 |
|---|---|
| `github.com/banbox/banexg/{binance,okx,bybit,bitget,gate,hyperliquid,china}` | `github.com/banbox/banexg/exchanges/{name}` |
| 包内 `NewExchange(opts)` | `New(opts)`（返回具体类型） |
| `bex.New` 返回 `BanExchange` | 返回 `banexg.Venue`；用 `bex.NewAs[banexg.TradingVenue](name, opts)`、`banexg.As[T](v)` 或类型断言 |
| `banexg.BanExchange` 全接口 | 删除；按需断言叶子能力（`OrderTrader`、`PositionFetcher`、`FundingFetcher`、`LeverageManager` ...）或 `SpotExchange` 组合 |
| `Venue.GetExg()` | 从 `Venue` 删除（`*Exchange` 基类仍有此方法，仅供适配器与本模块使用）；市场与币种目录用 `Venue.AllMarkets()`、`Venue.CurrencyByCode(code)` |
| banbot 内的 `AccountDownloadCapability`、`ArchiveURLCapability`、`MarketHistoryProvider`/`MarketVersion` | 迁入 `intf.go`，属于 banexg 的可选能力 |
| `bex.WrapNew` | 删除；查询用 `bex.Supports[T](name)`、`bex.Find[T](assets...)` |
| `banexg/adapter` 目录（只有测试） | 删除 |

## 2. 接口与方法

适配器只实现真正支持的方法，不再有返回“不支持”的桩。`HasApi` 由已实现的方法推导。

| 旧 | 新 |
|---|---|
| `FetchTickerPrice` | 删除，用 `FetchTicker(s)` 或 `banexg.LastPrices` |
| `BanExchange.FetchLastPrices` | 可选接口 `LastPriceFetcher`；通用调用 `banexg.LastPrices(v, symbols, params)` |
| `FetchAccountAccess` 在 `BalanceFetcher` 中 | 独立可选接口 `AccountAccessFetcher` |
| `InitLeverageBrackets`（接口方法） | 不在接口中，用 `LoadLeverageBrackets` |
| `GetMarketById`、`SafeMarket` | `MarketByID(id, marketType)`（`""` 表示当前类型，找不到再取任意类型） |
| `SafeSymbol` | `SymbolByID(id, marketType)` |
| `GetMarketIDByArgs` | `GetMarketID(symbol)` / `LoadArgsMarket`；`GetMarket` 现在会自动加载市场 |
| `GetTimeFrame(tf)` | `TimeFrame(tf)`，不支持的周期返回 `CodeInvalidTimeFrame` |
| `GetPriceOnePip` | `PriceOnePip` |
| `UpdateSubs` | `WsClient.AddSubs` / `DropSubs` / `Subscribe` |
| `Market.DayTimes`、`NightTimes`、`GetTradeTimes()` | `Market.Sessions` + `Market.TimeZone`，`SessionsOn(date)` |
| `Info map[string]interface{}` | `*banexg.Info`：`Map()`、`Get(k)`、`Decode(&v)`、`Raw()` |
| `Market.Limits` 等指针 | 值类型，零值表示无限制 |
| `ClientOrderIDCapability`、`BuildLegacyClientOrderID` | `ClientOrderCapability`、`BuildClientOrderID` |
| `ExgInfo` 中的市场数据、`Exchange` 的 ws/回放字段 | 内嵌结构 `MarketStore`、`WsHub`；回放判断用 `IsReplay()` |

## 3. 订单类型与下单参数

订单类型只有 `market`、`limit`、`stop_market`、`stop_limit`、`take_profit_market`、`take_profit_limit`、`trailing_stop_market`。

| 删除 | 改用 |
|---|---|
| `limit_maker` | `limit` + `ParamPostOnly` |
| `stop`、`stop_loss`、`stop_loss_limit` | `stop_market` / `stop_limit` |
| `take_profit` | `take_profit_market` / `take_profit_limit` |

| 旧参数 | 新参数 |
|---|---|
| `trailingDelta`（`ParamTrailingDelta`） | `trailingDistance`（价差）或 `callbackRate`（百分比，1=1%）。binance 现货/杠杆的触发单仍接受原生 `trailingDelta` |
| `workingType`（`ParamWorkingType`） | `triggerBy`：`last/mark/index/bid/ask/mid` |
| `selfTradePreventionMode` | `selfTradePrevention`（值仍为场所原生值） |
| K 线 `params["price"]` | `priceType`：`mark/index/premiumIndex/mid/bid/ask/last` |
| 各场所自定义的滑点、到期时间、时段键 | `slippage`（比例，0.01=1%）、`goodTillDate`（UTC 毫秒）、`session`（`""/ext/night/all`） |
| ws `ParamChanCap(s)`、`ParamReadLimit`、`ParamHandshakeTimeout`、`ParamWsURL` | 同名 `Opt*` 常量 |
| `banexg` 中的单场所常量（`ParamSor`、`ParamTest`、`ParamPriceMatch`、`ParamPriceProtect`、`OptWsTimeout`、`OptPositionMethod`、`ParamBanAmend`、`ParamAutoClip` 等） | 移到 `binance`、`okx`、`bybit` 包 |
| `RateLimit` 选项 | `OptMinIntervalMs` |

## 4. 各场所改名

凭证新增 `Credential.Token`（`OptToken`，访问令牌）。`Password` 只表示密码/passphrase，`UID` 只表示交易账户/子账户 ID。
令牌回调统一为 `banexg.OptOnToken`：`banexg.FuncOnToken(account string, t banexg.Token)`。

| 场所 | 旧 | 新 |
|---|---|---|
| binance | `trailingDelta`（合约与普通单） | `callbackRate` |
| okx | `workingType`、`trailingDelta`、`selfTradePreventionMode` | `triggerBy`、`trailingDistance`、`selfTradePrevention` |
| bybit | `trailingDelta`、`selfTradePreventionMode`；翻页 `after` | `trailingDistance`、`selfTradePrevention`；`cursor` |
| gate | `workingType`、`acctType` | `triggerBy`、`accountType` |

下列场所在上一发布版本中尚未包含，仅影响用过重构前开发分支的代码。

| 场所 | 旧 | 新 |
|---|---|---|
| bingx | `workingType` | `triggerBy` |
| coinbase | `endTime` | `goodTillDate` |
| ctrader | `Password`=访问令牌；`OnTokenRefresh` | `Token`；`OnToken` |
| databento | 选项 `Dataset`、参数 `dataset`、`RateLimit` | `Feed`、`feed`、`MinIntervalMs` |
| dydx | `UID`=地址；选项 `Subaccount`；`goodTilSeconds` | `ApiKey`=地址；`UID`=子账户号；`goodTillDate` |
| edgex | `expireTime` | `goodTillDate` |
| eodhd | `RateLimit` | `MinIntervalMs` |
| extended | `expiryEpochMillis`、`selfTradeProtectionLevel`、`triggerPriceType` | `goodTillDate`、`selfTradePrevention`、`triggerBy` |
| htx | `operator`、`lever_rate` | `triggerDirection`（`up/down`）、`leverage` |
| ig | `UID`=用户名；选项 `AccountId` | 凭证项/选项 `Username`；`UID`=账户 ID |
| ig | `stopDistance`、`limitDistance`、`trailingStop`、`trailingStopIncrement`、`price` | `stopLossDistance`、`takeProfitDistance`、`trailing`、`trailingStep`、`priceType` |
| kis | `Password`=HTS ID；选项 `MasterURL` | `HtsId`；`Hosts` 的 `master` 键 |
| kraken | `triggerSignal` | `triggerBy` |
| lighter | `ApiKey` 必填；`UID`=API key 槽位；`orderExpiry` | `UID`=账户索引（或 `ApiKey`=L1 地址）；槽位用 `ApiKeyIndex`；`goodTillDate` |
| longbridge | `Password`=访问令牌；`OnToken(acc, TokenInfo)`；`remark` | `Token`；`FuncOnToken`；`comment` |
| massive | `RateLimit` | `MinIntervalMs`；另支持 `Assets` |
| oanda、saxo | K 线 `price` | `priceType` |
| pacifica | `slippagePercent`（百分数）、`triggerPriceType`、`orderExpiry` | `slippage`（**比例**）、`triggerBy`、`goodTillDate` |
| paradex | `stp` | `selfTradePrevention` |
| saxo | `ApiKey`=访问令牌、`Password`=刷新令牌、`AppKey` | `Token`、`RefreshToken`、`ApiKey`=应用 key |
| saxo | 选项 `AccountKey`、`AssetTypes`；`OnToken(access, refresh, exp)` | `UID`、`Assets`（`forex/stock`）；`FuncOnToken` |
| tiger | `Password`=令牌；选项 `Markets`、`ServerUrl`；`tradeSession` | `Token`；`Exchanges`（MIC）、`Hosts` 的 `api` 键；`session` |
| tradovate | `UID`=cid；选项 `TradingAccount`；`text` | `Cid`；`UID`=交易账户；`comment` |
| webull | `Password`=令牌；`Categories`；`trading_sessions` | `Token`；`Assets` / `Exchanges`；`session` |
| zerodha | `Password`=访问令牌 | `Token` |

## 5. 错误码

| 删除 | 改用 |
|---|---|
| `CodeApiNotSupport`、`CodeNotImplement` | `CodeNotSupport` |
| `CodeMissingApiKey` | `CodeCredsRequired` |
| `CodeNoMarketForPair` | `CodeSymbolInvalid` |
| `CodeSandboxApiNotSupport` | `CodeSandboxNotSupport` |
| `Error.BizCode` | 删除，只按 `Code` 判断 |

错误码是 `iota` 数值，删改后**数值已变化**，不要持久化或硬编码数字。

## 6. 行为变化

### 下单安全

- 交易请求在网络错误、超时、408、5xx 后**不再重发**，返回 `CodeExecutionUnknown`；调用方须先按订单号/clientOrderId 对账。交易请求默认重试 0 次，读请求 1 次。
- **结果未知（下单）**：`CreateOrder` 的请求一旦可能到达场所，无法证明被拒绝的失败（无应答、408/5xx、HTTP 成功但应答无法解析或缺订单号）一律返回 `CodeExecutionUnknown`，且 `Error.Data` 是 `*banexg.OrderUnknown{ClientOrderID}`（用 `banexg.UnknownOrderOf(err)` 读取）。订单可能已存在：不得当作新订单重下，先按 client order id 查询。场所明确拒绝仍是原错误码。撤单等交易请求的应答无法解析同样返回 `CodeExecutionUnknown`。仅校验的现货/杠杆下单（`params.test`）场所应答为空即成功，返回的订单没有 ID。
- `NoTrade` 账户的交易操作返回 `CodeNoTrade`；`NoTrade`、账户选择等取值类型错误直接报错，不再回落到默认账户。
- 下单参数校验更严：类型错误或非法值 `CodeParamInvalid`，场所不支持的选项或订单类型 `CodeNotSupport`，不再静默忽略；多个场所对改名键返回 `CodeParamInvalid` 并给出新键名（不是所有旧键都有此提示，请按上表全量替换）。
- `take_profit_*` 一律是止盈触发，`stop_*` 一律是止损触发；与它们一起传的 `triggerPrice` 按类型解释。触发价不会被静默丢弃。
- `*_market` 忽略传入的价格；`limit` / `*_limit` 缺价格报错。`postOnly` 与 `IOC`/`FOK` 冲突。
- binance 合约 `postOnly` 发 `GTX`。okx 显式传 `stopLossPrice` 为条件单，传 `triggerPrice` 为计划委托。ctrader/oanda 的 `stop_market` + `positionId` 表示给持仓设止损。

### 数据口径

- 数字货币的订单、成交与盘口数量一律为基础资产单位（反向合约为张数；手/股计价品种为场所单位）；K 线与 ticker 成交量见“成交量单位”。okx 线性合约与期权的数量精度和最小量随之换算。
- `Order.Cost = Filled × Average`（不含合约乘数）；反向合约为计价币面值 `Filled × ContractSize`。
- `Fee.Cost` 正数为支付，负数为返佣。
- 单向持仓的 `PositionSide` 统一为 `both`。
- `Ticker.Percentage` 为百分数，基准是前收盘价；时间戳一律 UTC 毫秒。

### 其他

- 参数取值不再 panic：数字、数字字符串、`"true"` 会自动转换，无法转换的记日志后用默认值（下单选项则报错）。
- 未知 API、缺凭证返回错误，不再 `log.Panic`。
- 未指定 `timeInForce` 时，股票/ETF/期货默认 `DAY`。
- 单次 HTTP 请求默认 60 秒超时（`OptHttpTimeout`）。
- 市场缓存按环境、费率、目录选项和市场类型分开；缓存的 `*Market` 在实例间共享，按只读使用。
- dydx、edgex、extended、grvt、paradex 默认 `MarketType=linear`。htx、mexc 无沙盒，`Env=test` 直接报错；longbridge 也拒绝 `Env=test`（改用模拟账户的凭证）。

## 7. 多市场元数据（新增，不破坏旧字段）

新增类型与字段的完整口径见 [exg_workflow.md](exg_workflow.md)“字段语义口径”第 12–17 条。零值一律表示“未知”。

| 新增 | 说明 |
|---|---|
| `Market.Rules`（`*TradeRules`） | T+N、可否做空、涨跌停及幅度、零股、买入最小量与递增量、今/昨仓平仓方式、资金交收周期、交割方式、印花税/过户费豁免 |
| `Market.FeeSpec`（`*FeeSpec`）、`Market.MakerTaker()` | 结构化费用；`RatesKnown` 区分 `Maker/Taker` 的“零”与“未知” |
| `Market.MarginSpec`（`*MarginSpec`） | 多空初始/维持保证金率、每张保证金金额 |
| `Market.Product`、`Market.Calendar`、`StockSpec.Board` | 品种根（交易所写法）、跟随的交易所日历（MIC）、上市板块 |
| `banexg.ExchangeMIC`、`Market.ListingMIC()`、`Market.CalendarMIC()` | 交易所代码统一为 ISO 10383 MIC（`ExgReal` 本身也已全部是 MIC，见第 8 节） |
| `banexg.ExchangeRules`、`ApplyExchangeRules`、`CNBoardOf` | 交易所公开规则表，加载市场时自动合并 |
| `CalendarSpanProvider`、`CalendarSpan`、`NormCalendar`、`CheckCalendar`、`ExpandSessions`、`DateSpanOf` | 日历约定与工具 |
| `PriceLimitFetcher`、`PriceLimit` | 每日涨跌停价历史（tushare） |
| `ConstituentFetcher`、`GroupInfo`、`Constituents`（`GroupMember`/`GroupSnapshot`）、`GroupID`/`SplitGroupID` | 成分随时间变化的分组：指数成分（`index:`，快照）、行业成员（`sector:`，区间）、状态标记（`flag:risk_warning`，区间）；`asset_group.go`（tushare） |
| `fin_dict.go`：`Fin*` 常量、`FinField`、`StdFinItems` | 财报标准字段名 |
| `ParamQuoteOnly` | `FetchTickers` 只需最优买卖价（binance 走 bookTicker，其余场所忽略） |
| `LeverageBracketsIniter` | `InitLeverageBrackets()` 的命名可选接口 |
| `bex.ClientOrderOf(name)` | 无实例时取场所的 client order id 生成器 |

### 调用方可见的行为变化

- **`FetchCalendar` 统一约定**（见 `CalendarProvider` 注释）：结果升序去重；时段列在结算所属交易日下；`[startMS, endMS]` 按日历时区的日期取闭区间；不认识的 `market` 报错；来源不知道的日期不再按普通工作日返回，知识范围有限的场所实现 `CalendarSpanProvider`。各场所：
  - tqsdk：夜盘列在其结算日下，节假日前夜盘不再出现；交易所代码/MIC 只返回日期；超出节假日表年份的请求被截断而不是报错。
  - ctrader：跨多日的时段按当地零点切成逐日时段；`market` 只接受 symbol；`startMS/endMS` 必填。
  - saxo：只返回日程接口真实给出的日期（`startMS/endMS<=0` 表示全部）；`OvernightMarket` 为 `SessionNight` 并列在结束日下；外汇按 UTC 日期在零点切开，不再丢弃隔夜时段。
  - longbridge：半日市计入交易日；美股隔夜模板时段不再列出（来源不说明哪些夜晚开市）；早于一年前的请求被截断。
  - tiger：未知 `market` 返回 `CodeUnsupportMarket`（原来当作美股）；`EARLY_CLOSE` 为半日交易日。
  - kis：`market` 会校验。tushare：修复丢最后一天；无交易所日历的品种返回 `CodeUnsupportMarket`。
  - eodhd、massive、alpaca：见各自 readme。
- **`FinReport.Items`**：tushare、eodhd、massive 已映射的字段改用标准名（如 tushare `basic_eps` → `eps_basic`），并换算为标准单位；未映射字段保持来源字段名。映射表见各适配器 readme。
- **tushare `StockSpec.LotSize`**：现在是买入递增量（主板/创业板/基金 100，科创板/北交所 1；原来科创板为 200）；最小申报量仍在 `Limits.Amount.Min` 与 `Rules.MinBuyQty`。
- **china `CalculateFee`**：品种没有单独平今费率时，`offset=close_today` 按平仓费率收取（原来得到负数）。
- 加密市场加载后自带 `Rules`（T+0、无涨跌停、合约可做空）与合约的 `Product`（= `Base`）。

## 8. 多市场元数据的口径统一（破坏性）

口径条文见 [exg_workflow.md](exg_workflow.md)“字段语义口径”第 15、18–20 条。

| 变更 | 旧 | 新 | 调用方需要做的 |
|---|---|---|---|
| `Market.ExgReal` 一律是 ISO 10383 MIC | `china` 为交易所代码（`SHFE`、`CZCE`…）；kis 的 KOSDAQ 为 `XKRX`；longbridge/tiger 的指数带所在市场的 MIC | `china` 为 `XSGE/XINE/XDCE/XZCE/CCFX/GFEX`；KOSDAQ 为 `XKOS`（`Calendar=XKRX`）；券商行情里的指数为空（`Calendar` = 所在市场的 MIC） | 按 `ExgReal` 持久化或比较交易所代码的地方改用 MIC（`banexg.ExchangeMIC(旧值)` 可迁移旧数据）；日历归属用 `CalendarMIC()` |
| 国内期货的币种 | `china` 的 `Quote/Settle` 为空，`Fee.Currency` 为空 | `CNY` | 不再需要从 `FeeSpec.Currency`/`MarginSpec.Currency` 兜底 |
| 外汇/CFD 现货的 `Settle` | ctrader、oanda 为空 | 报价币（与 ig、saxo 一致） | — |
| tushare 股票币种 | 恒为 `CNY` | `stock_basic.curr_type`（B 股为 `USD`/`HKD`） | — |
| 期货的 `Market.Underlying` | `china` 大写（`RB`）、databento 大写，与 `Product` 可能不同 | 上市期货的 `Underlying` 与 `Product` 是同一个字符串（交易所写法，`rb`） | 按品种做键用 `Product`；按旧大写 `Underlying` 匹配的地方改写法 |
| 股票的 `Precision.Amount` | longbridge、tiger、webull、kis、zerodha（现货）、tushare（主板/基金）为每手股数 | 股数步长 `1`；整手在 `StockSpec.LotSize`，买入最小量/递增量在 `Rules.MinBuyQty/BuyQtyStep`（未另有规则且 `LotSize>1` 时加载时自动填为整手），`Limits.Amount.Min` 不变。saxo 的 `OddLotsNotAllowed` 品种仍以整手为步长并标 `Rules.OddLot=none`，`BuyOnly` 标 `sell` | `PrecAmount` 不再把买入量取整到整手：买入量按 `Rules.MinBuyQty/BuyQtyStep` 规整（或 `market.CheckBoardLot`）；longbridge、webull、kis、zerodha 对非整手的常规委托报错而不取整 |
| `binance.ParamSettledCash` | binance 包常量 | 根包 `banexg.ParamSettledCash`（键名不变，中性提示） | 改引用 |
| 标记价推送频率 | 只有 `binance.ParamInterval: "1s"` | 另有中性提示 `banexg.ParamUpdateSpeed`（毫秒）；`binance.ParamInterval` 保留为场所私有参数 | 跨场所代码传 `ParamUpdateSpeed: 1000` |
| 最优买卖价 tickers | `binance.ParamMethod: "bookTicker"` | 中性提示 `banexg.ParamQuoteOnly: true`（第 7 节已加）；`binance.ParamMethod` 保留为场所私有参数 | 跨场所代码改传 `ParamQuoteOnly` |

其他：

- 中性提示参数（`ParamQuoteOnly`、`ParamSettledCash`、`ParamUpdateSpeed`）由 REST 流水线在签名前删除，不认识它们的场所不会收到。
- 按 symbol 加载（`OptSymbols`/`ParamSymbols`）与 `AddMarkets` 追加的品种现在也合并交易所公开规则（原来只有整表加载会合并）。
- 新增：ctrader 的 `FeeSpec`（品种佣金设置）；tqsdk 在 `china` 规则没有手续费表的品种上用合约列表的每手手续费；`Market.BoardLot()`、`Market.CheckBoardLot()`。
- 修复：macOS 上 `utils.GetSystemProxy` 的 AppleScript 无效导致恒报错，改读 `scutil --proxy`；`docs` 包的生成脚本测试在缺少（未入库的）`docs/okx.md` 时跳过。
- 仍为未知：A 股 ETF 的 T+N 与涨跌幅（tushare `fund_basic` 无法可靠区分基金类别）；tushare `.CSI` 等指数公司指数的 `ExgReal`/`Calendar`。
