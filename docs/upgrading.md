# 升级指南（相对上一发布版本）

本次重构**不保留向后兼容**。各场所的完整选项、参数、凭证字段与能力，用 `bex.Describe(name)`（无需凭证）查询。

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

- 数字货币数量一律为基础资产单位（反向合约为张数；手/股计价品种为场所单位）。okx 线性合约与期权的数量精度和最小量随之换算。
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


## 9. 公共行情与下单的口径

### K 线价格类型（破坏性）

- 唯一参数名是 `params["priceType"]`（`banexg.ParamPriceType`），取值 `mark`、`index`、`premiumIndex`（别名 `premium`、`premium_index`）；空或 `last` 为成交 K 线。
- 旧键 `price` 返回 `CodeParamInvalid`，不会被静默忽略。
- 场所没有对应序列时返回 `CodeNotSupport` 且不发请求；成交 K 线不会冒充其他序列。价格类 K 线的 `Volume`/`Quote` 恒为 0。

### 资金费历史

- 结果按时间升序。`since>0`：从第一条 `>= since` 的记录开始；`limit<=0` 取到 `until`（缺省当前）的全部记录，`limit>0` 取最早的 `limit` 条。`since<=0`：最新的 `limit` 条。
- Paradex 带 `since` 时每个 8 小时结算周期取一条（来自 v2 市场概况历史，单次请求最多 5000 个周期）。

### 历史数据的保留期

场所只保留有限历史时，早于保留期的 `since` 返回保留范围内最早的数据而不是报错（回补不中断），调用方按首条时间判断缺口：Kraken 现货 720 根、HTX 现货 2000 根（合约 mark/index/premiumIndex K 线同样仅最新 2000 根）、Hyperliquid 5000 根、Gate 10000 根 K 线与 180 天资金费、OKX/Bitget 资金费约 3 个月。

### 日线起点与被污染的价格序列（需要重新下载）

本库无法修复已落库的数据。下表中的旧数据应删除并重新下载；代码中用 `banexg.KlineRevisions(exgID)` 查询同一张表，`KlineRevision.Affects(market, timeframe, priceType)` 判断某条序列是否受影响，`banexg.MisalignedKline(timeframe, openMS)` 识别起点错位的成交 K 线。当前起点：不足一天的周期在 UTC 整倍数上，日及以上在 UTC 00:00。

| 场所 | 市场 | 周期 | 旧起点 → 新起点（UTC） | 生效版本 |
|---|---|---|---|---|
| bitget | 现货、合约 | 6h、12h | 04:00 起的网格 → 00:00 起 | v1.0.2 |
| bitget | 现货、合约 | 1d、3d、1w、1M | 前一日 16:00 → 00:00 | v1.0.2 |
| htx | 现货、合约 | 1d、1w（仅现货）、1M | 前一日 16:00 → 00:00 | v1.0.5 之后 |
| deribit | 全部 | 3h、6h | 02:00 起的网格 → 00:00 起 | v1.0.5 之后 |
| deribit | 全部 | 12h、1d | 08:00 起的网格 → 00:00 起 | v1.0.5 之后 |
| bingx | 现货 | 1M（5 天以前的） | 上月末 16:00 → 当月 1 日 00:00 | v1.0.5 之后（此前的发布版本读不到这段历史） |

价格序列：直到 v1.0.5，bingx、coinbase、cryptocom、deribit、dydx、edgex、grvt、htx、hyperliquid、kucoin、lighter、mexc、pacifica、paradex 忽略 `priceType`，`mark`/`index`/`premiumIndex` 请求返回的是成交 K 线，存下的这些序列应整段删除。另外，用旧键 `price`（而不是 `banexg.ParamPriceType`）请求的调用方在**所有场所**拿到的都是成交 K 线。

### 行情时间（`Ticker.TimeStamp`）

`TimeStamp` 优先取场所给出的时间（Bybit 为应答 `time`，HTX 现货列表为外层 `ts`，KuCoin 合约为 `allTickers` 的 `ts`）。场所在行情应答里不给时间时，取读取时的本地时间，此时“时间戳的年龄”只表示应答的年龄，不代表最后成交的年龄：Gate、Backpack、Coinbase、Kraken 现货、Binance 现货 `bookTicker`、Hyperliquid、Lighter、dYdX（未取到最新成交时）、Extended、IG、KIS；Alpaca、Massive、Webull、Tiger、Zerodha、BingX 仅在应答缺字段时回退本地时间。

### 下单与推送

- Binance/Aster 期权订单走 eapi；期权不支持的参数返回 `CodeNotSupport`。
- Binance 期权订单应答按 eapi 文档解析（数量、价格、手续费为字符串或数字，撤单应答用 `createDate`）；订单数量与价格按合约张计。
- Bybit 合约的平仓单（`reduceOnly`，或双向持仓下卖 `long`/买 `short`）带单个 `stopLossPrice`/`takeProfitPrice` 时成为条件单本身，两者同时给出拒绝；非平仓单上的价格仍是附带的止盈止损。现货不支持 `reduceOnly`。
- Bybit 现货（含杠杆现货）市价单不支持附带止盈止损（官方只文档化限价单）：带 `takeProfitPrice`/`stopLossPrice` 或原生 `takeProfit`/`stopLoss`/`tpOrderType`/`slOrderType`/`tpLimitPrice`/`slLimitPrice` 时返回 `CodeNotSupport`，不发请求。改用限价单附带，或另下条件单。
- Bybit 期权不支持条件单（stop/take_profit 类型与 `triggerPrice` 返回 `CodeNotSupport`）。
- Bybit 单向持仓账户收到带 `positionSide` 的平仓单时，以 `positionIdx=0` 加 `reduceOnly` 重发。
- Binance 期权只接受 `limit` 订单。
- Bybit 期权没有 K 线推送（`CodeNotSupport`）；成交推送只含已订阅的合约。

## 10. 时间同步、账户凭证与币种精度

### 币种精度（破坏性）

- `Currency.Precision` 一律为小数位数（`PrecMode=DecimalPlace`）：固定 8 位，场所币种列表给出更细精度时用之，上限 18；不再从市场精度推断，因此与市场加载顺序无关。
- 由 `Currency.Precision` 派生并已持久化的值（如 banbot 的 `money_scale`）与旧版本不同。**已持久化的小数位继续有效，不要按新值改写或舍入**：旧值来自市场精度，可能比 8 更细（按 8 舍入会丢金额），也可能更粗，且部分场所两次加载结果不同，无法由本库重新推算。调用方：
  1. 打开已有账本时，按结算币取账本里存的小数位（同一币种多个值取最大），用 `Currency.LedgerDecimals(stored)` 作为该币种下所有品种（含新增品种）的小数位；
  2. 没有账本记录时传 `-1`，取当前精度；
  3. 与配置中声明值、已存描述的一致性比较都在套用上述结果之后进行。

  需要统一到 8 位时只能把更粗的值放大（无损），不能把更细的值缩小。

下表是用线上公开市场数据对比旧规则（v1.0.1，无密钥）与现规则得到的变化（2026-12）：

| 场所 | 市场 | 旧小数位 → 新（仅列有变化的结算/计价币） |
|---|---|---|
| binance | spot | BIDR,BVND,IDR,IDRT: 2→8 |
| binance | option | USDT: 2→8 |
| bybit | spot | BTC: 11→8；USDT: 13→8；PLN: 6→8；AED,RLUSD,USD,USD1,USDE,USDG,XUSD: 7→8；ETH,EUR,USDC: 9→8 |
| bybit | linear | USDC: 7→8 |
| bybit | inverse | AAVE,ADA,AVAX,BCH,BTC,DOGE,DOT,ETH,HYPE,LINK,LTC,MNT,NEAR,SOL,SUI,UNI,XLM,XRP: 0→8 |
| bybit | option | USDT: 5→8 |
| okx | spot | EUR,USDC,USDT: 12→8；BRL1: 3→8；AED,PLN: 4→8；AUD,SGD,USD: 5→8；SOL: 7→8；BRL,BTC: 9→8 |
| okx | linear | USDT: 无（币种缺失）→8 |
| okx | inverse | ADA,BCH,BTC,DOGE,DOT,ETC,ETH,FIL,HYPE,LINK,LTC,SOL,SUI,UNI,XRP: 无（币种缺失）→8 |
| okx | option | BTC,ETH,USD: 无（币种缺失）→8 |
| gate | spot | USD,USDC: 10→8；ETH: 11→8；BTC,USDT: 14→8；RLUSD: 4→8；GUSD: 5→8；USD1: 7→8 |
| gate | linear | USDT: 11→8 |
| gate | inverse | BTC: 0→8 |
| bitget | spot | USDT: 13→8；U,USDE: 2→8；RLUSD,SOL: 4→8；EUR,USD,USD1: 5→8；USDC: 9→8 |
| bitget | linear | USDC,USDT: 10→8 |
| kucoin | spot | ETH: 10→8；BTC,USDT: 12→8；USDG: 2→8；EUR: 4→8；KCS,USD1: 6→8；TRX,USDC: 9→8 |
| kucoin | linear | USDT: 10→8；USDC: 4→8 |
| kucoin | inverse | BTC,ETH,SOL,XRP: 0→8 |
| htx | spot | USDC,USDD: 10→8；ETH,HT: 12→8；BTC,USDT: 14→8；GBP,RUB,UAH: 2→8；BRL,TRY: 3→8；EUR,EUROC,KGST,PYUSD,TRX,USD1: 4→8；USTC: 5→8；HUSD,TUSD: 6→8 |
| htx | linear | USDT: 10→8 |
| htx | inverse | BTC,DOGE,ETH,TRX,XRP: 0→8 |
| mexc | spot | BTC: 10→8；USDC: 13→8；USDT: 14→8；EUR: 9→8 |
| mexc | linear | USDT: 11→8；USD1: 5→8；USDC: 9→8 |
| mexc | inverse | ADA,AVAX,BTC,DOGE,ETH,LINK,LTC,SOL,SUI,XRP: 0→8 |
| bingx | spot | USDT: 16→8；WHALES: 3→8；DOG,ETH,L3,ZKL: 4→8；BTC: 6→8 |
| bingx | linear | USDC: 7→8 |
| kraken | spot | BTC: 10 或 8（两次运行不同）→8；EUR,USD: 11→8；USD1: 2→8；EUROP: 2 或 5（两次运行不同）→8；AUSD,EURC: 2 或 8（两次运行不同）→8；AED,JPY: 3→8；DAI: 3 或 8（两次运行不同）→8；CHF,RLUSD,USDD,USDQ,USDR: 5→8；EURCV,FIDD,PYUSD,SOFID: 5 或 2（两次运行不同）→8；CAD,GBP,USDC,USDT: 9→8；AUD: 9 或 8（两次运行不同）→8 |
| kraken | linear | USD: 11→8 |
| coinbase | spot | AUD,BRL,CAD,SGD: 4→8；INR: 5→8 |
| cryptocom | spot | USD: 11→8；BTC: 14→8；CRO,PYUSD: 2→8；EUR: 6→8；USDT: 9→8 |
| cryptocom | linear | USD: 11→8 |
| deribit | spot | USDE: 1→8；USDT: 4→8 |
| deribit | inverse | ETH: 0→8；BTC: 不可用→8 |
| deribit | option | ETH: 1→8；BTC: 2→8；USDC: 不可用→8 |
| backpack | spot | USDC: 9→8 |
| backpack | linear | USDC: 7→8 |
| hyperliquid | spot | USDE: 6→8；USDH,USDT0: 7→8 |
| hyperliquid | linear | USDC: 6→8 |
| lighter | spot | USDC: 6→8 |
| paradex | linear | USDC: 无（币种缺失）→8 |
| extended | linear | USD: 6→8 |
| grvt | linear | USDT: 7→8 |
| edgex | linear | USDC: 7→8 |
| pacifica | spot | USDC: 2→8 |
| pacifica | linear | USDC: 6→8 |
| dydx | linear | USDC: 5→8 |

### 服务器时间

- 私有请求、签名、nonce 与过期时间使用 `VenueMilliSeconds()`（本地时间加测得的偏移）；`MilliSeconds()` 仍是本地时间。偏移每 10 分钟及被拒时重测，`ClockOffset()` 可读，`Options["TimeSync"]=false` 关闭。
- 实现 `ServerClockFetcher` 的场所：Binance、Aster、OKX、Bybit、KuCoin、HTX、MEXC、Deribit、GRVT、Backpack、Coinbase、Kraken、Gate、Bitget、BingX、Lighter、Paradex、edgeX、dYdX、Hyperliquid（未成文接口）。
- 时间类拒绝返回新错误码 `errs.CodeClockSkew`（只读请求自动重签一次，交易请求不重发）。Crypto.com、Pacifica、Extended 没有时间接口，只返回该错误。
- SDK 用本地时间打戳的订单簿置 `LocalStamp=true`。
- 测量取 3 次采样的中位数并按往返时间的一半补偿。以下结果不采信，继续用上一次可信偏移（从未测到则用本机时间）：报错或无法解析、不像时间的值（秒、零、2020 年以前或 2100 年以后）、时间倒退、采样彼此不一致、偏移超过 24 小时；偏移或其变化超过 30 秒须第二轮采样确认。
- 只有实例的第一次测量会被等待（上限 5 秒且不超过调用方的 context），之后都在后台进行。撤单、`reduceOnly`/`closePosition` 请求从不等待测量；自定义撤单路径可先调 `HurryClock()`。
- 需要确认偏移可信时调用 `SyncClock(ctx)`：没有可信偏移返回 `errs.CodeClockSkew` 及原因。普通请求不会因此失败。
- `ServerTimeBy` 读到不像毫秒时间的值返回 `CodeInvalidResponse`。

### 账户凭证

- Hyperliquid `VaultAddress`、Pacifica `ApiConfigKey`、edgeX 钱包按账户条目读取（其次顶层选项）；`AccountOpt(accID, key)` 为通用读取方式。
- `ParamDoc` 新增 `Required`（私有接口必填）与 `Markets`（限定市场类型），界面应据此提示必填项。
