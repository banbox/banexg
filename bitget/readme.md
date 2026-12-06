
## Bitget (API v2)

支持现货、USDT 本位永续/交割、USDC 本位永续、币本位（coin-M）永续/交割。参数统一使用 banexg 的中性名称，Bitget 原生字段通过 `params` 透传（未被消费的键原样进入请求）。

### 环境与鉴权
- 凭证：`OptApiKey`、`OptApiSecret`、`OptPassword`（Bitget 的 passphrase）。签名为 HMAC-SHA256 + base64，头 `ACCESS-KEY/SIGN/TIMESTAMP/PASSPHRASE`。
- `OptEnv: "test"` 为模拟盘：REST 与生产同域名，请求头附带 `paptrading: 1`；ws 使用 `wspap.bitget.com`；币种为 `SBTC/SUSDT` 等，productType 自动加 `s` 前缀（`susdt-futures`）。

### 符号与 productType
- 现货 `BTC/USDT`，USDT 永续 `BTC/USDT:USDT`，USDC 永续 `BTC/USDC:USDC`（id `BTCPERP`），币本位 `BTC/USD:BTC`，交割合约追加 `-YYMMDD`。
- 现货与合约 id 相同（`BTCUSDT`），内部按市场类型区分；`market.Info["productType"]` 为 `usdt-futures` / `usdc-futures` / `coin-futures`。
- 无符号的批量查询用 `banexg.ParamMarket`（linear/inverse/spot）选择范围；`banexg.ParamSettleCoins` 限定 USDT/USDC；原生 `productType` 优先。

### 透传参数
| 场景 | 键 | 说明 |
| --- | --- | --- |
| 下单 | `banexg.ParamClientOrderId` | 映射 `clientOid` |
| 下单 | `banexg.ParamTimeInForce` / `ParamPostOnly` | 映射 `force`（gtc/ioc/fok/post_only） |
| 下单 | `banexg.ParamReduceOnly` | 单向持仓发送 `reduceOnly=YES`；对冲持仓由 `tradeSide` 表达，不发送 |
| 下单 | `banexg.ParamPositionSide` (`long`/`short`) | 存在即对冲模式：buy+long=open，sell+long=close，sell+short=open，buy+short=close（发送给 Bitget 的 `side` 为持仓方向：long=buy、short=sell；解析订单时再还原为成交方向）；不传为单向 |
| 下单 | `banexg.ParamMarginMode` | `cross`/`isolated`，默认取 `SetMarginMode` 记住的值，否则 crossed |
| 下单 | `banexg.ParamCost` | 现货市价买入的计价币金额（Bitget 现货市价买 size 为计价币）；也可传 amount+price 自动换算 |
| 下单 | `banexg.ParamTriggerPrice` | 计划（触发）委托，合约 `place-plan-order`，现货 `place-plan-order` |
| 下单 | `banexg.ParamStopLossPrice` / `ParamTakeProfitPrice` | 合约 `place-tpsl-order`（loss_plan/profit_plan）；与 `ParamClosePosition` 联用为整仓 `pos_loss/pos_profit`；二者不可同传 |
| 下单 | `triggerType` / `executePrice` / `presetStopLossPrice` / `presetTakeProfitPrice` / `tpslType` 等 | 原生字段直接透传 |
| 撤单/查询 | `planType` | 计划单类型 `normal_plan`/`profit_loss`/`track_plan` |
| 持仓/资金 | `ParamCurrency` | 映射 `coin`/`marginCoin` |
| 订单快照 | `ParamFullSnapshot` | `FetchOpenOrders` 同时返回全部计划/止盈止损单 |
| K线 | `price`: `mark`/`index` | 合约标记/指数价K线；`premiumIndex` 不支持 |
| 历史 | `ParamUntil` | 结束时间 |

计划/止盈止损订单的 ID 带 `algo:` 前缀（`algo:<orderId>`），撤单、查询时同样使用该前缀。

### 行为说明
- K线：Bitget 返回区间内“最后 N 根”，因此带 `since` 时按 `endTime = start + n*tf` 向前分页；900 根以内的近期窗口走 `candles`（startTime 不含、endTime 含），更早走 `history-candles`（只有 endTime 且不含该根）。
- `EditOrder`：现货为 cancel-replace，合约为 `modify-order`（自动生成 `newClientOid`）；计划单不支持修改。
- `LoadLeverageBrackets` 为空操作，档位按符号懒加载并缓存；`CalcMaintMargin` 使用连续化的维持保证金速算数。
- 错误码映射到 `errs.Code*`（精确码优先，其次按消息关键字）。
- WebSocket（v2）：公共 `books`（含 books1/5/15 快照）/`trade`/`candle*`/`ticker`（标记价）；私有 `orders`（成交转 MyTrade，按 orderId|tradeId 去重）/`account`/`positions`，登录后订阅，重连自动恢复。每 20s 发送文本 `ping`。

- `FetchMyTrades`（`banexg.MyTradesFetcher`）：合约 `mix/order/fills`（按 productType）与现货 `spot/trade/fills`，symbol 可选；带 `since` 时按 89 天窗口（至 `ParamUntil`，默认当前）、窗口内 `idLessThan` 翻页，结果按时间升序；`Filled` 为返回结果内订单累计量。成交为私有数据，无 live 测试。

### 已知限制
- ws 增量盘口未做 checksum 校验；无 `orders-algo` 私有频道。
- 无账户权限查询（`FetchAccountAccess`）与 `WatchAccountConfig`。
- 币本位合约、模拟盘 ws 域名、私有接口仅依据文档与 stub 测试验证，未用真实密钥验证。
