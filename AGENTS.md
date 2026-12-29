## 项目概述

BanExg 是一个用Go语言开发的多市场统一SDK类库，为加密货币、股票、外汇、期货、债券提供统一的API接口。已注册的场所见 `bex/entrys.go`，进度、各场所的验证状态与待办见 `docs/exg_roadmap.md`；新增场所必须按 `docs/exg_workflow.md` 的固定流程执行。项目描述见 `docs/contribute.md`，破坏性变更见 `docs/upgrading.md`。

接口是一片"森林"（`intf.go`、`asset_*.go`）：根接口 `Venue` 所有场所都实现；能力拆成小接口（如 `OHLCVFetcher`、`OrderTrader`、`CalendarProvider`、`ContractChainFetcher`、`GreeksFetcher`），再组合成 `DataSource` ⊂ `TradingVenue` ⊂ `SpotExchange`（没有更大的全能接口，衍生品能力 `PositionFetcher`、`OrderEditor`、`LeverageManager`、`FundingFetcher` 等各自断言）。市场与币种目录（`AllMarkets`、`CurrencyByCode`）属于 `Venue`。适配器只实现自己真正支持的方法，不写返回 NotSupport 的桩；调用方用类型断言、`banexg.As[T]` 或 `bex.NewAs[T]` 获取能力。

## 一、文件组织

```
banexg/                    # 根包 = 核心，按主题分文件
├── intf.go、asset_*.go    # 能力接口与各资产类别的数据结构
├── exchange*.go           # Exchange 基础结构、钩子与初始化
├── rest*.go               # HTTP 请求、重试、REST 流水线与错误映射
├── websocket.go、ws_*.go、stream_hooks.go   # 流式连接
├── markets_*.go、market.go、order*.go、account*.go、params.go、options.go 等
├── exchanges/<name>/      # 适配器
├── bex/                   # 场所注册与发现（New/NewAs/Describe/Supports/Find）
├── onchain/               # 链上场所共用：钱包、签名、stark/
├── banexgtest/            # 适配器测试脚手架
└── utils/ errs/ log/ docs/
```

* docs/github.md: PR合并原则

## 二、不可违反的规则

### 下单安全
- 下单类请求（`Entry.Risky`）在网络错误、超时、408、5xx 后**绝不重发**，返回 `CodeExecutionUnknown`；只有限频等能证明未执行的情况才重试。REST 流水线中 `Auth: true` 的非 GET 端点自动视为 Risky；自写 `Sign`、ws/RPC 下单要自行标记，并检查 `CheckNoTrade`。`CreateOrder` 用 `banexg.OrderSend`（`defer Check`、发送前 `Mark`），结果未知时带出 client order id。
- 时间戳与 nonce 不用 `time.Now()`：发给交易所签名/校验的用 `e.VenueMilliSeconds()`（流水线中为 `r.TS`，已按服务器时间校正），本地记录用 `e.MilliSeconds()`（订单簿用本地时间时置 `LocalStamp`）。有公开时间接口的适配器实现 `FetchServerTime`，时间类拒绝码登记到 `ClockRejects`。

### 订单语义（真实资金）
- `take_profit_*` 一定是止盈触发，`stop_*` 一定是止损触发；方向由 side+类型推导，除非用户给了 `triggerDirection`。
- 触发价绝不静默丢弃；`*_market` 不发限价；`limit`/`*_limit` 必须有价格。
- `postOnly`/`reduceOnly`/`positionSide` 绝不静默变成另一种订单；无法确认场所用哪个原生字段时返回 NotSupport，不猜。
- 改名或删除的参数键返回 `CodeParamInvalid`（`banexg.RejectRenamed`），不静默忽略。
- 每个修复配一个断言原生请求内容的测试。

### 复用公共实现，不要复制
- 下单选项只用 `e.ParseOrderOpts`（触发价用 `TypeTriggers`/`OneTrigger`，校验用 `CheckLimitPrice`/`CheckReduceSide`）。
- REST 用 `Exchange.Auth`/`Unwrap`/`Split` + `banexg.RequestItem/RequestList`，错误码用 `banexg.ErrMap`；网关/RPC 类场所才自写 `Sign`。
- 参数、解码、缓存、分页等用 `utils`；订阅、登录、重连等用根包 ws 辅助；完整清单见 `docs/exg_workflow.md` 第 5 步。
- 统一的参数名（`Param*`）、选项名（`Opt*`）、订单类型和错误码优先于场所私有命名。

### 场所声明
- `New` 中设置 `exg.Self = exg`（`HasApi` 由实现的方法推导，`Has` 只写按市场的例外）。
- 用 `Exchange.Spec` 声明场所私有的选项与参数（`bex.Describe` 输出），与代码保持一致。
- `TimeFrames` 写完整支持列表。

### 签名测试
- 改动签名或请求构造前，必须有固定签名请求（URL、查询顺序、body、请求头、签名）的 golden 测试（`golden_test.go`/`sign_test.go`）；没有就先用现有代码补上，重构后保持其不变。不得为了通过而削弱或删除测试。

## 三、添加新接口
1. 在 `exchanges/<name>/entry.go` 的 `Apis` 添加定义
2. 在 `data.go` 添加 `MethodXXX` 常量
3. 在对应的 `biz*.go` 实现业务逻辑
4. 在 `types.go` 添加返回数据类型定义


## AI准则
- 严格遵守DRY准则，Dont Repeat Yourself，添加新代码前检查是否已有相似代码，有则提取为子函数
- 始终用最少的代码完成任务，只生成当前需要的核心代码，不要过度设计，不要提前生成以后可能需要的代码。
