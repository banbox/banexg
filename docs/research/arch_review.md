# 架构审查：41 个适配器的重复、根包现状与重构方案

审查日期 2026-12-08，分支 `bridge`，只读审查，未改任何代码。
证据来源：对 41 个适配器（非测试代码约 11.5 万行，其中 WS 相关约 2.4 万行）的 `go/ast` 函数索引、按适配器的 grep 统计、抽读代表文件，以及三个实测基准（见附录 C）。
行号取自审查时的工作区；工作区有并发修改，行号可能漂移几行到十几行，按函数名检索更可靠。审查中途 `ustreasury/biz.go` 有未使用的 import 导致 `go build ./...` 短暂失败，属并发编辑，与本审查无关。
已评估否决的事项（WS 握手头钩子、longbridge 套进 WsClient）不再重复提出。

## 0. 结论摘要

1. 这套"森林式接口 + 嵌入基类 + 函数指针钩子"的主体设计是对的，能力接口基本都有实现者，没有发现"无实现者"的死接口，也没有"多家实现却没有接口"的能力（唯一例外是下面第 5 点）。要改的不是骨架，而是三类问题：
   - **热路径上的隐性开销**：`go-deadlock` 每次加锁约 513 ns、3 次分配（`sync.Mutex` 约 3 ns）；默认 WS 解码把每帧解析成 `map[string]string`，而 29 家适配器随后又自己重新解析一遍 `Text`；`utils.DecodeItem` 对每个对象解析两次。
   - **约 5000 行以内的真重复**（占 11.5 万行的 4% 左右）：签名闭包骨架、订阅/保活骨架、令牌缓存、`marketOf/symbolOf`、`LimitRange{}` 填充、订单簿构造、测试桩服务器。逐场所的解析代码（`parseOrder`、`FetchOHLCV` 等）差异大于共同点，不建议硬抽象。
   - **语义不一致**：合约数量单位、`Order.Cost` 口径、`Order.PositionSide` 的单向取值、`Balances` 的双重表示。这类问题比重复代码更值得先定规则，因为它们让上层策略在换场所时出错。
2. 审查中发现 2 个应当先修的真缺陷：`WsClient.JobInfos` 无锁并发读写 map；`ctrader` 完全不检查 `Account.NoTrade`。见第 5 节。
3. 行数收益要有预期：A 档合计约删 2000 行并换来明显的性能与一致性收益，B 档（签名骨架、令牌会话、下单选项）合计可再删约 2000 行，但需要先定设计。

## 1. 重复量化

口径：行数来自 `go/ast` 的函数起止行，"家数"为含该主题实现的适配器数。脚本在 `/private/tmp/claude-501/s/778099454716/scratchpad/arch/`（`q.sh`、`cnt.py`、`usage.py`），不在仓库内。

| 主题 | 涉及适配器 | 每家约行数（合计） | 代表位置 | 可抽取程度 |
|---|---|---|---|---|
| REST 签名闭包（`makeSign`/`sign`） | 40 | 20–88（合计约 1720，骨架部分约六成） | `gate/biz.go:36-92`、`kucoin/biz.go:33-80`、`htx/biz.go`、`kraken/common.go` | 骨架可抽（B1） |
| 业务错误判定 `mapApiError`/`mapBodyError` | 32 | 6–50（合计约 705） | `gate/errors.go:66-86`、`kucoin/errors.go:78-93` | 前奏可抽（A3），码表各家不同 |
| 429 与"5xx 且 Risky"前奏 | 约 28 个文件含 429 判断，约 15 家含 Risky 判断 | 每家 4–8 | `kucoin/errors.go:78-86`、`okx/errors.go:17`、`edgex/errors.go:58` | 可上移根包（A3） |
| 宽松数值解码类型 | `utils.Num/Str` 已被 29/17 家使用；残留 `bitget`、`eodhd` 自有类型，8 家自有 `parseFloat/num` 小函数，7 家自有 `itoa` | 3–10 | 见 `usage.py` 输出 | 已基本收敛，残留零碎 |
| 订单状态映射 | 18 | 6–39（`kraken/biz_order.go:687` 最长） | `grvt/biz_order.go:194`、`edgex/biz_order.go:266` | 不建议抽（C2） |
| `parseOrder` | 24（30 个函数） | 约 1040 行合计 | `okx/biz_order.go:521`（88 行）、`bitget/biz_order_query.go:238`（85 行） | 场所特有，不抽 |
| 订单推送转逐笔成交 | `FillTracker` 5 家（bingx、coinbase、gate、lighter、zerodha）；另 6 家自写 `*ToMyTrade` | 10–41 | `adapter_util.go:131-181`、`kucoin/ws_biz.go:658`（31 行，由订单推送推导，可改用 `FillTracker`） | 剩 1 家可迁（kucoin） |
| 下单 `CreateOrder` | 35 | 平均 62（合计 2159）；撤单与改单合计 2093 | 每家都自行 Pop `clientOrderId/reduceOnly/postOnly/timeInForce/triggerPrice`：34/32/33/30/33 家 | 选项解析可抽（B3） |
| 分页 `FetchOHLCV` | 39 | 平均 57（合计 2210） | `gate/biz_ticker.go:135`（窗口互斥规则）、`grvt/biz_market.go:247`（反向游走） | 差异大于共同点（C1），仅 `clip` 可抽（4 家：ctrader、eodhd、oanda、tushare） |
| clientOrderId 生成 | `BuildHashedClientOrderID` 6 家使用，其余自行处理 | — | `client_order.go` | 已收敛 |
| 市场解析 `marketOf/symbolOf` | 31（48 个函数） | 约 6–14（合计约 316） | `dydx/common.go:56-66`、`paradex/common.go:60`、`extended/common.go:31` 三份几乎逐字相同 | 可抽（A7） |
| `Market` 构造块 | 38 家各自有 `parseMarket/buildMarket`；8 家 DEX 的"线性永续"字段块逐字雷同 | 25–50 | `edgex/biz_market.go:52`、`dydx/biz_market.go:70`、`extended/biz_market.go:50`、`pacifica/biz_market.go:37` | 只抽 `LimitRange` 填充（A6），整体构造器不划算（C3） |
| 空 `LimitRange{}` 占位 | 37 家，141 处 | — | 同上；调用方又要判 `Limits.Leverage != nil`（`ig/biz_account.go:109`） | 可消除（A6） |
| `OrderBook` 字面量里的 `Cache: make([]map[string]string,0)` | 40 个文件，41 处 | — | `gate/biz_ticker.go:263`、`coinbase/biz_ticker.go:200`，而 `Cache` 只有 binance 与 dydx 真正使用（`binance/ws_order.go:451`） | 可消除（A6） |
| WS 订阅 `writeSubs`（`UpdateSubs(true)` + `Write`/`WriteRecoveryFor`） | 21 | 15–49 | `gate/ws_biz.go:94`、`kucoin/ws_biz.go:108`（逐字同构） | 可抽（A5） |
| 泛型 `watch[T]`（取客户端→订阅→`GetWsOutChan`→`AddWsChanRefs`→`DumpWS`） | 13 家各自定义同一个函数 | 10–14 | `gate/ws_biz.go:128`、`kucoin/ws_biz.go:155` | 可抽（A5） |
| `GetWsOutChan`+`AddWsChanRefs`+`DumpWS` 三连 | 32 家，82/77/66 处 | — | 同上 | 随 A5 |
| WS 保活循环 `makeCheckWsTimeout` | 14 | 16–25（合计约 281） | `dydx/ws_biz.go:61`、`lighter/ws_biz.go:134`、`pacifica/ws_biz.go:107` 三份只差 ping 报文与周期 | 可声明化（A4） |
| 增量订单簿维护与序号校验 | 10 家有缺口处理；`cryptocom/ws_biz.go:490`、`deribit/ws_biz.go:517` 的 `applyBook` 近乎相同 | 20–65 | `okx/ws_biz.go:947`（65 行）、`binance/ws_order.go:369`（144 行） | 协议各异，抽 helper（B6） |
| 标记价格 map 写入 | 14 家 | 6–8 | `mexc/ws_biz.go:643`、`gate/ws_biz.go:689`、`kucoin/ws_biz.go:610` | 可抽（A5 附带） |
| 令牌/会话缓存（每账户缓存+互斥+提前量） | 10（ctrader、grvt、paradex、tqsdk、extended、ig、kis、lighter、tradovate、zerodha） | 25–60 | `kis/auth.go:63-87`、`grvt/auth.go:60-80`、`paradex/auth.go:217` | B2 |
| "401 后重取令牌重试一次" | 约 9 家（saxo、kis、grvt、tradovate、paradex、longbridge、ctrader、ig、zerodha） | 8–20 | `kis/auth.go:182`、`saxo/biz.go:95`、`paradex/auth.go:258` | B2 |
| 余额/持仓构造 | `Balances` 字面量 34 家，`Asset` 字面量 104 处 | — | `tradovate/biz_account.go:66`、`lighter/biz_account.go:59`（手写四张 map 同步） | 表示本身有问题（B5） |
| 测试桩服务器（`recorded` + `stubServer` + 路由表） | 23 家有同名 `recorded` 结构，29 家自写 stub/fake 构造；41 家用 `httptest.NewServer` | 25–40 | `gate/gate_test.go:23-68`、`kucoin/kucoin_test.go:33-77` 几乎逐字 | 可抽（A9） |
| `NewExchange` 样板（`return New(options)`） | 40 | 3 | 各 `entry.go` 末尾 | 可抽（A10） |
| `pub()/priv()` 构造 `*Entry` | 约 20+ | 3–10 | `gate/entry.go`、`kucoin/entry.go` | 可抽（A10） |

未发现可抽取证据的候选主题：OAuth 刷新（只有 saxo、ctrader、longbridge 三家，流程差异大，按 B2 的令牌缓存处理即可）；链上 nonce 管理（各链机制不同，`onchain/` 已承载共用部分）；日历与复权（根包 `venue_session.go`、`venue_equity.go` 已抽）；手续费与杠杆档位加载（只有 binance/okx/bybit/hyperliquid 有，不构成重复）。

## 2. 根包现状评估

### 2.1 `Exchange` 结构体（`types.go:38`）

`Exchange` 与内嵌的 `ExgInfo` 合计 99 个字段、11 把锁（`ExgInfo` 里 6 把，`Exchange` 里 5 把），`Account` 再带 4 把。按"被几家适配器引用"统计：

- 41 家都用：`Apis`、`Has`、`Hosts`、`Options`、`RateLimit`；39 家：`Sign`、`FetchMarkets`、`CredKeys`。这部分是真正的核心。
- 只有 binance（含嵌入它的 aster）使用：`AuthWS`（`types.go:108`，根包自己从不调用，`binance/ws_biz.go:348` 才调）、`KeyTimeStamps`、`WsIntvs`（根包只在 `biz.go:145` 填充）、`WsTimeout`（根包不读）、`GetRetryWait`、`ReqHeaders/UserAgent`。这些是 binance 的残留，应下沉到 `Binance` 结构体。
- 完全无人使用：`Exchange.Flags`（`types.go:125`；dydx/paradex 里的 `Flags` 是各自结构体的字段）、`PrecPadZero`（`types.go:156`）、`OnWsErr`（没有任何适配器设置）、`CurrByCodeLock/CurrByIdLock`（可并入一把）。
- 声明了但永远不生效：`TimeDelay`（`biz.go:1146` 读取，全仓库没有赋值），即"本地时钟与交易所时钟校准"功能是空的。
- 10 个字段（`WsCache/WsFile/WsWriter/WsEncoder/WsReader/WsDecoder/WsBatchSize/WsReplayFn/WsNextMS/WsReplayTo`）只服务录制回放，可以收进一个 `recorder` 子结构并保持字段提升，不影响调用方。

钩子集合（20 个）：`Sign`、`FetchCurrencies`、`FetchMarkets`、`AuthWS`、`CalcFee`、`GetRetryWait`、`CheckWsTimeout`、`OnWsMsg/OnWsErr/OnWsClose/OnWsReCon/OnWsChan`、`MapApiError`、`MapBodyError`、`CalcRateLimiterCost`、`WsDial`、`WsDecode`、`WsRefreshURL`、`WsMaxConns`。
- 正交性基本可以，但有两处职责叠加：`CheckWsTimeout` 实际承担"保活 ping、令牌续期、静默重连、listenKey 续期"四种职责，每家一个 `for WaitWsCheck(...)` 循环（14 家）；这是 A4 要拆的。
- `FetchCurrencies` 只有 aster/binance/bybit 三家设置，`CalcFee` 只有 china/tqsdk，属于合理的可选钩子。

### 2.2 能力接口粒度

按适配器的方法集合与 `var _ banexg.X` 断言交叉核对（附录 B）：
- 实现者最少的接口：`BondInfoFetcher`、`YieldCurveFetcher`（仅 ustreasury）、`SettlementFetcher`（仅 databento）、`ExecutionCapability`、`FundingCashCapability`（仅 binance）、4 个 `*ArchiveFetcher`（仅 `binance/vision.go`）、`DerivativesMetricsFetcher`（binance、bybit）。这些都是为上层应用消费而存在的单实现接口，粒度合理，不建议删。`SymbolScopedMarketLoader` 只有 1 个实现者，路线图已计划并入 `MarketCatalog`，同意。
- 多家实现而无接口的能力：没有发现。方法名统计里出现在 2 家以上且不在任何接口中的只有 `UnmarshalJSON`、`Init`、`FetchPositionsRisk`（aster/binance）、`InitLeverageBrackets`（binance/hyperliquid）、`ToStdTicker`（binance/bybit）。后三者都只涉及 binance 系，不需要接口。
- 整个仓库没有任何适配器实现：公开成交历史 `FetchTrades`、划转/出入金/借贷（除 hyperliquid、aster 的 `OnchainExchange.TransferInternal/Withdraw`）、账户级手续费率查询。没有需求证据，按"不为未来写代码"不应新增接口（C5）。
- `BalanceFetcher` 同时含 `FetchBalance` 与 `FetchAccountAccess`（`intf.go`），后者由根包提供默认实现（`biz_account.go:32`）并被 11 家覆盖，粒度可以接受。

### 2.3 核心结构体字段使用率

按"有多少家适配器在构造时写入该字段"统计（`wfields.py`，仅统计字面量与赋值，会漏掉经辅助函数写入的情形，因此低值只作线索）：

- `Order`：41 家都填 `ID/Info/Cost/Symbol/Type`；`PositionSide` 13 家；`StopPrice` 与 `TriggerPrice` 同时存在（13 与 24 家），两者含义重叠，`tradovate/biz_account.go:222`、`webull/biz_order.go:423` 干脆两个都填同一个值；`Trades` 只有 binance、deribit 填。
- `Ticker`：`UpperLimit/LowerLimit` 4 家，`PrevSettle` 1 家，`Vwap` 8 家，`OpenInterest` 13 家，符合"可选"的定位。
- `Position`：`MarginRatio` 7 家，`Hedged` 10 家，`Collateral/LiquidationPrice` 各 18 家，没有明显无人填写的字段。
- `Market`：`SessionNight` 时段（原 `NightTimes`）只有 china 的 `parseMarket` 写入，`OptionType/Strike` 4 家，`Combined` 1 家。
- `Info` 的使用：`Market.Info` 被当作适配器私有存储（`hyperliquid/common.go:42` 取 `Info["asset"].(int)`、`saxo/biz.go:412` 取价位档位、`grvt/biz_market.go:71`、`tradovate/biz.go:105`、`zerodha/common.go:86`、`tqsdk/td.go:491`）。共 24 家读 `Info[...]` 共 65 处，其中大半是 `Market.Info`；而 `Order/Ticker/Position/Balances/Trade` 的 `Info` 绝大多数适配器只写不读。这说明 `Market` 缺少"适配器私有数据"的类型化位置，而其余结构体的 `Info` 是白付的解析成本（见 2.5 与 B5）。
- `Balances` 有 `Free/Used/Total` 三张 map 加 `Assets` 一张 map，同一信息两种表示，`Init()` 用来同步，但 12 家手写 `Free/Used/Total`（`tradovate/biz_account.go:66`、`lighter/biz_account.go:59-66` 的 `putAsset` 要手写四张表）。

### 2.4 `map[string]interface{}` 参数

- 全仓库 3018 处使用，没有一处用 `any`；这是项目的统一风格，改成类型化选项会触及所有 41 个适配器，不建议整体改（C4）。
- 同名常量重复的问题不严重：下单选项（`ParamClientOrderId/ParamReduceOnly/ParamPostOnly/ParamTimeInForce/ParamTriggerPrice` 等）都已经是根包常量并被广泛使用（`PopMapVal` 引用 `ParamUntil` 74 次、`ParamClientOrderId` 64 次）；各适配器自有的 `Param*/Opt*` 常量共约 190 处（longbridge 13、ig 14、saxo 13、tiger 12、zerodha 11 等），多数是该场所特有的。
- 真正的问题是**每家都重新解析同一组下单选项**（见 B3）：35 家 `CreateOrder` 各自 Pop 同一批键，各自决定遇到不支持的组合是报错、忽略还是静默降级，行为不统一。

### 2.5 热路径：分配与反射

1. `go-deadlock`：生产代码里 68 处使用（26 个文件），包括 `OdBookSide.Lock`、`OdBookLock`、`MarkPriceLock`、账户锁。`common_test.go:93` 的测试自己就写了 `deadlock.Opts.Disable = true // the lock tracker allocates per Lock`，但生产路径从不关闭。实测（附录 C）：`sync.Mutex` 3.1 ns/次、0 分配；`deadlock.Mutex` 513 ns/次、594 B、3 次分配；订单簿一次三档增量 `OdBookSide.Update` 实测 543 ns/3 次分配，其中约 98% 是锁追踪。
2. 默认 WS 解码（`websocket.go:1589` `parseWsMsg`，经 `HandleRawMsg` `websocket.go:1220`）：每帧先 `utils.Unmarshal(..., JsonNumStr)` 成 `map[string]interface{}`，再 `MapValStr` 转成 `map[string]string`。而 `WsMsg.Object/List` 只有 binance 真正使用（`msgObject` 统计：binance 4 处、kis 2 处且 kis 自己装了 `WsDecode`），另外有 29 家在 `OnWsMsg` 里取 `msg.Text` 再解析一遍；只有 7 家装了 `WsDecode` 绕开默认解析。唯一依赖默认解析出的 `msg.ID` 的是 `JobInfos` 回调路径（cryptocom、deribit）。实测一个 20 档深度增量帧：默认解码 7.55 µs / 12.9 KB / 28 次分配，之后适配器再用 `encoding/json` 解析类型化结构约 5.2 µs，合计约 12.7 µs；只做类型化解析（sonic）约 1.8 µs。
3. `utils.DecodeItem/DecodeRows/DecodeList`（`utils/adapter.go:89-120`）对每个对象解析两次：一次类型化，一次解析成 `map[string]interface{}` 作为 `Info`。28 家适配器使用。实测一个 18 字段的行情对象：`DecodeItem` 3.70 µs / 2842 B / 50 次分配，只做类型化解析 1.03 µs / 80 B / 1 次分配（3.6 倍时间、35 倍内存）。`FetchTickers` 这类整表拉取按行乘上去。
4. JSON 库：根包与 `utils` 用 sonic（`utils/misc.go:332`），但适配器直接调用 `encoding/json` 的 `Unmarshal` 共 192 处、37 家，`utils.Unmarshal` 63 处、18 家（主要是 binance、bybit、okx、bitget）。实测 sonic（大小写敏感配置）对小对象只快约 1.6 倍（698 ns vs 1102 ns，分配反而更多），对 20 档深度帧约 2.9 倍。所以统一 JSON 库不是主要杠杆，主要杠杆是上面 1-3 条（B8）。
5. `GetMarketById` 对保证金市场每次调用复制一份 `Market`（`biz.go` 的 `mar2 := *mar`），量不大，不处理。

### 2.6 并发模型

- 市场表读取：`Markets/MarketsById/Symbols/IDs` 已是写时复制（`AddMarkets` `biz.go:551` 注释写明读者持有的快照不受影响），但字段仍是裸字段加两把锁；适配器里有 8 家手工加 `MarketsLock`、8 家手工加 `MarketsByIdLock`，另有少数直接读不加锁（`grvt/biz_market.go:123`、`hyperliquid/common.go:97`、`longbridge/biz.go:171`），与 `LoadMarkets(reload)` 的替换存在数据竞争。改成单个 `atomic.Pointer[catalog]` 后读无需任何锁（B7）。
- `OrderBooks/MarkPrices` 两个共享 map 由各适配器手工持 `OdBookLock/MarkPriceLock` 访问，审查范围内都有加锁，但这个"手工持锁"约定要在 18 家重复（见 A5 的附带 helper）。
- `WsClient.JobInfos` 无锁，见第 5 节缺陷 1。
- `FillTracker`（`adapter_util.go:131`）只在订单终态才清理记录，永不到终态的订单（例如被交易所静默丢弃）会常驻内存，量小。

### 2.7 错误模型

- `errs` 码覆盖面够用：适配器里共 51 种 `errs.Code*` 被使用，最常见的 `CodeParamInvalid`（562 次）、`CodeParamRequired`（275）、`CodeAccKeyError`（176）、`CodeOrderRejected`（157）、`CodeOrderNotFound`（149）、`CodeRateLimit`（126）。
- 各家 `errors.go` 的结构高度一致（码表 + `mapApiError` + `mapBodyError`，32 家各 51–147 行），但"429→`CodeRateLimit`、5xx 且 Risky→`CodeExecutionUnknown`"的前奏在约 28 个文件里各写一遍，而根包的 `mapHTTPError`（`biz.go:1287`）本来就有这套规则，只是排在适配器钩子之后（`biz.go:1250-1251` 先调适配器，返回 nil 才用兜底）。根包规则与适配器的各自拷贝语义一致，但会因某家漏写而出现分歧（A3）。
- `errs.CodeNotSupport` 仍被使用 161 次，多数是参数组合校验，不属于"返回 NotSupport 的桩"。

### 2.8 选项/配置模型

`Options` 是 `map[string]interface{}`，根包 `Opt*` 常量（`data.go:111-150`）加各适配器自有的 `Opt*`（主要是 ig、saxo、tiger、zerodha、longbridge 的目录范围选项），没有同名重复。问题只是每个适配器需要自己把"改变目录内容的选项"写进 `MarketsKey`（路线图已记录并审计过），这是一个靠约定而非结构保证的点，但目前没有出错证据，不处理。

## 3. 适配器内部的组织方式

文件命名已经高度一致，不建议重命名：41 家都有 `entry.go`、`data.go`；37 家有 `types.go`；34 家 `biz_order.go`；31 家 `biz_account.go`；30 家 `biz.go`；28 家 `ws_biz.go`；32 家 `errors.go`（缺的是只读数据源与 tqsdk/aster/china/bybit：bybit 把错误映射放在别处，且没有 `readme.md`）。WS 文件名有 `ws_biz.go`（28）、`ws.go`（4）、`conn.go`（4）、`stream.go`（3）等差异，由协议决定，不必收敛。

四种明显不同的流派：

| 流派 | 适配器 | 特征 | 收敛方向 |
|---|---|---|---|
| 1. 经典 CEX（根包 REST+WS 全套，钩子定制） | binance、okx、bybit、bitget、gate、kucoin、mexc、kraken、htx、bingx、coinbase、cryptocom、deribit、backpack、hyperliquid（形态相近，但签名走钱包） | `Sign` 闭包 + `Apis` 表 + `WsClient` + `ws_biz.go` | A4/A5/B1/B6 都落在这一类，收益最大 |
| 2. 钱包签名 DEX | hyperliquid、lighter、pacifica、dydx、edgex、extended、grvt、paradex | 登录/签名 + 令牌 + 行情私有流；`Market` 构造块雷同 | B2（令牌）；其余各协议差异大，不合并为基类（C3） |
| 3. 券商/自有连接 | ctrader、tradovate、ig、saxo、longbridge、oanda、kis、zerodha、alpaca、tiger、webull、tqsdk | 会话令牌、自有协议（Lightstreamer、protobuf、DIFF）；部分绕开根包 REST/WS | `WsRpc`、`WsSingle`、`GorillaDial` 已覆盖可共用的部分；B2 的令牌会话适用 |
| 4. 只读数据源 | databento、eodhd、massive、tushare、ustreasury、china（本地模拟） | 只实现取数接口 | 已按接口森林表达，无需处理 |

嵌入式复用只有 aster→binance（568 行），形态正确；不建议为 DEX 系再造基类，因为共同点（`Market` 构造块、`marketOf/symbolOf`、订阅骨架）可以用 helper 解决，而签名与下单路径差异大。

## 4. 方案（按档分级）

### A 档：值得现在做（收益大、风险可控、机械迁移）

先修两个缺陷（见第 5 节缺陷 1、2），作为独立小改动，不与重构混在一起。

**A1 生产路径去掉 `go-deadlock`，改用 `sync.Mutex/RWMutex`**
- 证据：附录 C 实测 513 ns/3 次分配 对 3 ns/0 次分配；`OdBookSide.Update` 543 ns 几乎全是锁；测试自己已关闭（`common_test.go:93`）。
- 方案：26 个文件 68 处替换为 `sync`；`OdBookSide.Lock`（`types.go:603`）、`Account.Lock*`、`ExgInfo` 的 6 把锁同步替换；同时合并 `CurrByCodeLock/CurrByIdLock`。不写 build tag 开关（不为未来写代码）。
- 影响：约 26 个文件，纯替换，`go.mod` 去掉依赖；净删约 10 行。
- 风险：极低，仅失去死锁检测。
- 任务边界：改全部含 `go-deadlock` 的非测试文件与 `common_test.go:93`；验收 `go build ./... && go vet ./... && go test -race ./...`，`grep -rn go-deadlock` 为空，并跑一次附录 C 的锁基准确认。

**A2 默认 WS 解码改为不解析，只有需要的场所显式装解码器**
- 证据：`websocket.go:1220-1252`、`1589-1620`；29 家取 `Text` 再解析，只有 binance 使用 `Object/List`，只有 cryptocom/deribit 使用 `JobInfos`（依赖 `msg.ID`）。实测每帧省 7.55 µs 与 12.9 KB。
- 方案：默认 `HandleRawMsg` 产出 `WsMsg{Text: string(raw)}`（无 `Object/List/Event/ID`）；根包导出现有解析为 `banexg.DecodeWsMap`（`FuncWsDecode`）；binance、aster、cryptocom、deribit 设置 `exg.WsDecode = banexg.DecodeWsMap`；其余适配器无需改动。`"pong"` 特判保留在默认路径。
- 影响：根包 2 个文件、4 家适配器各加 1 行；29 家受益。
- 风险：低到中。风险点是有适配器隐性依赖 `msg.Event` 或 `msg.ID`（审查中 `WsMsg.Event/ID` 的使用只在 binance、cryptocom、deribit 以及 kis/zerodha 自己的 `WsDecode` 产物里）；用回放测试和 `-race` 兜底。
- 任务边界：`websocket.go`、`stream_hooks.go`、`binance/entry.go`、`aster/entry.go`、`cryptocom/entry.go`、`deribit/entry.go`；验收为各自 WS 单测、`TestWebsocket*`、`websocket_bench_test.go` 前后对比，`-race`。

**A3 把"429/418/5xx+Risky"前奏上移到根包**
- 证据：`biz.go:1250-1251` 先调 `e.MapApiError`，适配器各写一遍（`kucoin/errors.go:78-86`、`gate/errors.go:66-74`、`okx/errors.go:17`、`edgex/errors.go:58` 等约 28 个文件）；根包 `mapHTTPError`（`biz.go:1287`）已有同一套规则。
- 方案：在 `biz.go:1250` 处先判定 `status==429/418` 与 `status>=500 && api.Risky`，命中就直接得到统一错误，再调适配器钩子处理业务码；适配器删掉各自的前奏。
- 影响：约 28 个 `errors.go`，每家删 4–8 行，合计约 170 行；统一后 429 的 `Error.Data`（等待秒数）也由根包一致设置。
- 风险：低到中。若某家把 429 当作特殊业务码（例如 okx、bybit 的限频码在 200 体内），保持由 `MapBodyError` 处理不变；逐家跑 `TestErrorMapping`。
- 任务边界：`biz.go`、各适配器 `errors.go`/`biz.go` 中的前奏；验收各适配器 `go test ./{name}/...` 全绿且删除的分支被根包覆盖（补一个根包测试：429、418、503+Risky、503 非 Risky）。

**A4 WS 保活声明化：`Exchange.WsPing`**
- 证据：14 家 `makeCheckWsTimeout`（合计约 281 行），其中 `dydx/ws_biz.go:61-76`、`lighter/ws_biz.go:134-149`、`pacifica/ws_biz.go:107-122` 逐字相同，只差报文与周期。
- 方案：
  ```go
  type WsPing struct {
      Every time.Duration
      Msg   func(c *WsClient) (msg interface{}, raw []byte) // 返回 nil/nil 表示该客户端不需要
  }
  Exchange.WsPing *WsPing // 根包起一个协程：for WaitWsCheck(Every) { 对每个客户端每个连接 Write/WriteRaw }
  ```
  纯 ping 的适配器（约 12 家：dydx、lighter、pacifica、gate、kucoin、hyperliquid、kraken、bitget、okx、mexc 的 ping 部分、zerodha、bybit）改为设置 `WsPing`；需要续期令牌或 listenKey 的（binance、deribit、mexc 的 listenKey 部分）保留 `CheckWsTimeout`。
- 影响：删约 200 行适配器代码，加约 40 行根包代码。
- 风险：低，行为是机械等价的；注意 kraken 只对现货客户端发 ping（`kraken/ws_biz.go:430`），`Msg` 返回 nil 即可表达。
- 任务边界：`websocket.go`（或 `stream_hooks.go`）、`types.go`、上述适配器的 `entry.go` 与 `ws_biz.go`；验收各适配器 WS 单测，加一个根包测试验证周期与多连接发送。

**A5 订阅骨架上移：`WsClient.Subscribe`、`banexg.Watch[T]`、标记价格 helper**
- 证据：21 家 `writeSubs`（`gate/ws_biz.go:94-110` 与 `kucoin/ws_biz.go:108-125` 同构）；13 家各自定义同一个泛型 `watch[T]`（`gate/ws_biz.go:128-143`、`kucoin/ws_biz.go:155-170`）；`GetWsOutChan+AddWsChanRefs+DumpWS` 三连 66–82 处；标记价格 map 写入 14 家各 6–8 行（`mexc/ws_biz.go:643`、`gate/ws_biz.go:689`）。路线图已记录"gate 与 deribit 的 watch/unwatch/writeSubs 骨架几乎相同，下一次去重时抽到根包"。
- 方案：
  ```go
  func (c *WsClient) Subscribe(connID int, keys []string, recovery bool,
      build func(key string) (interface{}, *errs.Error)) *errs.Error // UpdateSubs + Write/WriteRecoveryFor
  func Watch[T any](e *Exchange, client *WsClient, outName string, keys, refs []string,
      params map[string]interface{}, dumpName string) (chan T, *errs.Error) // 订阅 + GetWsOutChan + AddWsChanRefs + DumpWS
  func (e *Exchange) PutMarkPrices(marketType string, px map[string]float64) // 内部持 MarkPriceLock
  ```
  `WriteUnsubs`（`adapter_util.go:101`）已存在，沿用。
- 影响：约 21 家，预计删约 500 行，根包加约 60 行。
- 风险：中。是迁移面最大的一项，但每家的差异只在 `build` 回调，机械可检；`recovery` 路径（重连恢复）必须保持。
- 任务边界：先在根包加上述三个函数并写根包测试，再逐家迁移，每迁一家跑该家 `go test` 与 `-race`；第一批选 gate、kucoin、kraken、backpack、paradex、edgex、grvt（骨架最一致），第二批其余。

**A6 `Market.Limits` 改值类型、`OrderBook` 构造器、删除 `OrderBook.Cache`**
- 证据：141 处空 `LimitRange{}` 填充（37 家）；调用方仍要判空（`ig/biz_account.go:109`）；`OrderBook` 字面量里的 `Cache: make([]map[string]string, 0)` 41 处（40 个文件），实际只有 binance（`binance/ws_order.go:451`）与 dydx（`dydx/ws_book.go:145`）使用 `Cache`。
- 方案：
  ```go
  type MarketLimits struct{ Leverage, Amount, Price, Cost, Market LimitRange } // 值类型，零值即"无限制"
  func NewOrderBook(symbol string, ts, nonce int64, asks, bids [][2]float64, depth, limit int) *OrderBook
  ```
  `OrderBook.Cache` 移到 binance 的私有状态。编译器会指出全部需改处。
- 影响：约 37 家删约 140 行占位，约 40 家的订单簿构造变短。
- 风险：低到中。值类型改动会让 `&banexg.LimitRange{...}` 与 `!= nil` 判断全部编译失败，需要逐处改，但不会引入静默行为变化；JSON 序列化形态改变（`null` 变为零值对象），若上层依赖需同步。
- 任务边界：`types.go`、`common.go`、全部含 `LimitRange`/`OrderBook{` 的适配器；验收 `go build ./... && go test ./...`，另对 `Market` 的 JSON 回环做一个测试。

**A7 `SymbolOf/MarketOf` 进根包**
- 证据：31 家共 48 个 `marketOf/symbolOf/marketByID/marketByCoin`（约 316 行）；`dydx/common.go:56-66`、`paradex/common.go:60`、`extended/common.go:31` 三份只差市场类型。
- 方案：`func (e *Exchange) SymbolOf(id, marketType string) string`（找不到则原样返回 id）与 `MarketOf`；适配器只保留确有特殊逻辑的版本（tiger、tradovate、kraken、binance）。
- 影响：约 25 家各删 6–12 行，约 250 行。
- 风险：低。
- 任务边界：根包加两个方法；逐家替换并删除本地定义；验收各家 `go test`。

**A8 清理 `Exchange/ExgInfo` 的死字段与 binance 残留**
- 证据：见 2.1；`Flags`、`PrecPadZero`、`OnWsErr`（保留 `newWsClient` 参数即可）、`AuthWS`、`KeyTimeStamps`、`WsIntvs`、`WsTimeout` 下沉；`TimeDelay` 要么删要么实现（见缺陷 7）。
- 影响：根包 `types.go`、`biz.go`，binance 与 aster；字段数 99 降到约 88。
- 风险：低；`go build` 即可发现遗漏。
- 任务边界：`types.go`、`biz.go`、`binance/*.go`、`aster/*.go`、`data.go` 中对应的 `Opt*`；验收 `go build ./... && go test ./...`。

**A9 测试脚手架包 `banexgtest`（非 `_test.go` 文件，供各适配器测试 import）**
- 证据：23 家同名 `recorded` 结构，29 家自写 stub/fake 构造，41 家用 `httptest.NewServer`；`gate/gate_test.go:23-68`、`kucoin/kucoin_test.go:33-77` 逐字同构；WS 测试用的 `websocket.Upgrader` 假服务器在 10 家各写一份。
- 方案：
  ```go
  type Req struct{ Method, Path, Query, Body string; Header http.Header }
  type Stub struct{ URL string; Reqs func() []Req; ... }
  func NewStub(t testing.TB, routes map[string]Route) *Stub   // "METHOD /path" -> {Status, Body}，404 兜底
  func NewWsStub(t testing.TB, script func(c *websocket.Conn)) string
  ```
- 影响：约 23 家，约 600 行测试代码；只动测试，不影响生产代码。
- 风险：低，只要先迁 3 家验证形态再批量迁。
- 任务边界：新增 `banexgtest/` 一个包；逐家把 `stubServer` 改为调用它；验收每家 `go test ./{name}/...` 全绿且用例数不变。

**A10 小件合并（一次做完）**
- `clip`（`ctrader/biz_ticker.go:144`、`eodhd/common.go:67`、`oanda/biz_account.go:249`、`tushare/common.go:60`）进 `utils`；路线图已列出。
- `banexg.Pub(path)` / `banexg.Priv(method, path, ...)` 构造 `*Entry`，替换约 20 家的本地 `pub/priv`。
- `NewExchange` 样板：`bex` 里用泛型注册 `bex.Reg[T Venue](name, New)`，删除 40 家各 3 行的 `NewExchange` 包装（`bex/entrys.go:79` 已有一个 `WrapNew`，推广即可）。
- 影响约 250 行；风险低。

A 档合计：约删 2000 行（生产与测试各半），并把每帧 WS 解码与每次加锁的开销降一个数量级。

### B 档：有价值但需先定设计

**B1 REST 签名骨架（40 家、约 1000 行可删）**
- 现状：`makeSign` 闭包 20–88 行，骨架完全相同：`SafeParams` → `PopAccName` → 判 `More["auth"]` → `CheckRiskyAllowed` → `FillPath` → GET/DELETE 走 query、其余走 JSON body → 设 `Accept/Content-Type` → 取凭证 → `url.Parse` → 算签名并加头（`gate/biz.go:36-92` 与 `kucoin/biz.go:33-80` 在这之前几乎逐字相同）。真正差异只在"签名串怎么拼、签名放哪个头/参数"。
- 备选设计 1（库式）：根包提供 `e.PrepReq(api, args) (*SignReq, *errs.Error)`，`SignReq{Acc, Creds, Private, Method, URL, Query string, Body string, Headers http.Header, Ts int64}`，适配器闭包变成 5–15 行：调用 `PrepReq`，然后 `req.Headers.Set(...)`，最后 `return req.HttpReq()`。
- 备选设计 2（框架式）：钩子改为 `SignHook func(r *SignReq) *errs.Error`，根包负责组装并构造 `HttpReq`，适配器只改写 `SignReq`。
- 取舍：设计 1 迁移可逐家进行、不改变钩子类型，适配器仍可完全接管（钱包签名类如 hyperliquid、dydx、pacifica 本来就不适合）；设计 2 更短，但 query 排序、body 参与签名与否、路径前缀这类差异会逼出大量选项，容易变成配置迷宫。
- 推荐：设计 1。先迁 gate、kucoin、htx、coinbase、backpack 五家并对照现有签名向量测试，再批量推广。
- 风险：高于 A 档。39 家里只有少数用真实密钥验证过，签名一旦错了只能靠官方向量测试发现；必须保证每家迁移前后签名向量测试不变。符合"最少代码"。

**B2 令牌/会话缓存与 401 重试（约 10 家、约 300 行）**
- 现状：每账户令牌缓存+互斥+提前量+"401 后重取并重试一次"在 kis、grvt、paradex、tradovate、ig、tqsdk、ctrader、lighter、zerodha、extended 各写一遍（`kis/auth.go:63-87`、`grvt/auth.go:60-80`、`paradex/auth.go:217-255`）。
- 备选设计 1：泛型 `Session[T any]{ Lead time.Duration; Fetch func(acc string) (T, expiry int64, *errs.Error) }`，提供 `Get(acc)`、`Drop(acc)`，内部按账户互斥并带提前量；适配器仍自己写"遇 401 则 Drop 并重试"。
- 备选设计 2：在 1 的基础上，根包请求层加 `Exchange.RenewAuth func(api *Entry, acc string, err *errs.Error) bool`，根包在 401 且 `RenewAuth` 返回 true 时重试一次（`RequestApiRetryAdv` 里加一处），适配器不再手写重试。
- 取舍：设计 2 更彻底，但只覆盖走根包请求层的适配器（ctrader、tradovate、longbridge 的自有连接用不上）；设计 1 无副作用。
- 推荐：先做设计 1（纯加法），设计 2 等 1 落地后看剩余重复再决定。

**B3 下单选项结构化（35 家 `CreateOrder`，约 2159 行中可削减约三成）**
- 现状：每家各自 `PopMapVal` 同一批键（`clientOrderId` 34 家、`reduceOnly` 32、`postOnly` 33、`timeInForce` 30、`triggerPrice` 33、`positionSide` 8、`cost` 16），对不支持的组合各自处理。
- 备选设计 1：保留 `CreateOrder(symbol, type, side, amount, price, params map)` 签名，根包提供 `ParseOrderOpts(args) (OrderOpts, *errs.Error)`，一次性取出并校验标准选项，余下的留在 `args` 里；适配器消费 `OrderOpts`。
- 备选设计 2：改签名为 `CreateOrder(*OrderReq)`，`OrderReq` 为类型化结构（含 `Opts`），场所特有项走 `Extra map`。
- 取舍：设计 2 对调用方更好用（类型安全、可发现性），但会破坏所有上层调用，并让 35 个适配器的入口同时改；设计 1 兼容现有调用并能先统一校验行为。
- 推荐：设计 1；若所有者决定放弃与 ccxt 式调用的相似性，再叠加设计 2。

**B4 合约数量与成本语义（先定规则，再改代码）**
- 现状（见第 5 节缺陷 3、4）：`Order.Amount/Filled` 的单位在不同适配器里分别是"基础币数量"与"张数"；`Order.Cost` 是否含合约乘数不一致。
- 备选设计 1："**一律基础单位**"：`Amount/Filled/Remaining/Position.Contracts` 都已乘 `ContractSize`，`Position.ContractSize` 仅作信息；`Cost` 恒为 `Filled×Average×(反向合约则计价单位名义额)`。优点是上层策略跨场所不用关心乘数；缺点是需要改 zerodha、tradovate、ig、cryptocom 等返回张数的适配器，并对"整张下单"的取整要在下单侧反向换算（`SizeMul` 已有）。
- 备选设计 2："**一律张数**"：`Amount` 为张数，`Cost` 含乘数。优点是与交易所原生数量一致、不会有浮点换算误差；缺点是要把 okx、gate、kucoin、htx、tqsdk 目前已经转成基础单位的路径改回去，且股票/加密现货没有"张"的概念，规则要分类别。
- 推荐：设计 1。理由：`Position.Contracts+ContractSize` 与 `SizeMul` 已经在 okx/gate/kucoin/htx/tqsdk 走了这条路，`FillTracker`（`adapter_util.go:131`）由 `Cost` 反推成交价也依赖"`Cost = Filled×价格`"这一口径，改动面是少数几家。
- 这是第一优先要定的问题，因为 B3 的校验、A5 之外的订单推送去重都建立在它之上。

**B5 `Info` 的表示与核心结构体瘦身**
- 现状：`Info` 对 `Order/Ticker/Position/Balances/Trade` 基本只写不读，却让 `DecodeItem` 每行多解析一次（3.6 倍时间、35 倍内存，附录 C）；`Market.Info` 又被当作适配器私有存储，靠 `.(int)`、`.(float64)` 类型断言取值（`hyperliquid/common.go:42-47`、`grvt/biz_market.go:71-72`）。`Balances` 同一信息两种表示；`Order.StopPrice/TriggerPrice` 重叠。
- 备选设计 1：`Info` 改为 `json.RawMessage`（或带 `Map()` 惰性解码方法的类型），解析零额外开销，适配器写入仍是一行 `Info: raw`；`Market` 新增类型化的私有槽 `Market.Ext any`（适配器自己放结构体指针），取代 `Info` 的类型断言。
- 备选设计 2：保留 `Info map[string]interface{}`，但 `DecodeItem` 默认不再填充，调用方通过选项 `params["info"]=true` 才解析。
- 取舍：设计 1 彻底，但会破坏依赖 `Info` 为 map 的上层代码；设计 2 兼容，但"某些调用有 Info、某些没有"是隐性陷阱。
- 推荐：设计 1，`Balances` 同时收敛为只保留 `Assets`，`Free/Used/Total` 改为方法；`Order` 去掉 `StopPrice`，只保留 `TriggerPrice`（并给止盈止损各自的字段保持不变）。需要所有者确认是否允许破坏上层的 `Info` 使用。

**B6 增量订单簿同步 helper（约 10 家、约 250 行）**
- 现状：`cryptocom/ws_biz.go:490-509` 与 `deribit/ws_biz.go:517-535` 的 `applyBook` 近乎相同（快照替换、增量校验前序号、缺口则删除本地簿并重订阅）；okx（`ws_biz.go:947`）、coinbase、dydx、extended、lighter、backpack、mexc、kraken、edgex 各有变体。
- 备选设计 1：`(*OrderBook).Apply(u BookUpdate) (ok bool)`，`BookUpdate{Snapshot bool; PrevSeq, Seq, Ts int64; Asks, Bids [][2]float64}`，序号规则用 `Seq`/`PrevSeq` 是否为 0 表达，失败时调用方走既有重订阅路径。
- 备选设计 2：更重的 `BookSyncer` 状态机，包含缓存、快照拉取、重订阅回调（binance 的缓存回放模式）。
- 取舍：设计 2 能覆盖 binance 的"缓存+REST 快照对齐"，但那是 binance 独有且 144 行的复杂路径，硬抽象会让简单场景变复杂。
- 推荐：设计 1，仅覆盖"带前序号的增量"和"纯快照"两类；校验和（kraken、dydx 各有，共 7 处）保持各家自写。

**B7 市场目录改为不可变快照 + `Exchange` 拆分**
- 现状：`Markets/MarketsById/Symbols/IDs` 裸字段加 `MarketsLock/MarketsByIdLock`，8+8 处在适配器里手工加锁，少数未加锁读取与 `reload` 竞争（2.6）。
- 方案：`atomic.Pointer[catalog]`，`catalog` 含 `Markets/ById/Symbols/IDs`，读无锁；`AddMarkets` 与 `LoadMarkets` 构造新 `catalog` 后整体替换。同时把录制回放的 10 个字段收进 `recorder` 子结构（字段提升，源码兼容）。
- 备选：只做第一半，不拆 `Exchange`。推荐：先做目录快照，拆分等 A8 之后字段数降下来再看是否还有必要。
- 风险：低到中，但会改动根包最核心的读写路径，需要补并发测试。

**B8 JSON 库统一**
- 现状：根包 sonic，适配器 192 处 `encoding/json`。实测 sonic 对小对象仅快 1.6 倍、分配更多，对大帧快 2.9 倍（附录 C），收益远小于 A1/A2。
- 方案：只在 `utils.UnmarshalTo`（29 家使用）里换成 `sonic.Config{CaseSensitive:true}.Froze()`，其余直接调用 `encoding/json` 的 192 处不动。注意 `exg_workflow.md` 记录的大小写串位坑，需要全部 fixture 测试通过。
- 建议放在 A1/A2 之后，视剩余热点再定。

### C 档：不建议做

- **C1 统一分页循环**（`FetchOHLCV` 39 家共 2210 行、`FetchMyTrades`、`FetchOrders`）。诱人在于行数最大，但每家窗口规则互斥且各异：gate 的 `from/to` 与 `limit` 互斥并按周期长度截断（`gate/biz_ticker.go:162-184`）、grvt 从 `end_time` 反向游走（`grvt/biz_market.go:268-294`）、bybit 需要 `loopIntv`。强行抽成回调式遍历器只会把差异搬进回调。只抽 `clip`（A10）。
- **C2 订单状态/类型映射表统一**。18 家 `mapStatus` 是各自词表的 `switch`，6–39 行，抽成通用表类型不减行数，只增间接层。
- **C3 为 8 家 DEX 抽"永续基类"或 `NewLinearPerp` 构造器**。`Market` 构造块雷同（`edgex/biz_market.go:52`、`dydx/biz_market.go:70` 等），但合并后每家仍要传 10 个以上参数，省不了几行，且 DEX 间签名、nonce、私有流差异大。保持各家构造，只做 A6/A7 的 helper。
- **C4 把 `map[string]interface{}` 参数整体改为类型化选项**。3018 处使用、41 家全受影响，且 map 是"各场所特有选项"的逃生口；只在下单选项上做 B3。
- **C5 新增转账、借贷、公开成交历史、账户费率等能力接口**。没有任何适配器实现，也没有需求证据（`OnchainExchange` 已覆盖 hyperliquid、aster 的划转提现）。
- **C6 重命名/重组适配器文件**。文件命名已高度一致（第 3 节），改名只制造 diff。
- **C7 `binance/vision.go` 的 4 个 `*ArchiveFetcher` 接口移出根包**。它们是上层应用的消费接口，只有 1 个实现者但属于合理的单点能力。

## 5. 发现的疑似 bug 与不一致

共 9 条。前 2 条是明确缺陷，建议在重构前单独修；3–9 是语义不一致或隐患。证据来自代码阅读，未做运行时复现，其中 1 号建议用 `-race` 补一个用例确认。

1. **`WsClient.JobInfos` 无锁并发读写 map（严重）**：`websocket.go:1011-1012` 在调用方协程里 `c.JobInfos[info.ID] = info`，`websocket.go:1243-1246` 在读协程里读取并 `delete`，全程无锁；Go 的并发 map 读写会直接 fatal，无法 recover。当前只有 cryptocom（`ws_biz.go:160` 带 `WsJobInfo`）与 deribit 传入 `info`，但读取在每个带 `id` 字段的 JSON 对象帧上都会发生。`SubsKeyStamps` 有 `subsLock`，`JobInfos` 没有。
2. **ctrader 完全不检查 `Account.NoTrade`（严重）**：`ctrader/biz_order.go:282`（`CreateOrder`）、`:507`（`CancelOrder`）、`:535`（`EditOrder`）都没有调用 `CheckRiskyAllowed`，整个 `ctrader/` 目录对 `NoTrade`/`Risky` 零引用；也就是说配置为只读的账户在 ctrader 上仍可下单。其余有 `CreateOrder` 的适配器里只有 tqsdk 没有设 `Risky`，但它在 `tqsdk/td.go:623` 自查了 `acc.NoTrade`，所以没问题。
3. **`Order.Cost` 口径不一致**：`zerodha/biz_order.go:366` 的 `Cost = filled × 均价` 且注释承认"衍生品名义额应再乘 ContractSize"；`tradovate/biz_account.go:222` 乘了合约乘数；`mexc/biz_order.go:568` 反向合约用 `deal×ContractSize`；`tqsdk/td.go:225` 的 `Cost` 含乘数而均价由 `cost/filled/size` 反推。依赖 `Cost=Filled×价格` 的 `FillTracker`（`adapter_util.go:131-181`）在含乘数的适配器上会得到错误成交价（目前使用 `FillTracker` 的 bingx、coinbase、gate、lighter、zerodha 恰好不含乘数，所以暂未触发，但约束是隐性的）。
4. **合约数量单位不一致**：okx（`okx/biz_order.go:563-565` 乘 `ContractSize`）、gate/kucoin/htx/tqsdk（`SizeMul`，共 28 处）输出基础单位；tradovate（`Amount: v.OrderQty`，`biz_account.go:221`）、zerodha（`Contracts: abs(qty)/lot`，`biz_account.go:84`）、cryptocom（`Contracts: size/contractSize`，`biz_account.go:64`）、ig 输出张数；hyperliquid、dydx、edgex 等 DEX 用 `Contracts=基础单位, ContractSize=1`。同一字段 `Position.Contracts` 的含义因场所而异。
5. **`Order.PositionSide` 单向模式取值不一致**：okx 直接小写透传 `"net"`（`okx/biz_order.go:596`），dydx、edgex、grvt、extended、paradex 用 `PosSideBoth="both"`（`data.go:223`），binance 小写透传 `"both"`（`binance/biz_order.go:795`），htx 透传原值（`htx/biz_order.go:453`）。调用方无法用统一取值判断单向。
6. **`Exchange.TimeDelay` 从不赋值**：`biz.go:1146` 的 `MilliSeconds()` 返回 `本地时间 - TimeDelay`，全仓库没有任何地方给 `TimeDelay` 赋值；`FetchTime` 只有 bybit、kraken、binance 实现，且结果不回写。时钟偏差导致的签名时间戳错误没有任何自动修正。
7. **注释与实现矛盾**：`types.go:595` 的 `OdBookSide` 注释写"不需要加锁，因为只有一个 goroutine 可以修改"，而结构体就有 `Lock`，`exg_workflow.md` 的订单簿约定要求读取必须持锁。
8. **`Ticker.Percentage` 基准不一致**：htx（`htx/biz_ticker.go:86` `Change/Open`）、grvt（`grvt/biz_market.go:87`，同基准）按开盘价；hyperliquid（`biz_market.go:201`）、longbridge（`biz_ticker.go:51`）、zerodha（`biz_ticker.go:100`）按前收；tiger/massive 按 `PreviousClose`。`Ticker` 没有注明 24h 滚动口径还是自然日口径。
9. **`FillTracker` 内存只在终态清理**（`adapter_util.go:154-160`）：长期运行时，永远收不到终态推送的订单记录会常驻（量小，列出以备查）。

最严重的 5 条：1（JobInfos 竞争）、2（ctrader 绕过 NoTrade）、3（`Order.Cost` 口径）、4（合约数量单位）、5（`PositionSide` 取值）。

## 6. 建议的推进顺序

1. 修缺陷 1、2（各自独立小提交，附测试）。
2. 所有者先定 B4（数量与成本语义）、B5（`Info` 表示）、B3（下单选项）三个设计问题，因为它们会改核心结构体与 35 个适配器的入口，越晚定迁移越贵。
3. 并行派发 A1、A2、A3、A4、A8（互不重叠的文件，机械、可独立验收），随后 A5、A6、A7、A10，最后 A9。
4. A 档完成后再做 B1（先迁 5 家试点）、B2、B6、B7。
5. 每一项迁移都按 `exg_workflow.md` 的主流程复核清单跑 `go build ./... && go vet ./{name}/... && go test ./{name}/...`，WS 相关再加 `-race`；无法实盘验证的适配器以官方签名向量与现有 fixture 测试为准，迁移前后测试用例数不应减少。

## 附录 A：每适配器规模（非测试代码）

前列：binance 10.7k、bybit 7.1k、okx 5.9k、mexc 3.9k、bitget 3.8k、gate 3.8k、ctrader 3.6k、hyperliquid 3.3k、tradovate 3.3k、kraken 3.2k、kucoin 3.1k、lighter 3.1k、pacifica 3.0k、dydx 2.9k、tqsdk 2.9k、saxo 2.8k、bingx 2.8k、ig 2.8k。后列：aster 0.6k、china 0.7k、ustreasury 0.5k、tushare 0.9k、databento 0.9k。
WS 相关文件合计约 2.4 万行（okx 1.8k、binance 1.7k、mexc 1.6k、bybit 1.5k、ctrader 1.1k 居前）；8 家无 WS（aster、china、databento、eodhd、tiger、tushare、ustreasury、webull）。

## 附录 B：能力接口的实现者数量（按 `var _ banexg.X` 断言统计）

高频：`OrderTrader/OrderFetcher/BalanceFetcher` 约 34 家，`OrderBookWatcher` 33，`MyTradeWatcher` 31，`PositionFetcher` 约 34（含由根包提供的 `FetchAccountPositions`），`TradeWatcher` 26，`OHLCVWatcher` 25，`PositionWatcher` 20，`FundingFetcher` 约 21，`MarkPriceWatcher` 15，`LeverageManager` 9，`IncomeFetcher` 9，`MarginModeSetter` 9，`AccountConfigWatcher` 6，`CalendarProvider` 10，`CorpActionFetcher` 5，`ContractChainFetcher` 3，`FundamentalsFetcher` 3，`AdjFactorFetcher` 2，`GreeksFetcher` 2（deribit、okx），`SwapRateFetcher` 2（ctrader、oanda），`BondInfoFetcher/YieldCurveFetcher/SettlementFetcher` 各 1。
只有 aster、hyperliquid 实现 `OnchainExchange`（共 2 家）。

## 附录 C：实测基准（Apple M 系列，Go 1.27，脚本在 `scratchpad/arch/bench/`，不进仓库）

| 项目 | 结果 |
|---|---|
| `sync.Mutex` 加锁解锁 | 3.1 ns，0 B，0 次分配 |
| `deadlock.Mutex` 加锁解锁 | 512.8 ns，594 B，3 次分配 |
| `deadlock.Opts.Disable=true` | 4.0 ns，0 次分配 |
| `OdBookSide.Update`（3 档增量） | 543.2 ns，593 B，3 次分配 |
| 根包默认 WS 解码（20 档深度帧，`NewWsMsg`） | 7550 ns，12867 B，28 次分配 |
| 同帧 `encoding/json` 类型化解析 | 5164 ns，5476 B，113 次分配 |
| 同帧 sonic 类型化解析 | 1825 ns，4902 B，88 次分配 |
| `utils.DecodeItem`（18 字段对象） | 3697 ns，2842 B，50 次分配 |
| 同对象只做类型化解析（`encoding/json`） | 1033 ns，80 B，1 次分配 |
| 同对象 sonic（大小写敏感）类型化解析 | 698 ns，682 B，10 次分配 |

限制：这些是微基准，不是端到端结果；WS 一帧的默认解码加适配器再解析的"合计约 12.7 µs"是两项分别实测之和。
