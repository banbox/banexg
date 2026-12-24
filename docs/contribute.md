## 项目概述

BanExg 是多市场统一SDK：加密货币（CEX/DEX）、股票、期货、外汇、债券与数据源，经标准接口屏蔽各场所差异。已注册场所见 `bex/entrys.go`。

## 一、架构

### 1.1 文件组织
```
banexg/
├── intf.go、asset_*.go     # Venue根接口、能力接口、组合接口、资产类别结构
├── exchange_types.go       # Exchange基础结构与钩子
├── exchange.go             # Init、主机、时间周期
├── rest.go、rest_pipeline.go   # 请求/重试/缓存；Auth/Unwrap流水线、ErrMap
├── websocket.go、ws_*.go、stream_hooks.go   # WS连接、订阅、登录、RPC、回放
├── markets_cache.go、markets_lookup.go、market.go
├── order.go、order_opts.go、order_event.go、client_order.go、fills.go
├── account.go、params.go、options.go、consts.go、precision_fee.go、quote.go、orderbook.go、derivatives.go
├── capability.go、describe.go
├── exchanges/<name>/       # entry.go(New/Apis/Hosts/Spec) data.go types.go biz*.go ws*.go errors.go
├── bex/                    # 注册与发现
├── onchain/                # 钱包、Keccak256、EIP-712、base58、stark
├── banexgtest/             # HTTP桩、假WS、夹具、live门控
└── utils/ errs/ log/
```

### 1.2 分层
接口层（能力接口）→ 业务层（根包通用逻辑）→ 适配层（`exchanges/<name>/`）→ 基础层（`utils`/`errs`/`log`）。

## 二、核心类型

### 2.1 Venue与能力接口
所有场所实现 `Venue`（信息、市场目录与精度/手续费、原始 `Call`、录制回放、关闭）；其余能力是小接口，组合为 `DataSource` ⊂ `TradingVenue` ⊂ `SpotExchange`，没有更大的全能接口；衍生品能力（`PositionFetcher`、`OrderEditor`、`LeverageManager`、`FundingFetcher` ...）各自断言。`Venue` 含市场/币种目录（`AllMarkets`、`CurrencyByCode`），不再暴露 `GetExg()`。适配器只实现真实支持的方法。调用方：类型断言、`banexg.As[T]`、`bex.NewAs[T]`；按市场类型的例外用 `HasApi`。`bex.Describe(name)` 返回资产类别、能力、凭证字段、周期和场所私有选项/参数。

可选能力示例：`MyTradesFetcher`、`MarginModeSetter`、`LastPriceFetcher`、`AccountAccessFetcher`、`OnchainExchange`、`ClientOrderCapability`、各 `asset_*.go` 接口。

### 2.2 Exchange结构体（`exchange_types.go`）
适配器嵌入 `*banexg.Exchange`。要点：
- `ExgInfo`：身份信息；`MarketStore`：市场表；`WsHub`：WS与回放状态
- `Apis`、`Hosts`、`Options`、`Accounts`、`TimeFrames`、`Spec`
- 钩子：`FetchMarkets`、`Auth`/`Unwrap`/`Split`（或 `Sign`）、`MapApiError`/`MapBodyError`、`GetRetryWait`、`Ws*`
- `Self`：指向适配器自身，供 `HasApi` 推导

### 2.3 Symbol 命名
```text
BTC/USDT                        # 现货
BTC/USDT:USDT                   # U本位永续
BTC/USDT:BTC                    # 币本位永续
BTC/USDT:BTC-211225             # 交割合约
ETH/USDT:USDT-211225-40000-C    # 期权
AAPL.US  0700.HK  600519.SH     # 股票
EUR/USD                         # 外汇
```
`Market.ID` 是场所原始代码，见各场所 readme。

## 三、开发规范

必须遵守 `AGENTS.md` 的“不可违反的规则”；字段语义口径与新场所流程见 `docs/exg_workflow.md`。

- **参数**：公开方法的 `params` 是用户传入的，键用 `banexg.Param*`，场所私有键声明为该包常量并写进 `Spec`。用 `utils.GetMapVal/PopMapVal` 读取。根包保留键见 `params.go`（`account`、`symbol`、`market`、`contract`、`retry`、`noCache`、`debug`）。
- **预处理**：业务方法先用 `LoadArgsMarket` / `LoadArgsMarketType`。
- **请求**：`banexg.RequestItem[T]/RequestList[T](e.Exchange, caller, method, params)`。
- **错误**：`*errs.Error`，错误码见 `docs/error_codes.md`。
- **重试**：读请求默认1次，下单类默认0次且结果不明时不重发；按方法用 `OptRetries` 配置。
- **环境**：`OptEnv`（空=生产，`test`或场所自有环境名）、`OptSite`（区域站）、`OptHosts`（覆盖地址）。新增环境只需改 `entry.go` 的 `Hosts.Variants`。`OptEnv: test` 的前提是场所声明了测试环境：`Hosts.Test` 至少有一个与 `Hosts.Prod` 不同的地址（`TestKindHosts`），或显式声明 `Hosts.TestKind`（`TestKindHeader`：REST 与生产同址、由请求头切换，如 okx、bitget；`TestKindAccount`：同址、由模拟账户区分，如 tqsdk）。没有则 `Hosts.Select` 返回 `CodeSandboxNotSupport`，绝不回退生产地址；`Description.TestEnv`/`TestKind` 由此得出，`bex/test_env_test.go` 的 `testEnvKinds` 表登记每个场所的取值，新增场所必须补一行。
- **凭证**：`ApiKey`/`ApiSecret`/`Password`/`UID`/`Token`；多账户用 `OptAccCreds`，调用时 `ParamAccount` 选择。
- **链上场所**：通常 `ApiKey`=账户地址、`Secret`=签名私钥（以各场所 `Describe` 为准），签名原语复用 `onchain`。

## 四、关键机制

- **市场**：进程级缓存（360分钟），按场所、`MarketsKey`、费率、Hosts 与市场类型分条；`CareMarkets` 指定加载类型；读用 `GetMarkets()`，追加用 `AddMarkets()`。
- **精度**：`PrecModeDecimalPlace`、`PrecModeSignifDigits`、`PrecModeTickSize` 三种模式；`Market.Ticks` 为分段价位表。
- **WebSocket**：`WSClients[accName@url]` 复用连接；订阅走 `WsSubMsgs` + `Subscribe/Watch/Unwatch`，重连自动恢复。
- **订单簿**：推送对象由后台持续更新，读取用带锁方法或 `Snapshot(n)`。

## 五、调试与测试
- `OptDebugApi` 输出全部请求，`OptDebugWs` 输出全部ws消息；`SetDump/SetReplay` 录制回放。
- 离线测试用 `banexgtest`，默认 `go test ./...` 不访问任何场所：引入 `banexgtest` 即关闭默认的场所时钟读取（`DefaultTimeSync`，用到时钟的测试显式设 `OptTimeSync: true`）；并拦截出网：任何指向非回环地址的请求或域名解析都会让测试进程崩溃（堆栈里指明是哪个测试），因此 REST 与 WS 主机都要指向本地桩；每个含测试的目录都要引入它（没有其他用途时加 `hermetic_test.go`，由 `TestEveryTestDirIsHermetic` 检查）；`BANEXG_LIVE=1` 或 `OKX_LIVE=1` 时上述两项都不生效；公共端点冒烟测试由 `BANEXG_LIVE=1` 门控。
- 需要 `local.json` 或真实账户的测试用 `TestApi_` 前缀，只由用户手动单个执行。
- `go test -run TestXxx -v ./exchanges/<name>`

## 六、核心原则
- 密切相关的函数放在一起维护。
- 用户传入的品种始终是标准 `Market.Symbol`，内部转为 `Market.ID`。
- 场所包内的类型和函数名不带场所名（okx包内用 `mapOrderType` 而非 `mapOkxOrderType`）。
- 返回数据要规范：固定取值定义常量，动态值返回英文，不返回中文。
- 不用CGO；锁用标准库 `sync`。
