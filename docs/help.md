# BanExg 代码索引

架构与规范见 `docs/contribute.md`。本文只做定位。

## 根包（核心）

| 文件 | 内容 |
|---|---|
| `intf.go` | `Venue`、能力接口、组合接口、`As`、可选能力（`MyTradesFetcher`、`MarginModeSetter`、`OnchainExchange` 等） |
| `asset_{session,equity,futures,option,forex,bond}.go` | 各资产类别接口与结构、复权、TTM、期货交易所表 |
| `exchange_types.go`、`exchange.go` | `Exchange`/`ExgInfo` 与钩子；`Init`、`TimeFrame`、`Close` |
| `hosts.go`、`proxy.go` | 环境/区域站地址选择、代理 |
| `rest.go`、`rest_pipeline.go` | 请求、重试、缓存、HTTP错误映射；`Req`、`Auth`/`Unwrap`/`Split`、`RequestItem/List`、`ErrMap` |
| `context.go`、`execution.go` | `ParamContext`；实盘执行与资金费现金能力（见 `execution.md`） |
| `markets_cache.go`、`markets_lookup.go`、`market.go`、`currency.go`、`mic.go` | 市场加载与缓存、查找、结构、币种、交易所MIC表 |
| `precision_fee.go` | 精度、手续费、`SizeMul`、`FillCost` |
| `order.go`、`order_opts.go` | `Order`；`ParseOrderOpts`、触发价与订单类型规则 |
| `order_event.go`、`client_order.go`、`fills.go` | 订单事件ID、clientOrderId 编解码、成交推导 |
| `account.go`、`account_access.go` | 账户与凭证、`NoTrade`、权限 |
| `derivatives.go`、`quote.go`、`orderbook.go`、`info.go` | 杠杆分档/持仓/资金费率、行情结构、订单簿、原始 `Info` |
| `params.go`、`options.go`、`consts.go` | `Param*`、`Opt*`、其余常量 |
| `capability.go`、`describe.go` | `HasApi`、`Describe`/`VenueSpec` |
| `websocket.go`、`ws_types.go` | `WsClient` 连接与消息 |
| `ws_subs.go`、`ws_auth.go`、`ws_single.go`、`ws_rpc.go` | 订阅骨架、登录、单连接场所、请求-应答与重连 |
| `stream_hooks.go`、`ws_replay.go` | 自定义传输/解码/保活；录制回放 |

## 其他目录

| 目录 | 内容 |
|---|---|
| `exchanges/<name>/` | 适配器；支持范围、凭证和限制见各自 `readme.md` |
| `bex/` | `entrys.go` 注册表与 `New`/`Describe`；`common.go` 的 `NewAs`/`Supports`/`Find` |
| `onchain/` | 钱包、EIP-712、base58；`stark/` |
| `utils/` | `adapter.go`（宽松解码、分页等）、`url.go`、`misc.go`（参数读取）、`cache.go`、`crypto.go`、`dec_precs.go`、`tf_utils.go`、`file.go` |
| `errs/` | `Error` 与错误码 |
| `log/` | zap 日志 |
| `banexgtest/` | 适配器测试脚手架 |

## 参考实现
- HMAC 类 CEX：`exchanges/gate`、`exchanges/kucoin`
- 钱包签名 DEX：`exchanges/hyperliquid`（复用 `onchain`）
- 功能最全：`exchanges/binance`、`exchanges/okx`

## 常见问题
1. 市场为空：检查 `CareMarkets`。
2. 签名失败：对照该场所的 `golden_test.go`/`sign_test.go`，用 `OptDebugApi` 查看请求。
3. 下单返回 `ExecutionUnknown`：先查订单确认结果，不要直接重下。
4. WS 重连后没数据：检查 `WsSubMsgs` / `OnWsReCon` 是否恢复订阅。
