# KuCoin 适配器

`bex.New("kucoin", opts)`。市场：现货 `BTC/USDT`（id `BTC-USDT`）、USDT/USDC 本位永续 `BTC/USDT:USDT`（id `XBTUSDTM`）、币本位永续 `BTC/USD:BTC`（id `XBTUSDM`）。不含交割合约。使用经典 API（UTA 需 VIP1+ 并手动开通）。

## 功能

行情、资金费率、风险限额分档、余额、持仓、下单/撤单/查单、改单（仅现货）、成交、杠杆与保证金模式；ws 订单簿（5/50 档快照）、成交、K 线、标记价（合约）、成交回报、余额、持仓。不支持资金流水与 `WatchAccountConfig`。

## 凭证

`ApiKey`、`ApiSecret`、`Password`（创建 API key 时的 passphrase，key 版本 v2）。沙盒已下线，`Env: "test"` 返回错误。

## 下单参数

- `leverage`：合约订单杠杆，默认该品种当前杠杆（未知时为 1）。
- `marginMode`：合约 `cross`/`isolated`。
- `triggerBy`：合约触发价来源 `last`（默认）/`mark`/`index`；`triggerDirection`：默认按方向与止损/止盈推导。
- `selfTradePrevention`：原生值 `CN`/`CO`/`CB`/`DC`。
- `cost`：现货市价单按计价币金额下单。
- 其他原生字段（`remark` 等）透传。

## 订单说明

- 类型仅 `market`、`limit`。合约触发单用 `triggerPrice`/`stopLossPrice`/`takeProfitPrice`（一个）；现货不支持触发单。
- 合约仅单向持仓（传 long/short 的 `positionSide` 报错），TIF 仅 GTC/IOC。
- 合约数量按基础币传入后换算为张，不足 1 张报错；inverse 1 张 = 1 USD。
- 合约不能改单。查未触发的合约止损单传 `algoOrder` 或 `fullSnapshot`。
- 一次 Watch 调用的 symbols 须同为现货或同为合约。

## 验证状态

公共接口与公共 ws 已实盘测试（`BANEXG_LIVE=1 go test ./exchanges/kucoin -run TestLive`）。私有 REST、私有 ws、下单参数仅有单测，未用真实密钥验证。
