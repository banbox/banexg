# Binance

`bex.New("binance", opts)`。市场：现货、杠杆（margin）、U 本位（linear）、币本位（inverse）、期权（option）。默认加载 spot/linear/inverse，期权需在 `CareMarkets` 加 `option`。

## 功能

- 行情：K 线（含 1s）、ticker、最新价、订单簿、资金费率与历史、衍生品指标（持仓量历史仅 linear/inverse 永续）、Binance Vision 历史归档、期权希腊值；ws 订单簿/K 线/成交/标记价。
- Vision 归档下载（`vision.go`）：全局最多 4 个文件并发；每个文件最多尝试 6 次，在 data.binance.vision 与其 S3 源站间交替，指数退避；单次总超时 10 分钟，连续 30 秒无数据即中止并重试；404 视为归档缺失。
- 账户与交易：余额、持仓、下单/改单/撤单/查单、资金流水、杠杆与分层、保证金模式、账户权限查询；ws 成交/余额/持仓/账户配置。
- 限制：`FetchMyTrades` 仅现货；`EditOrder` 支持现货（cancelReplace，仅 LIMIT/LIMIT_MAKER，新单 ID 不同）与 linear/inverse，不支持 margin/option；期权只支持 limit 单；币本位算法单只能用 `FetchOpenOrders`（`algoOrder`）查，不能单查或查历史；无 OCO。

## 凭证

`ApiKey`、`ApiSecret`（在 Binance API Management 创建，按需开通现货/合约权限）。公共行情无需密钥。

## 测试环境（`Env: "test"`）

- 现货 testnet（testnet.binance.vision，用 GitHub 登录生成 HMAC 密钥）。无 sapi：`FetchCurrencies` 返回 `CodeSandboxNotSupport`，`FetchAccountAccess` 只用余额里的信息。现货私有 ws 走 WS API 签名订阅（listenKey 已下线）。
- 合约测试网为 `demo-fapi` / `demo-dapi`（需 Demo 账户密钥，与现货 testnet 密钥不通用）。Demo Trading 现货（`demo-api`）未接入。

## 选项与参数

| 选项 | 含义 |
|---|---|
| `WsTimeout` | 公共 ws 订阅多少毫秒无推送后重订阅，默认 15000 |
| `WsIntvs` | 订单簿推送间隔（毫秒），如 `{"WatchOrderBooks": 100}` |
| `AuthRefreshSecs` | 用户数据流保活间隔（秒） |
| `PositionMethod` | `FetchPositions` 来源：`positionRisk`（默认）或 `account` |

下单专有参数：`sor`（现货智能路由）、`test`（现货/margin 仅校验不下单）、`marginMode`（现货杠杆单 `cross`/`isolated`）、`priceMatch`、`priceProtect`、`triggerBy`（合约 `last`/`mark`）、`brokerId`（自动生成的 clientOrderId 前缀）。撤单：`algoOrder`（ID 带 `algo:` 前缀时自动识别）。K 线：`priceType` = `mark`/`index`（合约），`premiumIndex`（仅永续）。

## 订单说明

- 类型：`market`、`limit`、`stop_market`、`stop_limit`、`take_profit_market`、`take_profit_limit`、`trailing_stop_market`。只做挂单用 `postOnly`（现货限 limit 单；合约发送 GTX）。
- 每单只能带一个触发价（`triggerPrice`/`stopLossPrice`/`takeProfitPrice`）。`take_profit_*` 下的 `triggerPrice` 是止盈触发价。U 本位触发单走算法单接口；该接口最终一致，新单数秒内可能查不到，本实例创建后 10 秒内 `FetchOrder` 返回 `CodeExecutionUnknown`（稍后再查），不代表未下单。
- 追踪止损只支持 `callbackRate`（百分比；现货换算为 trailingDelta 基点）和 `activationPrice`，不支持 `trailingDistance`。
- `cost` 仅现货市价单。另支持 `reduceOnly`、`closePosition`、`positionSide`、`goodTillDate`、`selfTradePrevention`（原生值）。
- 旧键 `workingType` 改用 `triggerBy`；合约上的 `trailingDelta` 改用 `callbackRate`。

## 账户数据

- 资金流水（`FetchIncomeHistory`）：不传 `since` 时场所只给最近 7 天（`limit` 取其中最新几条），只传 `until` 时为它之前的 7 天；传 `since` 后从该时刻向后分页，跨度不限于 7 天（实测 30 天与数月前的记录）。同一毫秒可能有多条，翻页用上一页末条时间（不加 1）并按 `TranID`+`IncomeType` 去重。
- 合约下单/改单/撤单响应不含均价与成交额，有成交时适配器补一次订单查询（见升级指南）。
- 合约账户余额推送只带钱包余额，适配器收到后读一次 REST 快照再推送。

## 期权单位

Binance 期权按张（`Market.ContractSize` 个标的，DOGE 1000、XRP 100、其余 1）下单、按张报价。适配器统一换成基础币数量与每 1 基础币的权利金（下单、订单、盘口、K 线、ticker、逐笔、标记价、精度与限额），`ws` 标记价按标的订阅。期权没有杠杆、保证金模式与资金费，相应调用返回不支持；期权账户余额未实现。私有接口未实测。

## 期权希腊值（`FetchGreeks`）

不传 symbols 返回全部已加载期权。Delta/Gamma/Vega/Theta 为 Binance 原值；IV 为小数（0.97=97%），无报价记 0；无 Rho；`Underlying` 为指数价。期权 `Market.Underlying` 如 `BTCUSDT`，`OptionType` 为 `call`/`put`。

## 验证状态

- 已在现货 testnet 实盘验证（2026-12-08，早于最近一次下单参数重构）：账户/余额/费率、限价挂单查撤、市价成交与历史分页、`FetchMyTrades`、`EditOrder`、IOC/FOK/post-only、止损限价与止盈单、错误映射、公共与私有 ws。
- 公共端点实盘验证：期权希腊值。
- 未验证：合约（U 本位/币本位）的一切私有接口（下单、持仓、杠杆、持仓模式、reduceOnly、触发单、资金流水）、margin、期权交易、主网私有接口。
- 现货回归：设置 `BANEXG_BINANCE_TEST_KEY/SECRET` 后 `go test ./exchanges/binance -run TestLive -v`。
