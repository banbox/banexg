# 新接入点对接流程（每个适配器固定执行）

适用于交易所、券商、数据源。项目约定见 `docs/contribute.md`，接口树见 `intf.go` 顶部注释，不可违反的规则见 `AGENTS.md`。
参考实现：HMAC 类 CEX 看 `exchanges/gate/`、`exchanges/kucoin/`；钱包签名类 DEX 看 `exchanges/hyperliquid/` + `onchain/`。

## 边界（并行开发，必须遵守）

- 只在自己的目录 `exchanges/{name}/` 内新建和修改文件。
- 不改根包、`bex/`、`utils/`、`onchain/`、其他适配器目录、`go.mod`。需要改动时不要动手，写进最终报告的「需要主流程处理」一节（含理由和建议的最小改动）。
- 构建与测试只针对自己的包：`go build ./exchanges/{name}/... && go vet ./exchanges/{name}/... && go test ./exchanges/{name}/...`。其他目录可能正被别人修改，编译失败与你无关，不要去修。
- 依赖：不用 CGO，只用原生 Go。`go.mod` 已有的依赖（含 `google.golang.org/protobuf`）可直接 import。确需新依赖时不要自己 `go get`（并行修改 `go.mod` 会冲突），在报告中写明模块路径与用途，由主流程添加；没有原生 Go 实现的部分标记为延迟实现并说明可参考的代码库。
- 不执行任何 git 写操作（add/commit/stash/checkout）。
- 不发真实订单，不使用任何真实密钥。

## 步骤

1. **读官方最新文档**。以官方文档为唯一事实来源，确认当前 API 版本、域名、鉴权、限频、错误码、废弃公告。`docs/research/*.md` 里标了「待核实」的内容必须在这一步复核。文档与调研不符时以文档为准并在报告中指出。
2. **确定范围**。列出该接入点真实支持的市场与能力，对应到 `intf.go` 的能力接口。基类 `*banexg.Exchange` 只提供 `Venue`（身份、品种目录、精度与手续费、录制回放）；其余能力只有适配器真实实现了对应方法才具备。**不支持的方法不要写**（不要写返回"不支持"的空桩），调用方靠类型断言判断能力。`New(options)` 返回具体类型 `*T`，在 `bex/entrys.go` 用 `reg(pkg.New, 资产类别...)` 注册（不写 `NewExchange` 包装）；`New` 中设置 `exg.Self = exg`，并在 `entry.go` 末尾用编译断言声明它真实满足的最大组合：`var _ banexg.TradingVenue = (*T)(nil)`（可选 `DataSource`/`TradingVenue`/`SpotExchange`，再逐条断言实现了的叶子能力，如 `PositionFetcher`、`FundingFetcher`）。`HasApi` 由实现的方法推导，只在部分市场可用的方法才在 `Has` 表中按市场标注例外。场所私有的选项与参数在 `Exchange.Spec` 声明（`bex.Describe` 输出），`TimeFrames` 写完整支持列表。
3. **实现**，顺序固定：`entry.go`(Apis/Hosts/费率) → `data.go` → 签名（`Auth`/`Unwrap`，配 golden 测试）→ `FetchMarkets` → 行情 REST → 账户与订单 REST → WebSocket 公共流 → WebSocket 私有流 → 可选能力接口（加 `var _ banexg.XXX = (*T)(nil)` 断言）。
4. **对照两个主流 SDK 查错**。逐项比对：签名串拼接与编码、时间戳单位、数量/价格/合约张数换算（`ContractSize`）、订单状态映射、订单类型与 TimeInForce、reduceOnly/持仓方向、分页与时间范围参数、精度模式、错误码到 `errs` 的映射、WS 心跳与重连重订阅、订单簿增量校验（序号/校验和）。发现差异先回官方文档确认谁对，再修复。
   已多次踩到的坑，务必检查：① Go `encoding/json` 匹配字段名不区分大小写，WS/REST 消息里同时有 `t`/`T`、`p`/`P` 这类单字母键时会串位，必须用大小写敏感的解码方式并写测试；② 浮点换算（百分比÷100、杠杆倒数）要取整或用 decimal；③ 推给调用方的对象不能与后台协程继续修改的是同一个（用 `-race` 跑 WS 测试）。
   订单簿约定：`Watch*` 推出的 `*OrderBook` 是后台协程持续更新的同一个对象（零拷贝），读取必须走带锁的方法（`Level`/`AvgPrice`/`SumVolTo`）或先持有 `Asks.Lock`/`Bids.Lock`（需要同时持有两把锁时一律先 `Asks` 后 `Bids`，与 `Apply`/`Snapshot` 一致，反序会死锁；能用 `Snapshot` 就不要自己加锁）；适配器更新时也必须通过 `Update`/`SetSide`/`SetQuote` 等带锁方法（`Set` 不加锁，只能在持有 `Lock` 时调用）。测试里不要直接读 `Price[0]`，也不要把推送的簿对象整个 `%+v` 打印；离线 WS 测试用 `banexgtest.ReadBookConcurrently(book)` 并发读，配合 `-race` 检出锁外写入。`TimeStamp`/`Nonce` 也在同一把锁下维护：适配器更新推送中的簿用 `book.Apply(asks, bids, ts, nonce)`（两侧增量与时间戳/序号一步完成，ts 或 nonce ≤0 表示保持不变），不要直接给这两个字段赋值；调用方用 `book.Snapshot(n)` 取前 n 档加 `TimeStamp`/`Nonce` 的一致拷贝，不要直接读这两个字段。只有买一/卖一报价的场所（FX/CFD、美股 NBBO）用 `Exchange.QuoteBook`（WS，复用 `OrderBooks[symbol]` 同一对象，零分配）或 `NewQuoteBook`（Fetch 快照）；没有数量则传 0，该档 `Size` 为 0 表示数量未知（`Level` 返回 `(price,0)`，`AvgPrice` 返回 0,0,0，`SumVolTo` 不累计量），禁止用最小下单量等编造数量，也不要手搓 `OdBookSide`（`NewOdBookSide`/`Set` 会丢弃数量为 0 的档）。
5. **复用检查**。添加任何工具函数前先查公共位置，已有的必须直接用，不要复制：
   - `utils/adapter.go`：`Num`/`Str`（数字或字符串的宽松 JSON 解码）、`DecodeItem`/`DecodeList`/`DecodeRows`/`UnmarshalTo`、`FmtFloat`、`StrToFloat`、`ParseTimeMs`
   - `Info`（`utils/info.go`，根包别名 `banexg.Info`）：核心结构体的 `Info` 是 `*banexg.Info`，持有原始 JSON、读取时才解析。适配器构造：JSON 行用 `utils.DecodeItem/DecodeList/DecodeRows/ItemOf/ListOf` 的第二返回值直接赋给 `Info`（只解析一次，不拷贝原始字节，勿传会被复用的缓冲区）；手上只有原始字节用 `banexg.NewInfo(raw)`；非 JSON 数据（protobuf/SBE/自有协议）或由多个来源拼出的 map 用 `banexg.InfoOf(goValue)`（保存该值，需要时才转 map），热路径不要自己先序列化一遍。调用方读取：`x.Info.Map()`（整个 map，首次解析后缓存，共享、勿修改）、`x.Info.Get("k")`、`x.Info.Decode(&v)`、`x.Info.Raw()`；nil 接收者安全，并发安全。数值默认 float64。适配器私有数据不要塞进 `Info`：放适配器自己的结构体，或需随共享市场缓存的放 `Market.Ext`（`any`，不序列化，存类型化的指针，只读）。
   - `utils/url.go`：`FillPath`（URL `{name}` 占位符）、`EncodeQuery`；`utils.UrlEncodeMap`（按键排序）
   - REST 流水线（`rest_pipeline.go`）：设置 `exg.Auth`（签名/请求头，时间戳用 `r.TS`）、`exg.Unwrap`（响应信封与业务错误）、必要时 `exg.Split`；调用用 `banexg.RequestItem/RequestList[T]`、`e.RequestData`；错误表用 `banexg.ErrMap`。端点 `Auth: true` 且非 GET 自动为 Risky（只读的设 `Safe: true`）。网关/RPC 类场所才自写 `Sign`
   - 下单（`order_opts.go`）：`e.ParseOrderOpts`、`TypeTriggers`/`OneTrigger`、`CheckLimitPrice`、`CheckReduceSide`、`RejectRenamed`、`PopTriggerBy`、`TifCode`
   - 其他根包辅助：`CallApi`、`ArgsMarketTypes`、`AccParams`、`SizeMul`、`SymbolMarkets`/`SameGroup`/`PrivateArgs`、`WsKey`/`ParseWsKey`/`MatchSubKeys`/`MatchSubIds`/`FlatKeys`/`WriteUnsubs`、订阅骨架（见下文流式层钩子）、`Reconnect`、`FillTracker.MyTrade`（由订单推送推导成交）、嵌入 `banexg.LeverageTiers`（`BracketAt`/`MaintMargin`）、`CurLeverage`/`SetCurLeverage`、`StdHKCode`、`FutureExchangeOf`、`DataStatusCode`
   - `utils`：`Cache[T]`、`CursorPages`、`JWTExpiry`、`PadZero`；`GetMapVal/PopMapVal/Coerce` 读参数（不 panic、自动转换数字），不要自写 `argMs` 之类
   - clientOrderId 编解码：`BuildHashedClientOrderID`/`ParseHashedClientOrderID`、`ParsePrefixedClientOrderID`、`CanonicalAlgoID`
   - `Exchange.MapApiError`（HTTP≥400）与 `Exchange.MapBodyError`（HTTP 2xx 响应体内的业务错误）。HTTP 层的通用映射在根包：429 限流（读 `Retry-After`）、418 封禁、下单类（`Entry.Risky`）请求的 5xx（执行结果未知）先于 `MapApiError` 处理，`MapApiError` 只写本场所的业务码与 4xx/非下单 5xx，返回 nil 即落到根包的状态码映射，不要再写 429/418/5xx 前奏。下单类 5xx 的响应体能证明请求未执行时（如 crypto.com 的余额不足），设 `Exchange.MapRiskyError` 返回确定错误
   - 品种 ID 与符号：`(*Exchange).MarketByID(id, marketType)` / `SymbolByID(id, marketType)`（类型传 `""` 为当前类型，找不到取任意类型；`SymbolByID` 查不到原样返回 ID），不要自写 `marketOf/symbolOf`；特殊查找（kraken altname、tiger 带市场前缀等）才保留本地版本
   - `Market.Limits`、`LimitRange` 是值类型，零值表示无限制：不写空 `LimitRange{}` 占位，读取不做 nil 判断；订单簿用 `banexg.NewOrderBook(symbol, ts, nonce, asks, bids, depth, limit)` 构造，`OrderBook.Cache` 只有 binance 使用，其他适配器不要初始化
   - 锁：全仓用标准库 `sync.Mutex/RWMutex`，不要引入 `go-deadlock`（每次加锁约 500 ns 且分配）；死锁排查用 `go test -race` 与 goroutine dump。
   - 流式层钩子（`stream_hooks.go`）：`WsDial`（自定义传输：HTTP 流、二进制帧协议）、`WsDecode`（非 JSON 帧如 protobuf；默认不装解码器，帧只以 `WsMsg.Text` 原文交给 `OnWsMsg`，适配器自己 `Unmarshal`。需要 `Event`/`ID`/`Object`/`List` 或用 `WsJobInfo.Method` 按请求 id 回调的场所设 `exg.WsDecode = banexg.DecodeWsMap`，现为 binance、aster、cryptocom、deribit）、`WsRefreshURL`（重连前刷新带 token 的 URL）、`WsMaxConns`、`WsPing`（保活声明：`Every` + `Msg(client)` 返回要发给该客户端每条连接的心跳，`[]byte` 原样写出、其余按 JSON、nil 跳过；`Msg` 为 nil 时由 `GorillaDial` 发 WebSocket ping 帧；`OnFrame` 识别服务端心跳并应答，命中的帧不再投递。根包只起一个协程，随 `Exchange.Close` 结束，重连不会重复启动；适配器不要再自写 `CheckWsTimeout` 里的 ping 循环，`CheckWsTimeout` 只留给令牌续期、listenKey 续期、静默检测这类非 ping 职责）、`WsSubMsgs`（订阅协议：`func(client, method, keys) ([]msg, err)`，按需批量，私有频道的鉴权消息也在这里加；逐键协议用 `banexg.WsEach`。设置后用 `client.Subscribe(connID, keys, recovery)`/`client.Unsubscribe(keys)`、`banexg.Watch[T]`（订阅+共享输出通道）、`exg.Unwatch`，重连恢复订阅由默认 `OnWsReCon`（`RestoreSubs`）完成，需要额外重置状态的适配器自写 `OnWsReCon` 并在末尾调 `client.Subscribe(connID, keys, true)`；已订阅的键在非恢复订阅时跳过，构造消息失败或写失败不会留下已登记的键）、`WsMaxSubs`（每连接订阅硬上限，订阅用 `WsClient.AddSubs`，退订用 `DropSubs` 取得「连接→键」；`wsMsg` 录制帧的回放由根包 `ReplayHandle` 内置，不必自写）
   - `onchain/`：`Wallets`、Keccak256、EIP-712、`ChecksumAddress`、base58、`stark/`
   - 凭证选项：`ApiKey`/`ApiSecret`/`Password`/`UID`/`Token` → `Credential`（`Password` 只放密码/passphrase，`UID` 只放账户 ID，访问令牌放 `Token`；令牌回调用 `OptOnToken` + `FuncOnToken`）。选项与参数名优先用根包 `Opt*`/`Param*`
   与其他适配器相同的逻辑不要复制，在报告中提出抽取建议。
6. **测试**。
   - 单元测试：签名用官方文档的示例向量，并用 `golden_test.go` 固定完整签名请求；解析用官方文档的响应样例（放 `testdata/`）；覆盖下单参数构造和订单状态映射。
   - 公共端点实盘冒烟测试：`live_test.go`，用 `BANEXG_LIVE=1` 守卫（照抄 `exchanges/gate/live_test.go` 的结构），并实际运行一次，报告结果。
   - 测试脚手架用 `banexgtest` 包，不要再自写（照抄 `exchanges/gate/gate_test.go`）：
     - `banexgtest.NewStub(t, handler)`：httptest 服务器，记录每个请求（`Req{Method,Path,Query,Body,Header}`），`Reqs()`/`Last(method,path)` 取回；`Table(prefix, notFound, overrides, base)` 按 `"METHOD /path"` 查表（`Routes{"GET /x": {200, body}}`，前面的表优先），未命中返回 notFound；需要动态应答时自己写 `Handler`。适配器把 `Hosts.Prod[...]` 指向 `stub.URL`。
     - `banexgtest.NewWs(t, onMsg)`：假 WS 服务器，记录收到的帧（`Msgs()`/`Next(t)`），`OnConnect` 推欢迎帧，`Send`/`Conn(t).Text|Binary` 推帧，`Drop(t)` 断开以测重连，`Conns()` 数连接次数。协议状态机复杂（逐消息有状态脚本）时才自写。
     - `banexgtest.Fixture(t, name)` 读 `testdata/`；`Recv(t, ch)` 带超时收一条；`WaitFor(t, cond)` 轮询条件；`ReadBookConcurrently` 见订单簿约定。
     - live 测试：`banexgtest.LiveOnly(t, "ENV_KEY", ...)` 做 `BANEXG_LIVE=1` 与凭证环境变量门控，`banexgtest.RetryOnce(t, fn)` 对连接类瞬时失败重试一次。
7. **写 `exchanges/{name}/readme.md`**：支持的市场与方法、凭证字段含义、symbol 与原始 ID 对照、已知限制。

## 最终报告格式（不超过 500 字）

- 已实现的方法与市场；未实现的及原因
- 步骤 4 发现并修复的问题
- 测试结果（原样贴出失败项；没跑的要明说）
- 需要主流程处理：`bex` 注册行、根包/公共包改动建议、新依赖
- 未经验证的部分（例如没有密钥无法验证的私有接口）

## 非数字货币接入点的统一约定

- **资产类别**：`Market.Asset` 填 `AssetStock/AssetETF/AssetIndex/AssetFuture/AssetForex/AssetCFD/AssetBond`；`Market.Type` 沿用现有取值（股票、外汇现货、债券为 `spot`，期货为 `linear` + `Future=true`）。
- **显示名**：API 提供品种名称时填 `Market.Names`（语言标签 → 名称，`SetName`/`NamesOf`，标签用 `LangZh`/`LangEn`/`LangZhHK`/`LangKo`，一律按场所返回的语言原样写入，不翻译、不跨语言回退）；API 不提供时留空（数字货币以 Base 标识）。
- **所属交易所**：`Market.ExgReal` 填 ISO 10383 MIC（`XNYS`、`XNAS`、`XHKG`、`XSHG`、`XSHE`、`XSHF` 等）；券商即适配器本身。
- **标准 symbol**：
  - 股票/ETF/指数：`代码.市场`，市场为两位后缀：`AAPL.US`、`0700.HK`（港股保留前导零到 4 位）、`600519.SH`、`000001.SZ`、`7203.JP`。`Base`=代码，`Quote`=`Settle`=交易币种。
  - 外汇：`EUR/USD`；CFD：`品种/计价币`（如 `XAU/USD`、`US500/USD`）。
  - 国内期货：沿用 `exchanges/china/` 的规则。
  - 债券：优先 ISIN，没有则用数据源自有代码。
- **债券**：场外交易的债券 `ExgReal` 留空；`Market.Expiry` 填到期日（`Future` 保持 false）。债券的数量与报价口径由 `BondInfo.QtyUnit`（`BondQtyFace` 数量为面值，价格为每 100 面值；`BondQtyBonds` 数量为张数，每张 `FaceValue`）与 `BondInfo.QuoteMode`（`BondQuoteClean` 净价，买方另付应计利息；`BondQuoteDirty` 全价）表达：只有适配器的场所文档明确了口径才填（ustreasury 按美国国债市场惯例填面值与净价），否则留空表示未知，调用方不得假设。
- **期权**：`Market.Option=true`，`Strike`、`OptionType`（`OptionCall`/`OptionPut`）、`Expiry`、`Underlying`（标的原始标识）照常填；行权方式用 `Market.Exercise`（`ExerciseEuropean/American/Bermudan`），交割方式用 `Rules.Delivery`（`DeliveryCash/Physical`）。只有场所文档明确的才填，空为未知（binance/okx/deribit/bybit 期权为欧式、现金交割）。宏观/利率时间序列（如 FRED series）不进 `Markets`，直接按 ID 查询。
- **历史查询**：`since<=0` 表示取最近 `limit` 条，结果一律按时间升序。
- **订单数量与 Cost**：数量单位见下文“字段语义口径”；`Order.Cost = Filled × Average`，与 `Filled` 同单位，**不再乘合约乘数**（手数计价的期货/CFD 名义价值 = `Cost × banexg.SizeMul(market)`，`SizeMul` 对合约市场与 `Market.Asset` 非空的手数计价品种取 `ContractSize`，反向合约恒为 1），`Trade.Cost = Amount × Price` 同理。`FillTracker` 用 Cost 与 Filled 的增量求每笔成交价，依赖这一约定（Cost 为 0 时回退用 `Average`）。反向合约（`Market.Inverse`）例外：`Order/Trade/MyTrade.Cost` 取计价币面值 = `Filled × ContractSize`（与价格无关，未成交为 0），统一用 `banexg.FillCost(market, amount, price)`；`FillTracker` 对反向合约不用 Cost 推价而取 `Average`。
- **数量单位**：股票为股，`Precision.Amount` 是股数步长（1 或碎股步长），**不是每手股数**；整手放 `StockSpec.LotSize`，买入最小量与递增量放 `Rules.MinBuyQty/BuyQtyStep`，零股规则放 `Rules.OddLot`，`Limits.Amount.Min` 是常规（买入）委托的最小量（完整口径见“字段语义口径”第 18 条）。外汇为基础货币单位；期货为手（乘数放 `ContractSize`）。
- **交易时段**：`Market.Sessions`（`[]SessionSpec`）是 `TimeZone` 本地时刻的周期性时段模板：`Kind`（`SessionRegular/Pre/Post/OpenAuc/CloseAuc/Night`）、`Days`（开始于星期几的位集，bit i = `time.Weekday(i)`，0=每个交易日）、`Start/End`（距开始当日本地零点的分钟，跨日则 `End>1440`）。空表示未知或全天交易（看 `ExgInfo.FullDay`）；`SessionNight` 归属下一个交易日（国内期货夜盘），其余归属开始当日；午休把常规时段切成多条 `SessionRegular`。模板只含固定时段，节假日与半日市通过可选接口 `CalendarProvider` 提供，`Market.SessionsOn(date)` 把模板展开为某日的具体时段（UTC 毫秒，夏令时正确），日历实现与调用方共用它，不要手写换算。新适配器的 `ExgReal/TimeZone/Sessions` 用根包 `mic.go`（`MicOf`、`SetMic`）填，不要自写时区与时段常量，表里缺的交易所先核实官网再加。`ExgInfo.NoHoliday/FullDay` 按实际填。
- **可选能力接口**（根包 `asset_*.go`，实现了才加编译断言，没有数据就不要实现）：
  `CalendarProvider`、`CorpActionFetcher`、`AdjFactorFetcher`、`FundamentalsFetcher`、`ConstituentFetcher`、`ContractChainFetcher`、`SettlementFetcher`、`SwapRateFetcher`、`BondInfoFetcher`、`YieldCurveFetcher`。
- **复权**：`FetchOHLCV` 默认返回未复权价；`params[banexg.ParamAdjust]` 取 `AdjPre/AdjPost`。源端能直接给复权价就透传，否则用根包 `AdjFactorsFromActions` + `ApplyAdjust` 本地计算，不要自己再写一套。
- **开平标志**：下单用 `params[banexg.ParamOffset]`，取 `OffsetOpen/OffsetClose/OffsetCloseToday/OffsetCloseYesterday`；返回的订单填 `Order.Offset`（取同一组值），持仓填 `Position.Today`（今仓手数，昨仓 = `Contracts - Today`）。只在有今昨仓区分的场所（上期所/能源中心）填写。
- **股票交易状态**：`Market.Status`（空=正常；`StatusSuspended` 停牌/暂停上市、`StatusDelisting` 退市整理期、`StatusRisk` 风险警示 ST/管理종목），停牌时 `Active=false`；状态以加载品种目录时为准。涨跌停价放 `Ticker.UpperLimit/LowerLimit`。每手股数用 `StockSpec.LotSize`（口径见“字段语义口径”第 18 条）。
- **财报 TTM**：不由适配器提供，根包 `banexg.TTMReports(季度报表, cumulative)` 本地计算（单季口径 `false`，年初至今累计口径 `true`）；适配器的 `FetchFinReports` 可在 `period="ttm"` 时调用它。
- **默认有效期**：下单未指定 `timeInForce` 时用 `e.PopTif(args, market)`（或 `e.DefaultTif(market)`）：股票/ETF/期货为 `DAY`，其余为 `e.TimeInForce`（默认 GTC）；选项 `TimeInForce` 显式设置时优先。不要在适配器里自写“空则 DAY”。
- **品种目录的区分**：改变目录内容的选项（品种子集、含退市等）写入 `Exchange.MarketsKey`，不要改 `Name`。
- **市场表读取**：`e.Markets` 只在加载与 `AddMarkets` 时整体替换，读取用 `e.GetMarkets()`（不可写的快照）；按需追加品种用 `e.AddMarkets(...)`，不要直接写 `e.Markets`/`e.MarketsById`。
- **市场特有订单类型**（MOO/MOC、港股竞价单/增强限价单、盘前盘后标志等）走 `params`，键名写进 readme；不支持时返回明确错误，不要静默降级。
- **只读数据源**：只实现它真实具备的行情能力接口及相关可选接口，不写任何交易与账户方法。
- **认证需人工步骤的券商**（OAuth 浏览器授权等）：适配器只接收已取得的 token/refresh token，实现自动刷新；获取步骤写进 readme。

## 字段语义口径（上层不分场所使用，所有适配器必须一致）

1. **数量单位**：`Order.Amount/Filled/Remaining`、`Trade/MyTrade.Amount`、`Position.Contracts`、订单簿档位数量、`Ticker.BidVolume/AskVolume`，在数字货币现货与合约市场一律是**基础资产单位**。`Market.ContractSize` 表示“一张=多少基础资产”，适配器下单时把基础单位换成张数（`PrecAmount` 取整，用 `banexg.SizeMul`），解析响应与推送时换回来，下单与查回必须对称。**期权同样适用，且所有场所一致**（含币本位期权）：数量是标的基础币数量，价格是**每 1 基础币**的权利金（按张报价的场所要同时换算价格，如 binance DOGE 期权一张 1000 DOGE），`Cost = 数量 × 价格`，`ContractSize` 是场所一张对应的基础币数量（原生就按币下单的场所为 1），只供适配器换算，调用方不再乘。两类例外保持场所自身的数量单位（期权不属于任一类）：
   - **反向合约**（`Market.Inverse` 的期货与永续，面值以计价币计）：数量是张数，`ContractSize` 是每张的计价币面值，名义价值（计价币）= 张数 × `ContractSize`。
   - **手/股/份计价的品种**（`Market.Asset` 非空：国内期货、tradovate、zerodha F&O、ig CFD、股票、外汇手数等）：数量就是手/股/份/场所单位，不换算；`ContractSize` 是合约乘数（一手对应多少基础单位，股票为 1），名义价值 = 数量 × `ContractSize` × 价格。
   **成交量统计**（`Kline`、`Ticker.BaseVolume/QuoteVolume`，REST/推送/归档同一口径）不适用上述反向合约例外：
   - `Kline.Volume/BuyVolume`、`Ticker.BaseVolume` 是**基础资产数量**（币数），反向合约也是币数而非张数；合约张数按 `ContractSize` 换算。手数计价品种保持场所单位。
   - `Kline.Quote`、`Ticker.QuoteVolume` 是**计价币成交额**（期权为权利金成交额，计价同价格）；反向合约为面值成交额 = 张数 × `ContractSize`。0 表示场所不提供，不得拿别的字段顶替。当前 K 线 `Quote` 恒为 0 的：coinbase、cryptocom、ctrader、databento、eodhd、extended、hyperliquid、ig、oanda、pacifica、saxo、tqsdk、tradovate、ustreasury、webull、zerodha 全部，bingx、kraken 的合约，backpack 的推送 K 线，以及 mark/index 等价格类 K 线。
   - 反向合约场所只给张数/面值、不给币数时（gate、kucoin 的 K 线），`Volume` 用 `banexg.EstBaseVolume` 估算（面值 ÷ (高+低+收)/3），是估计值。
   - 订单簿档位、`Ticker.BidVolume/AskVolume`、`Trade.Amount` 按下单数量口径（反向合约为张数）；故反向合约 `ΣTrade.Cost = Kline.Quote`，`Σ(Cost/Price) = Kline.Volume`。
2. **Cost**：`Order.Cost = Filled × Average`，`Trade.Cost = Amount × Price`，与数量同单位，不含合约乘数（反向合约的 Cost 例外：计价币面值 `Filled × ContractSize`，用 `banexg.FillCost`，见 `order.go` 的 Order 注释；bitget 的币本位合约数量是币个数、`ContractSize=1`，不属于该例外，且目录已为空）。
3. **手续费**：`Fee.Cost` 正数为支付，负数为返佣（maker rebate）；交易所返回负数表示扣费的由适配器取反。`Fee.Currency` 尽量填实际扣费币种。
4. **持仓方向**：双向（对冲）模式 `Order.PositionSide`/`MyTrade.PosSide` 为 `PosSideLong/PosSideShort`；单向（净持仓）模式统一为 `PosSideBoth`（`"both"`，okx/bitget 的 `"net"` 等转换而来，下单请求侧再按场所要求转回）。`Position.Side` 永远是实际方向 long/short（净持仓由数量正负得出，`Position.Contracts` 取绝对值），`Position.Hedged` 表示是否双向模式。
5. **涨跌幅**：`Ticker.Change = Last - PreviousClose`，`Ticker.Percentage = Change / PreviousClose × 100`（百分数，5 表示 5%）。`PreviousClose` 是前收盘价：24h 滚动行情的品种为 24 小时前价格（此时与 `Open` 相同），有昨收的品种（股票、期货）为昨收，期货的昨结算价另放 `PrevSettle`。
6. **时间戳**：`Order/Trade/Position/Ticker/Kline/FundingRate` 的时间戳一律是 UTC 毫秒。
7. **下单选项**：`CreateOrder` 的标准选项（clientOrderId、timeInForce、postOnly、reduceOnly、触发价/止盈止损、cost、positionSide、offset）用根包 `e.ParseOrderOpts(args, market, supported)` 一次取出，`supported` 是适配器自己支持的 `banexg.OrdXxx` 位集（另有触发源/方向、追踪、止损止盈距离、slippage、priceBound、STP、tag、comment、closePosition）；传入了不支持的选项（非零值）统一返回 `CodeNotSupport` 并写明键名，类型错误返回 `CodeParamInvalid`，不再各自静默忽略或 panic。未传 timeInForce 且支持时取 `DefaultTif(market)`。场所特有的键仍留在 `args` 里由适配器处理。
8. **`FillTracker`**：只在订单终态时清理记录；超过 1024 条后，24 小时未更新的记录会在下次写入时被淘汰（防止永不到终态的订单让内存增长）。
9. **Market 扩展字段**：`Ticks`（分段价位表，按 `Upto` 升序，最后一档 `Upto=0`；非空时 `PrecPrice` 按所在档取整，`TickAt(price)` 取价位，空则用 `Precision.Price`）；`MarginRate` 为小数（0.05=5%），0=未知；`Underlying` 期权填标的原始标识、期货与 `Product` 相同（见第 15 条）；类别专属数据放 `Stock/FutureSpec/Forex/Bond` 子结构（只对该类别非 nil）；`Status=StatusCloseOnly` 表示只能平仓，`Active` 仍为 true。
10. **持仓/账户/行情补充字段**：`Position.Frozen` 是不可平/不可卖数量（T+1 在途、挂单占用），可卖=`Contracts-Frozen`，不提供为 0（视为全部可卖）；`Position.Currency` 空=该市场的 Quote/Settle；`Position.OpenTime` 0=未知；`Asset.Equity/Margin/MarginFree/BuyingPower` 是保证金/券商账户的精确口径，不提供为 0，`Free/Used/Total` 含义不变；**余额恒等式** `Free + Used = Total`：`Total` 是权益（衍生品账户含未实现盈亏），`UPol` 是 `Total` 里已含的未实现盈亏（场所不报告为 0，现金部分即 `Total - UPol`），`Free` 是可用数，`Used` 是两者之差（仓位与挂单的初始保证金、冻结、场所不让用的浮盈浮亏），用 `Asset.UsedFromTotal()` 计算，不要拿维持保证金当 `Used`；唯一例外是跨币种抵押使 `Free > Total`，此时 `Used` 为场所的占用保证金；`Ticker.Status` 空=正常交易；`Order.Session`（空=只在常规时段）、`Order.ExpireTime`（GTD 到期，UTC 毫秒，0=无）。
11. **下单补充参数**（经 `ParseOrderOpts` 取出，位 `OrdSession/OrdGTD/OrdPosID`）：`ParamSession` 取 `OrdSessionRegular("")/OrdSessionExt("ext")/OrdSessionNight("night")/OrdSessionAll("all")`；`ParamGoodTillDate` 是 UTC 毫秒（int64，int/float64 也接受），只到日期的场所由适配器按市场时区取日期；`ParamPositionId` 指定外汇/CFD 逐笔持仓要平仓或挂保护单的持仓/成交 ID；`ParamTrailingDistance` 是追踪止损的绝对价差（价格单位），百分比仍用 `ParamCallbackRate`。
12. **交易规则 `Market.Rules`（`*TradeRules`，`market_rules.go`）**：上层不得按场所名写分支，市场差异都在这里按品种表达。零值一律表示“未知”，与“无限制”可区分：标志位用 `Tri`（`TriUnknown/TriYes/TriNo`），模式用字符串（空=未知，另有显式的 `none` 常量），0 有意义的计数用指针（`banexg.Days(n)`，nil=未知）。字段：`SellLockDays`（T+N，0=T+0）、`ShortSell`（普通卖单能否开空）、`PriceLimit` + `LimitUpPct/LimitDownPct`（是否有涨跌停及规则幅度；当日涨跌停价是数据：`Ticker.UpperLimit/LowerLimit`、可选接口 `PriceLimitFetcher`）、`OddLot`（`OddLotNone/CloseAll/Sell/Any`）、`MinBuyQty/BuyQtyStep`（买入最小量与递增量，科创板 200+1、北交所 100+1）、`CloseMode`（`CloseModeNone/TodayFlag/FIFO/TodayFirst/Flag`）、`SettleDays`（资金交收 T+N）、`Delivery`（`DeliveryCash/Physical`）、`StampDuty/TransferFee`（`TriNo`=豁免）。适配器只填场所 API 给出的事实；上市交易所的公开规则放根包 `exchange_rules.go`（`ExchangeRules`，按 MIC/资产/板块/品种，带出处），加载市场时根包自动 `ApplyExchangeRules`（适配器已填的优先），所以适配器只需填对 `ExgReal`、`Asset`、`StockSpec.Board`（A 股用 `CNBoardOf`）、`Product`。不确定就留空，禁止猜。
13. **费用 `Market.FeeSpec`（`*FeeSpec`）**：`Maker/Taker` 继续可用；`FeeSpec.RatesKnown=true` 表示 `Maker/Taker` 是场所给出的值（0 即免费），否则 0=未知，统一用 `Market.MakerTaker()` 读取。`Items []FeeItem` 是结构化组件：`Type`（`FeeCommission/Exchange/Tax/Transfer/Regulatory/Clearing/Other`）、`Basis`（`FeeBasisNotional` 按成交额比例、`FeeBasisUnit` 每基础单位、`FeeBasisContract` 每张/手、`FeeBasisOrder` 每单）、`Side`、`Rate`（开仓及默认）、`Close`/`CloseToday`/`Maker`（指针，nil=来源不区分，`RateOf(offset)` 取值）、`Min/Max`、`Currency`；`Source` 说明是交易所标准（`FeeSourceExchange`，不含券商加收）、账户实际（`FeeSourceAccount`）还是场所默认表（`FeeSourceVenue`）。只有费率已知才列组件，所以组件里的 0 是真的 0。
14. **保证金 `Market.MarginSpec`（`*MarginSpec`）**：`InitLong/InitShort/MaintLong/MaintShort`（占名义价值的比例）、`InitLongAmt/InitShortAmt/MaintLongAmt/MaintShortAmt`（每张金额，`Currency`）、`Source`；全部 0=未知。`Market.MarginRate` 仍是单一的初始保证金率（多空不同时取多头）。
15. **上市交易所与品种根**：`ExgReal` 一律是上市交易所的 ISO 10383 MIC（`XSGE`、`XZCE`、`XKOS`、`XNAS`…），所有适配器一致，读取用 `Market.ListingMIC()`；场所 API 给交易所代码的，用 `banexg.ExchangeMIC(code)` / `FutureExchangeOf(code).MIC` / `mic.go` 换成 MIC 后再填，表里没有的交易所先对照 ISO 10383 登记表核实再加。无上市交易所（场外外汇/CFD、加密、指数公司自编指数）留空，不编造 MIC：指数只有在由交易所以自己的代码发布时才填该交易所（tushare 的 `.SH`/`.SZ` 指数、zerodha 的 NSE/BSE 指数），券商行情里的指数（longbridge、tiger）与指数公司的指数（tushare `.CSI`）为空。这类品种若跟随某交易所的节假日，填 `Market.Calendar`（MIC），读取用 `CalendarMIC()`；上市分部与主所共用日历的也填（kis 的 KOSDAQ：`ExgReal=XKOS`、`Calendar=XKRX`）。`Market.Product` 是衍生品的品种根，取上市交易所自己的写法（`rb`、`CF`、`IF`、`ES`、加密合约为 `Base`），各适配器一致，期权为其标的期货/指数族的品种根。`Market.Underlying`：交易所上市的期货（`Asset` 非空、非期权）与 `Product` 是同一个字符串；期权是标的（合约/指数/现货）的场所原始标识（各场所写法不同）；加密合约是场所给出的标的/指数标识（okx `uly`），没有则为空。按品种做键一律用 `Product`。
16. **`CalendarProvider` 约定**（完整条文在 `asset_session.go` 接口注释）：`market` 为标准 symbol、MIC 或适配器自己用作 `ExgReal` 的交易所代码，不认识就报错；返回 `[date(startMS), date(endMS)]`（日历时区，含两端）内的交易日，升序去重；每日时段按 `Start` 升序、`End > Start`、同类不重叠不相接；时段列在其结算所属的交易日下（`SessionNight` 排在当日日盘之前，其余类型落在当日自然日内，跨零点的在零点切开）；交易所不开的夜盘（国内期货节前夜盘）不列；要么每天都有时段，要么都没有（只知道日期的来源返回纯日期，由调用方用 `ExpandSessions` 展开模板）；只返回来源真正知道的日期，知识范围有限的来源实现 `CalendarSpanProvider`，范围外不得按普通工作日作答。实现时在返回前调用 `banexg.NormCalendar(days, loc)`（排序、合并、零点切分并校验，不合约定直接报错），由“日期 + 时段模板”生成的用 `banexg.ExpandSessions`；测试里对结果跑 `banexg.CheckCalendar`。
17. **财报字段 `FinReport.Items`**：标准字段名见 `fin_dict.go`（`Fin*` 常量：利润表/资产负债表/现金流量表/估值）。口径：金额为 `Currency` 的元（不是千/百万/万），股数为股，比率/收益率为小数，倍数为普通数；利润表的成本费用为正数，现金流量表流入为正、流出为负。适配器用 `map[string]banexg.FinField`（来源字段 → 标准名 + 换算系数）经 `banexg.StdFinItems` 映射，未映射字段保留来源小写字段名与来源单位；映射表写进适配器 readme，只映射含义与符号确定的字段。
18. **股票数量口径（所有股票适配器一致，`asset_equity.go` 的 `StockSpec` 注释为准）**：数量单位是股。`Precision.Amount` 是任何委托与持仓数量的股数步长（1，或碎股步长）；只有场所明确“不存在非整手数量”（`Rules.OddLot = OddLotNone`，如 saxo 的 `OddLotsNotAllowed`）时才等于每手股数。`StockSpec.LotSize` 是整手（港股各股不同、A 股 100；1 = 最小量以上任意整数股：美股、韩股、科创板、北交所）。`Rules.MinBuyQty/BuyQtyStep` 是买入最小量与递增量（科创板 200+1）；适配器与交易所公开规则都没给且 `LotSize > 1` 时，根包在加载时把两者都填为 `LotSize`（`OddLot = OddLotAny` 的品种除外）。`Rules.OddLot` 说明非整手数量怎么交易，空=未知（按只能整手处理）。`Limits.Amount.Min` 是常规委托的最小量（整手或板块最小量），`OddLot` 允许的零股卖出可以更小。场所只收整手的委托，适配器用 `market.CheckBoardLot(amount)` 拒绝而不是取整（场所的零股订单类型不检查）。
19. **币种**：`Quote`/`Settle` 是品种报价与盈亏结算的币种（来自场所数据或交易所事实，不猜）：国内期货 `CNY`，A 股取 `curr_type`（B 股为 USD/HKD），外汇/CFD 现货的 `Settle` = 报价币（账户再折算成自己的本位币），加密现货 `Settle` 为空。`Fee.Currency`、余额、盈亏据此带真实币种。
20. **中性提示参数**（`params.go`）：`ParamQuoteOnly`（`FetchTickers` 只要最优买卖价）、`ParamSettledCash`（`FetchBalance` 把已结算钱包现金作为 `Total`，不含浮盈/保证金权益）、`ParamUpdateSpeed`（`Watch*` 期望的最长推送间隔，毫秒）。调用方可以对任何场所传，有对应行为的适配器 `PopMapVal` 取走并实现，其余场所由 REST 流水线在签名前删除，不会发给场所。新增这类参数时加入 `hintParams`。
