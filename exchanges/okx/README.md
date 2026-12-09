# OKX

`bex.New("okx", opts)`。市场：现货、杠杆（margin）、U/USDC 本位（linear）、币本位（inverse）的永续与交割、期权。默认加载 spot/linear/inverse，期权需在 `CareMarkets` 加 `option`。

## 功能

- 行情：ticker、K 线（`priceType` = `mark`/`index`，现货不支持，无 premiumIndex）、订单簿、资金费率与历史、期权希腊值；ws 订单簿/K 线/成交/标记价。
- 账户与交易：余额、持仓、下单/改单/撤单/查单、资金流水、杠杆与分层、保证金模式、账户权限查询；ws 成交/余额/持仓/账户配置。
- 不支持：`FetchMyTrades`（成交请用 `WatchMyTrades`）。

## 凭证

`ApiKey`、`ApiSecret`、`Password`（创建 API key 时设置的 passphrase）。公共行情无需密钥。

## 模拟盘与区域站点

- `Env: "test"` 为 Demo Trading（需 Demo 账户的 key）。
- 在 my.okx.com（EEA）注册的账户设 `Site: "eea"`，app.okx.com（US/AU）设 `Site: "us"`，可与 `Env: "test"` 组合。

## 参数与订单

| 场景 | 参数 | 含义 |
|---|---|---|
| 下单 | `marginMode` | 合约/杠杆：`cross`/`isolated`，默认取 `SetMarginMode` 设过的值 |
| 下单 | `algoOrder` | 发为算法单；触发、止损止盈、追踪类型会自动识别 |
| 下单 | `triggerBy` | 算法单触发价来源 `last`/`mark`/`index` |
| 下单 | `banAmend` | 市价单超额时拒单而非自动减量 |
| 下单 | `pxAmendType` | `0` 价格超限拒单，`1` 自动修正 |
| 下单 | `tradeQuoteCcy` | 现货计价币，默认市场 quote |
| `FetchIncomeHistory` | `cursor` / `archive` | 取该账单 ID 之前的记录 / 用 3 个月归档接口 |
| `FetchOpenOrders` | `algoOrder` + `ordType` | 查算法单 / 限定算法单类型 |

- 类型：`market`、`limit`、`stop_market`、`stop_limit`、`take_profit_market`、`take_profit_limit`、`trailing_stop_market`。`postOnly` 与 IOC/FOK 互斥。
- 算法单不支持 `postOnly` 和 `timeInForce`。`triggerBy`、追踪参数、`closePosition` 只用于算法单。
- `stop_*` 类型：传 `stopLossPrice` 发条件单（conditional），传 `triggerPrice` 发计划委托（trigger）。
- 追踪止损用 `callbackRate` 或 `trailingDistance`，激活价用 `activationPrice`。
- 合约 `amount` 按币传入，内部换算为张。`cost` 仅现货市价单。`clientOrderId` 为 1–32 位字母数字。
- 旧键 `workingType`、`trailingDelta`、`selfTradePreventionMode` 改用 `triggerBy`、`trailingDistance`、`selfTradePrevention`。
- `Fee.Cost` 沿用 OKX 的负号（负数表示扣费），与其他交易所的正数口径不同。

## 验证状态

- Demo Trading 实盘验证（2026-12-08，早于最近一次下单参数重构）：公共 REST、公共 ws 订单簿、账户配置与余额、现货限价挂查改撤、市价成交与订单/成交/余额推送、IOC/FOK/post-only、止损/止盈/触发算法单、历史订单与账单分页、错误映射。
- 未验证：永续/交割/期权的下单、持仓、杠杆、reduceOnly、私有持仓推送（验证账户为现货模式）；主网私有接口。
- 回归：`OKX_LIVE=1 OKX_DEMO_KEY=… OKX_DEMO_SECRET=… OKX_DEMO_PASSPHRASE=… go test ./exchanges/okx -run TestLiveDemo -v`。

## OKX instFamily / uly 参数说明
以下说明以 BTC 合约为例，其他币种的合约同理。

- uly 是指数，如："BTC-USD"，与盈亏结算和保证金币种 (settleCcy) 会存在一对多的关系。
- instFamily 是交易品种，如：BTC-USD_UM，与盈亏结算和保证金币种 (settleCcy) 一一对应。
- 以下表格详细展示了 uly, instFamily，settleCcy 和 instId 的对应关系。

| 合约类型 | uly | instFamily | settleCcy | 交割合约 instId | 永续合约 instId |
| --- | --- | --- | --- | --- | --- |
| USDT 本位合约 | BTC-USDT | BTC-USDT | USDT | BTC-USDT-250808 | BTC-USDT-SWAP |
| USDC 本位合约 | BTC-USDC | BTC-USDC | USDC | BTC-USDC-250808 | BTC-USDC-SWAP |
| USD 本位合约 | BTC-USD | BTC-USD_UM | USDⓈ | BTC-USD_UM-250808 | BTC-USD_UM-SWAP |
| 币本位合约 | BTC-USD | BTC-USD | BTC | BTC-USD-250808 | BTC-USD-SWAP |

注意：
1. USDⓈ 代表 USD 以及多种 USD 稳定币，如：USD, USDC, USDG。
2. 盈亏结算和保证金币种指的获取交易产品基础信息（私有）接口返回的 settleCcy 字段。

## 市场规格字段
- 期权：`stk`→`Market.Strike`，`optType`（C/P）→`OptionType`（`call`/`put`），`expTime`→`Expiry`/`ExpiryDatetime`，`uly`（空则 `instFamily`）→`Underlying`。交割合约同样用 `expTime` 填 `Expiry`/`ExpiryDatetime`。
