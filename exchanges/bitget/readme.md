# Bitget (API v2)

`bex.New("bitget", opts)`。市场：现货、USDT 本位永续/交割、USDC 本位永续、币本位（coin-M）永续/交割。

## 功能

行情、K 线、订单簿、资金费率、杠杆与分层、保证金模式、余额、持仓、下单/改单/撤单/查单、成交（`FetchMyTrades`）、资金流水；ws 订单簿/成交/K 线/标记价与成交/余额/持仓。

不支持：账户权限查询、`WatchAccountConfig`、ws 增量盘口 checksum 校验、计划单私有推送。

## 凭证与模拟盘

- `ApiKey`、`ApiSecret`、`Password`（创建 API key 时设置的 passphrase）。
- `Env: "test"` 为模拟盘（需模拟盘 key）：币种为 `SBTC/SUSDT` 等，productType 自动加 `s` 前缀。

## 符号与范围

- 现货 `BTC/USDT`，USDT 永续 `BTC/USDT:USDT`，USDC 永续 `BTC/USDC:USDC`（id `BTCPERP`），币本位 `BTC/USD:BTC`，交割合约追加 `-YYMMDD`。现货与合约原始 id 可能相同。
- 无 symbol 的批量查询用 `market`（linear/inverse/spot）选范围，`settleCoins` 限定 USDT/USDC；`FetchTickers` 的原生 `productType` 优先。

## 参数

| 场景 | 参数 | 说明 |
|---|---|---|
| 下单 | `clientOrderId`、`timeInForce`（GTC/IOC/FOK）、`postOnly` | |
| 下单 | `reduceOnly` | 单向持仓生效；双向持仓由 `positionSide` 表达 |
| 下单 | `positionSide` (`long`/`short`) | 传入即按双向持仓：buy+long 开多，sell+long 平多，sell+short 开空，buy+short 平空 |
| 下单 | `marginMode` | `cross`/`isolated`，默认取 `SetMarginMode` 设过的值，否则 cross |
| 下单 | `cost` | 现货市价买的计价币金额；也可传 amount+price 换算 |
| 下单 | `triggerBy` | 计划/止盈止损触发价 `mark`（默认）或 `last` |
| 下单 | `algoOrder` | 发计划单；传触发价时自动识别 |
| 撤单/查询 | `planType` | `normal_plan`/`profit_loss`/`track_plan`；撤单不传则逐一尝试 |
| `FetchOpenOrders` | `fullSnapshot` | 同时返回全部计划/止盈止损单 |
| `WatchMyTrades` | `instType` | 覆盖私有频道的原生 instType |
| 持仓/资金 | `currency` | 币种过滤 |
| K 线 | `priceType`: `mark`/`index` | 仅合约；无 premiumIndex |

其他原生字段（如 `executePrice`、`presetStopLossPrice`）原样透传。

## 订单说明

- 类型：`market`、`limit`、`stop_market`、`stop_limit`、`take_profit_market`、`take_profit_limit`。无追踪止损类型。
- 每单一个触发价：`take_profit_*` 的 `triggerPrice` 是止盈；其他类型的 `triggerPrice` 是普通计划委托；`stopLossPrice`/`takeProfitPrice`（合约）为止损/止盈单，配合 `closePosition` 为整仓。
- 计划单不支持 `postOnly`/IOC/FOK，不能改单。计划单 ID 带 `algo:` 前缀，撤查时原样传回。
- `EditOrder`：现货为撤单重下，合约为原生改单。
- `FetchMyTrades`：symbol 可选；带 `since` 时按窗口分页（可配 `until`），结果升序。

## 验证状态

仅公共行情做过实盘冒烟。币本位合约、模拟盘 ws、全部私有接口只依据文档与离线测试，未用真实密钥验证。
