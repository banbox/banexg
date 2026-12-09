# 接入点路线图与进度

对接流程见 `docs/exg_workflow.md`，选型依据见 `docs/research/*.md`。
适配器位于 `exchanges/{name}/`。下文带日期的进度记录保留当时的文件名与接口名，现行 API 以 `docs/upgrading.md` 和代码为准。
状态：`done` 已合入并注册 / `review` 子任务已交付待主流程复核 / `wip` 实现中 / `todo` 未开始 / `hold` 暂缓（附原因）。

主流程复核清单（每个适配器交付后执行）：`go build ./... && go vet ./exchanges/{name}/... && go test ./exchanges/{name}/...`（`GOTOOLCHAIN=go1.25.8`）→ 抽查签名与数量换算 → 处理其「需要主流程处理」项 → 在 `bex/entrys.go` 注册 → 更新本表。

## 已有

binance、okx、bybit、bitget、gate、hyperliquid、china（国内期货本地模拟）

## 数字货币

| 批次 | 接入点 | 类型 | 状态 | 备注 |
|---|---|---|---|---|
| 1 | kucoin | CEX | done | 经典 API（UTA 需 VIP1+）；现货+永续；私有接口未实盘验证 |
| 1 | mexc | CEX | done | 现货+U本位/币本位永续，REST+WS；现货每连接最多 30 个订阅（官方文档 2026-12-08 复核）：由根包 `WsMaxSubs` 硬上限保证，超出自动开新连接（`WsMaxConns=5`，文档未给连接数上限，取保守值），全部占满才报 `CodeParamInvalid`；无触发单；签名接口与私有流未实盘验证 |
| 1 | kraken | CEX | done | 现货+合约(linear)；合约成交历史、杠杆管理（经杠杆偏好切换逐仓/全仓）、合约私有 WS（成交/持仓/余额）已做（2026-12-08，仅离线测试；challenge 签名无官方向量）；未做 `FetchIncomeHistory`；合约 WS 仍用 v1 接口（据称 2027-03-01 下线，日期待核实，届时需迁到 Unified WebSocket）；私有接口未实盘验证 |
| 1 | coinbase | CEX | done | 仅 Advanced Trade 现货；私有接口未实盘验证；未对照 ccxt |
| 1 | htx | CEX | done | 现货+U本位永续（私有走 V5）；2026-12-08 补：私有 WS（现货成交/余额，U 本位订单/持仓/账户）、触发单（现货 stop-limit，U 本位 V5 algo 的 trigger/sl/tp）、币本位永续的行情与下单查撤（默认不加载，`CareMarkets` 加 inverse；历史订单/成交/余额/持仓/杠杆/触发单/私有 WS 未做）；无 EditOrder（查不到原生改单接口）；私有推送与 algo 字段按 ccxt 样例推断，私有接口未实盘验证 |
| 1 | aster | DEX | done | 嵌入 binance 包；合约触发单：`Binance.NoAlgoOrder=true`（aster 置位）时 STOP/TAKE_PROFIT/TRAILING 类型与查询/撤销/openOrders 都走普通 `/fapi/v3/order`（公共 exchangeInfo 的 orderTypes 已核对，`/algoOrder` 与 `/openAlgoOrders` 实测 404），离线测试 `exchanges/aster/trigger_test.go`；下单与私有 WS 未实盘验证 |
| 2 | deribit | CEX | done | 现货/永续/交割/期权；私有 REST 与 WS 已在 Deribit 测试网用真实密钥验证（下单/改单/撤单/成交/持仓/余额/历史/错误码，含 17 分钟 WS 续期）；无订单与持仓 WS 推送、无杠杆管理；希腊值经 `FetchGreeks` |
| 3 | cryptocom | CEX | done | 现货+USD 永续/交割，REST+WS；无杠杆管理/资金流水/持仓推送；私有接口未实盘验证；合约默认费率为占位值（2026-12-08 复核：官方费率页衍生品页签受地区限制，仍未核实） |
| 2 | bingx | CEX | done | 现货+U本位永续；私有接口与私有 WS 未实盘验证；**未完成对照 ccxt 的逐项核查（流程第 4 步）**，待补 |
| 2 | lighter | DEX | done | 永续；纯 Go 签名：ECDSA 路径与官方 SDK 向量逐字节一致；Schnorr 路径已于 2026-12-08 对照官方 lighter-go v1.0.15 验证（公钥、6 种交易的待签哈希与序列化逐字节一致，签名双向验签通过，`TestSchnorrVectors`）；主网收哪种密钥未核实：文档称只收 Schnorr，而官方 SDK 加载 Schnorr 密钥时提示已弃用、建议 ECDSA；真实下单、私有 WS 未测；无现货下单、无 OnchainExchange（需 L1 交易） |
| 2 | backpack | DEX/CEX | done | 现货+USDC 永续；无改单、无逐品种杠杆（交易所没有）；私有接口未对真实账户验证 |
| 3 | paradex | DEX | done | 永续；Stark 签名在共享包 `onchain/stark/`（与 paradex-py/starknet-py 向量逐字节一致）；公共 WS 为 SBE 二进制帧，实盘解码通过；无杠杆/保证金设置；测试网实测（2026-12-08）：onboarding、JWT 鉴权与续期、私有 WS 鉴权/订阅、错误映射、测试网 SBE 行情通过；下单/撤单/成交/持仓推送未验证——新账户要首笔入金才部署合约（NOT_ONBOARDED），测试网自动发币未到账，需人工（见 `exchanges/paradex/readme.md`） |
| 3 | extended | DEX | done | 永续；复用 `onchain/stark/`（新增 Poseidon）；订单请求体与官方 SDK 生成的逐字节一致；费率与随机数范围已于 2026-12-08 对照官方文档：永续 taker 基础档 0.035%（原 0.025% 已修正）、maker 0，下单的最高可接受费率 0.0005 与 nonce 范围 [1, 2^31] 取文档值（SDK 为 0.00055 与 [0, 2^32)）；无杠杆设置/资金流水/K线推送；私有接口未验证 |
| 3 | grvt | DEX | done | 永续；订单签名与官方 pysdk 向量一致；无改单/触发单/杠杆/资金流水，不满足 BanExchange；测试网公共端点与公共 WS 已实测；私有端点未验证：所给密钥测试网登录返回 401 Invalid Credentials（待所有者核对密钥环境）；默认费率为估计值 |
| 3 | edgex | DEX | done | 永续（V2：HMAC + EIP-712，非 Stark）；签名与官方 Go/Python SDK 向量一致；无触发单/杠杆设置/余额推送；真实下单与私有流未验证；限速为保守估计 |
| 3 | pacifica | DEX | done | 永续，BanExchange 全能力；签名与官方 SDK 生成的 10 组向量一致；私有/交易端点与私有 WS 未实盘验证 |
| 3 | dydx | DEX | done | v4：Indexer 行情/账户 + 手写 protobuf 的 Cosmos 下单撤单（无 cosmos-sdk）；交易字节与官方 v4-client-py-v2 向量一致；测试网已真实广播：签名/序列号/CheckTx 错误码（下单、撤单、短期单、长期单）验证通过；**有资金的路径（余额、成交、持仓、私有 WS 推送、真实撮合）未验证**：测试网水龙头 USDC 请求返回 202 但 35 分钟未到账，每地址/IP 每日仅 2 次，需次日重跑 `DYDX_TEST_MNEMONIC=... go test ./exchanges/dydx -run TestLivePrivate -v`；无条件单/改单/杠杆 |
| 4 | upbit、bitfinex、whitebit、bitunix、deepcoin、phemex、woox、bitstamp | CEX | todo | 开工前逐个复核存续与 API 状态 |

## 股票

| 批次 | 接入点 | 覆盖 | 状态 | 备注 |
|---|---|---|---|---|
| 1 | alpaca | 美股交易+行情 | done | 2026-12-08 已用 Paper 账户实盘验证：账户/持仓/品种/行情 REST/日历/公司行动/下单改单撤单/订单推送/行情 WS（test 流）；WS 鉴权以文档 `auth` 为准（alpaca-py 的 `authenticate` 已被服务端标记弃用）；ETF 与股票 Alpaca 无标志无法区分；付费 feed 与盘中行情推送未验证，无 cancel-all/平仓接口 |
| 1 | longbridge | 港美交易，A 股行情 | done | 全部未实盘验证（无凭证）；`X-Timestamp` 单位文档(秒)与官方 Go SDK(毫秒)不一致，按文档；无 K 线推送、无后复权、无美国区账户 |
| 3 | webull | 美/港/日 | done | 仅 REST（行情推送为 MQTT、订单事件为 gRPC/SSE，未做）；所有端点都要密钥，**完全未实盘验证**；日线只有前复权；无日历/公司行动 |
| 3 | tiger | 美/港/A股通/新 | done | 仅 REST（推送为自定义 TLS+protobuf，未做）；含日历与拆股分红；**所有响应结构未对真实账号验证**（样例按 SDK 字段名构造）；请求时间戳用北京时间（三个官方 SDK 不一致，未确认）；港股 tick 只取最小档 |
| 2 | massive（原 Polygon） | 美股数据 | done | 只读；需 Key 的接口全部未实盘验证；过去日期的日历只按工作日算（源端只公布未来节假日），不可用于历史回测的休市判断 |
| 2 | tushare | A 股数据、复权因子、基本面 | done | 只读；全部未实盘验证（无 token）；无实时行情（另需付费权限；`FetchTicker` 为最近日线 + `stk_limit` 涨跌停价）、无配股数据；`Market.Status` 的 ST/退市整理由名称前后缀推断、停牌取自 `suspend_d`、`period="ttm"` 由累计值本地算（均未验证） |
| 3 | eodhd | 全球 EOD、公司行动、基本面 | done | 只读，无盘口故非完整 DataSource；K线/报价/公司行动/基本面用 demo token 实盘通过；**品种目录与日历接口 demo token 403，未实盘验证；交易所代码→MIC 已核对（MIC/国家/城市对 ISO 10383 登记表，时区对 IANA zone.tab；EODHD 代码对官方交易所列表，MI/SG/NZ/BSE/TSE 五个代码仅见于第三方转抄，未经官方文档确认）** |
| 3 | kis | 韩国 | done | KOSPI/KOSDAQ，REST+WS（含 AES 订单通知），实盘+模拟环境；品种主文件实盘下载通过；**私有 REST、真实下单、WS 订单通知未验证**；无海外股票、公司行动；报价无买一卖一（接口不提供） |
| 3 | saxo | 欧洲（股票、外汇现货） | done | REST+二进制 WS 流，令牌自动刷新（OnToken 回调保存）；2026-12-08 用 24 小时令牌在 SIM 实测：会话、品种目录、FX 行情/K 线/深度、WS（价格/成交/余额、重连、reauth）、外汇限价/改单/撤单/市价成交/止损类、错误映射均通过，另修了 8 处缺陷（见 exchanges/saxo/readme.md「验证状态」）；**未验证**：股票行情与 K 线（SIM 账户无行情订阅）、令牌刷新（无 app 密钥）、429 重试等待（已由根包 `RateLimitWait` 钩子读 `X-RateLimit-*-Reset`，有离线测试，未在 SIM 触发过）；债券/期货/期权/CFD、成交查询未做 |
| 3 | zerodha | 印度 | done | NSE/BSE 股票 + NFO/BFO 期货期权（默认不加载），REST+WS（二进制行情用官方 mock 包验证）；品种导出实盘通过(7 万市场)；**私有接口与真实 WS 订阅未验证**；无日历；每分钟 400 单/每日 5000 单/单笔改单 25 次由 `exchanges/zerodha/quota.go` 本地计数，超限不发请求（每日按 IST 自然日重置为假设） |
| - | futu | 港/美/A 股通 | hold | 需本地 OpenD 网关 |
| - | ibkr | 全球（含期货、外汇、债券） | hold | 个人账户需本地网关 |
| - | A 股实盘直连 | | hold | 合规与通道限制，见调研 |

## 期货

| 批次 | 接入点 | 覆盖 | 状态 | 备注 |
|---|---|---|---|---|
| 2 | tqsdk（天勤） | 国内期货行情+交易 | done | 复用 china 规则；**未对真实天勤服务验证**（行情需信易账户 token，交易流程只对假服务器测试）；实盘冒烟超时：本机到 openmd.shinnytech.com 实测约 8KB/s，6MB 合约列表下不完（境内网络应正常，未验证）；实盘期货公司的看穿式监管采集信息只能由闭源库生成，需用户自行提供；无结算价序列、无历史委托 |
| 3 | tradovate | CME 等 | done | demo+live；**登录之后的全部功能未实盘验证**（只验证了握手与错误凭证）；无结算价序列、日历、手续费；订单默认标记为自动化下单（isAutomated=true） |
| 3 | databento | 海外期货历史数据 | done | 只读：K线(1s/1m/1h/1d)、合约定义、主力合约、结算价与持仓量、费用估算；无报价/盘口，非 DataSource；**真实响应未验证**（测试样例按格式规则构造，仅实盘验证了错误密钥的响应） |
| - | ctp | 国内期货 | hold | 官方仅 C++ 动态库；待评估原生 Go 实现柜台协议的可行性 |

## 外汇

| 批次 | 接入点 | 状态 | 备注 |
|---|---|---|---|
| 1 | oanda | done | 全部未实盘验证（无 token）；HTTP 流经 `WsDial`+`WsDecode` 进入根包 `WsClient`；未对照 SDK 源码 |
| 2 | ctrader | done | JSON over WSS(5036)；所有账户与交易路径仅对假服务器测试（无凭证），待核实项多（见其报告与 readme）；净额账户未测 |
| 3 | ig | done | 外汇+CFD，REST + Lightstreamer(TLCP over WS，纯 Go)；**登录后的全部功能未实盘验证**；订单簿只有一档，数量未知（Size 0）；无订单历史、隔夜利息、日历 |
| - | saxo | done | 见股票（只做了股票与外汇现货） |
| - | metaapi（MT4/5 云桥） | hold | 第三方付费桥 |

## 债券与利率

| 批次 | 接入点 | 状态 | 备注 |
|---|---|---|---|
| 1 | ustreasury（FiscalData + 收益率曲线 + FRED） | done | 只读；FRED 未用真实 Key 验证 |
| - | 可交易债券 | hold | 随 saxo / ibkr；国债期货随期货适配器 |

## 架构重构（2026-12-08）

- 适配器移到 `exchanges/`，根包按主题拆分文件；订单类型、参数/选项/凭证名、错误码统一（见 `docs/upgrading.md`）。
- REST 流水线（`Auth`/`Unwrap`/`ErrMap`）、`ParseOrderOpts`、`Spec`/`bex.Describe`、`HasApi` 按方法推导；下单类请求结果不明时不重发。
- 仍保留自写 `Sign` 的场所：网关/RPC 类及签名编码特殊者。
- 本次只做了离线测试，没有新增任何实盘验证；上表各场所的验证状态不变。

## 已定原则（2026-12-07）

- 新依赖由主流程按需加入 `go.mod`，依赖该升级就升级（sonic 已升到 v1.15.5，本机默认 Go 可直接构建）。
- 不引入 CGO。优先原生 Go 实现；没有的标记 `hold`，后续派单独子任务参考相关代码库写原生 Go 版本（ctp、futu 的 OpenD 协议、ibkr 网关协议属于此类）。

## 每批收尾的去重清单

- [x] URL 路径占位符填充统一用 `utils.FillPath`：全仓核实，只剩 ustreasury 自写，2026-12-08 已切换（禁改目录内无自写）。
- [x] 宽松数值解码 `utils.Num`/`utils.Str`、`utils.DecodeItem/DecodeList/DecodeRows`、`FillTracker`（取代各家 `orderToMyTrade`）、`MatchSubKeys/WriteUnsubs`、`ArgsMarketTypes`、`BuildHashedClientOrderID` 早已在根包/utils；2026-12-08 又收掉遗留：bitget `numStr`→`utils.Str`；mexc/coinbase/backpack/kucoin/cryptocom 的 `requestItem/requestList` 改为一行 `utils.ItemOf/ListOf(request(...))`；各家「按键排序」改用 `slices.Sorted(maps.Keys(m))`。保留各自实现：htx（空格 %20）、bingx（仅含 `[{` 的值转义）、aster（切片/对象转 JSON）、kraken（浮点用 `FmtFloat`）、edgex/tiger/webull/cryptocom/backpack（签名串与发送串格式不同），差异大于共同点。`utils.EncodeQuery` 对浮点用 `%v`（<1e-4 会出科学计数法）与 kraken 不同，因 gate 在用暂未改（已解决：`utils.ParamStr` 对浮点用 `FormatFloat('f')`，不再出科学计数法）。

## 核心重构（用户 2026-12-07 授权：核心结构体/接口/方法可整体重构，不考虑历史兼容）

时机：第一批全部交付后、第二批派发前一次性完成（进行中的子任务基于旧结构，中途改根包会让它们全部编译失败）。输入：各适配器报告里的「需要主流程处理」项。完成后由一个子任务做全仓机械迁移，主流程复核。

设计原则（用户 2026-12-07）：整体架构简单、灵活、优美、强大；支持各种自定义但使用简单；高性能。落到取舍上：少而正交的概念优先于大而全的接口；常用路径零配置、一行可用，自定义通过选项/钩子/可选接口叠加而不是继承层层覆盖；热路径（行情解码、订单簿更新、WS 分发）避免反射、`map[string]interface{}` 往返和多余分配。

进度：
- [x] 1 接口真实反映能力（2026-12-07 完成）：删除基类 35 个空桩；`intf.go` 改为「Venue + 叶子能力接口 + 组合」；`bex.New` 返回 `Venue`，`bex.NewAs[T]` / `banexg.As[T]` 断言能力；各适配器加了真实的组合断言。现状：binance/okx/bybit/bitget/gate/hyperliquid/aster = `BanExchange`；kucoin/kraken = `SpotExchange`；mexc/coinbase/htx/alpaca/longbridge/oanda = `TradingVenue`；china/ustreasury = `Venue` + 个别能力。
- [x] 去重抽取公共工具（`utils/adapter.go`、`utils/url.go`、根包 `adapter_util.go`）；htx、mexc 已采用 `MapBodyError`
- [x] 5 流式连接层根包部分：`WsDial`/`WsDecode`/`WsRefreshURL`/`WsMaxConns`（`stream_hooks.go`），读循环每帧开销约降为 1/8
- [x] 接入流式钩子：kucoin（`WsRefreshURL`）、alpaca（`WsMaxConns=1`）、oanda（`WsDial`+`WsDecode`，代码净增约 56 行但获得统一重连与录制）；longbridge 评估后不改（同一连接上有同步请求-响应，套进 WsClient 会增代码且改变行为）
- [x] mexc WS：现货 protobuf（`WsDecode`+protowire）、合约 JSON、私有流；能力升到 `SpotExchange`；私有流未在真实账户验证；`TestErrorMapping` 原耗时约 75 秒，已修（限频错误按重试策略会真实睡眠 30 秒以上，测试里关掉该调用的重试，现约 3 秒）
- [x] 流式层后续小改进（2026-12-08）：①退订：新增 `WsClient.DropSubs(keys)` 返回「连接→被退订的键」，调用方不再自己逐连接 `GetSubKeys` 求交集（kis、bybit 已迁移，htx/bitget/hyperliquid/pacifica/lighter 随去重一并采用，`WriteUnsubs` 保留）；`UpdateSubs` 签名不变（okx/gate/binance/deribit 等仍在用）。同时新增 `WsClient.AddSubs(connID, keys) (*AsyncConn, *errs.Error)`，`UpdateSubs` 订阅分支是它的薄封装，失败原因（重连中/连接满/开连接失败）不再被吞成 nil；`WsSingle` 已用。②按帧回放：评估后只做最有价值的部分：根包 `Exchange.ReplayHandle`，`wsMsg` 无适配器自定义处理时用内置的（取原连接并 `HandleRawMsg`），这样所有适配器的录制帧都能回放；bybit 删除了自己那份（binance 有一份完全相同的，禁改目录，待删）。各适配器测试里的 `wsHarness/feed`（直接调 `makeHandleWsMsg`）不做通用化：每处 1~3 行、处理函数是各自的，抽出来不省代码
- [x] 2/3 Market 等结构体分层（2026-12-08 按「只加现在就能填的字段」收尾，见末尾「核心结构体收尾」）：第一批没有适配器因缺字段受阻。第二批开始出现真实需求（tushare：ST 标记、涨跌停价、停牌无处可放；`FinReport` 的 ttm 取不到）；massive：`Market.DayTimes` 是 UTC 毫秒，无法表达夏令时，只能留空——交易时段需要「时区 + 本地时刻」的表达。等 tqsdk 的反馈一起定。
- [x] 4 凭证：选项层增加 `UID`。`TimeInForce` 默认值随资产类别：已于 2026-12-08 解决，见末尾「核心结构体收尾」。
- [x] 更新 AGENTS.md / docs/contribute.md 中关于 BanExchange 的描述（2026-12-08）。

待决事项（随第一批报告补充；1、2、3、5、6 已于 2026-12-08 落地，见末尾「待决事项收尾」，下面保留当时的问题描述）：

1. **接口真实反映能力**：根包 `Exchange` 现有 36 处「不支持」默认桩，导致所有适配器在编译期都「满足」`BanExchange`。目标：基类只实现 `Venue` + `MarketCatalog` 及通用工具，其余角色接口由适配器真实实现才具备；`bex.New` 返回最小公共接口，调用方断言到 `TradingVenue`/`FundingFetcher` 等，或用泛型助手 `bex.As[T]`。
2. **Market 按资产类别分层**：公共字段保持扁平；类别专属数据放子结构指针（合约规格、股票规则：每手/价位表/涨跌停/碎股/结算周期、外汇规格、债券要素），统一的交易时段表示取代 `DayTimes/NightTimes`。
3. **Ticker/Order/Position 补齐跨市场字段**：结算价与昨结、涨跌停价、持仓量；订单开平标志与时段标志；持仓今仓/昨仓、多币种。
4. **凭证与会话**：`Credential` 支持 OAuth token/refresh token 及自动刷新钩子。**评估后不做**（2026-12-08）：逐家对照 saxo、kis、longbridge、tradovate、ig、ctrader、tqsdk，令牌存放（creds / `acc.Data` / 自有 map）、过期来源（JWT exp / `expires_in` / 响应时间）、提前量、回调签名、失败回落（重新登录）、401 重试（有的只在 401 后刷新）都不同；公共部分只有「加锁、判断过期或被强制、调刷新函数、写回」约 10 行，抽成组件后每家仍要带取/存/刷新/回调四个闭包，净省极少，却要改无法实盘验证的适配器，风险大于收益。tiger/webull 每次请求签名，无令牌；schwab 不在仓库。
5. **流式连接抽象**：重连时应能重新获取 URL/token（kucoin 的 token 嵌在 URL 里，24h 过期）。根包 WS 目前丢弃二进制帧、只接受 JSON（mexc 因此没做 WS，longbridge 自建了连接）。需要支持二进制帧/可插拔编解码（protobuf、gzip），以及 `WsConn` 之外的传输（HTTP chunked 流）。「请求 ID ↔ 等待者」关联已抽成根包 `WsRpc[K,R]`（`ws_rpc.go`：`Open/Fail/Start/Recv/Deliver/Route/Call`），longbridge、ctrader、tradovate 已采用；tqsdk（DIFF 拉取协议，无请求-响应）与 deribit（经根 `WsClient.JobInfos` 回调关联，无阻塞等待）不适用。
6. **数据源与交易场所分离**：只读数据源（ustreasury、tushare、massive）与券商的注册和发现方式。
- 品种目录按需加载：longbridge 没有「列出全部品种」接口，首次用到才加载；`MarketCatalog` 设计要容纳这种模式（现有 `SymbolScopedMarketLoader` 可并入）。
- `Credential` 已有 `UID` 字段，但选项层没有对应入口（oanda 自行从选项读取账户 ID）。
- HTTP 200 响应体内的业务错误（htx、kraken）各自解析：根包请求层应提供统一钩子。
- 每凭证只允许一条流连接的场所（alpaca）：根包 `connMinSubs` 会多开连接，需要按交易所设上限。
- [x] `Exchange.TimeInForce` 默认 GTC 只适合数字货币，股票默认应为 day：已做（`Exchange.DefaultTif/PopTif`），见末尾「核心结构体收尾」。
- 美股公共逻辑（alpaca 与 massive 重复）：2026-12-08 已去重。根包新增 `ws_single.go`（`WsSingle`：单连接鉴权一次/订阅/退订/重连恢复）、`venue_session.go`（`NYLoc`、`DateStr/DateMS/ClockMS` 时区日期与时刻换算、`USxxxMin` 常量、`SetUSExtendedHours` 已于 2026-12-08 删除，改用 `SetMic`）、`venue_equity.go`（`PopAdjust` 取出并校验 `ParamAdjust`）。保留各自实现：复权取数（alpaca 仅 `AdjPost` 本地算，massive 要把除权日移到交易日起点，差异大于共同点；公共部分已是根包 `AdjFactorsFromActions/ApplyAdjust`）、`watch` 的输出通道装配。eodhd 的 `dateMS/dateStr/atClock`、tiger 的日期换算、eodhd/tushare 的 adjust 校验已改用根包函数（2026-12-08）。
- [x] `LoadMarkets` 带 symbols（`params["symbols"]` 或选项 `Symbols`）时不读写共享缓存；massive 的独立名字已删除。
- [x] gate/deribit/grvt/alpaca/cryptocom/edgex/coinbase/hyperliquid/massive 的 `watch`/`unwatch`/`writeSubs` 骨架（2026-12-08）：根包 `WatchChan[T]`（输出通道+引用+落盘）、`MatchSubIds`（按 id 找已订阅键）、`WsWriteKeys`（每键一条请求的订阅/退订，hyperliquid/lighter/pacifica/htx 已用）。gate、grvt 已改用（gate：`ItemOf/ListOf`、`ClipOrdersSince`、`WatchChan`、`MatchSubIds`、`Account.MergePositions`；grvt：`WatchChan`、`pageHistory` 游标不变即停），okx 退订改用 `DropSubs`+`WriteUnsubs`；deribit、alpaca 因禁改目录待解禁后替换。
- 期权：希腊值/IV/标的价需要结构化的可选接口（deribit 提出；okx、binance、bybit 的期权也适用）。

## SDK 对照核查补做结果（2026-12-08）

bingx、coinbase、oanda 已补做并修复：bingx 现货 K 线默认按 UTC+8 对齐（日线错位 8 小时）、把已弃用的 minQty/maxQty 当下单限制、带 since 的订单历史提前停止翻页、USDC 合约默认查成 USDT；coinbase 止损限价 GTD 被静默下成 GTC；oanda 拒单原因映射不全、since+until 时 limit 不生效。存疑项后续处理（2026-12-08）：bingx 对冲模式缓存不失效属实，已改为每次 `FetchPositions` 查 `positionSide/dual` 并刷新缓存；单向模式 `positionSide` 的实际取值无法核实（缺单向与对冲两种真实账户的持仓响应），改为单向时按持仓量正负定方向、不信标签，WS 私有持仓解析仍按标签判断；coinbase WS 丢包检测已做（`sequence_num` 间隙→重订该客户端全部订阅，仅单连接时检查，`user` 通道漏掉的成交不补报），`FetchOrders` 带 since 改为翻完所有页后取最早的 limit 条（按文档推断，缺真实账户验证）。lighter 的分页游标不变即停止已补。

## 第二批收尾时已落地的核心结构（2026-12-08）

- 测试网验证（2026-12-08）okx（Demo Trading，头 x-simulated-trading: 1，ws 为 wspap.okx.com，Hosts 与官方文档一致）：所有者的 demo 账户为现货模式（acctLv=1，经 API 切换账户模式返回 51070，须在网页端切换），故永续/交割/期权下单、持仓、杠杆、reduceOnly、私有持仓推送均未验证。已实盘验证：公共 REST（markets/ticker/订单簿/K 线/资金费率）、公共 WS books、账户配置与余额、现货限价挂单查改撤、市价成交与订单/成交/余额 WS 推送、IOC/FOK/post-only、止损/止盈/触发算法单（查、撤、历史）、历史订单分页（since/until/limit）与账单、错误映射（余额不足/低于最小量/撤不存在单/重复 clOrdId）。修复：期权市场无法加载（instruments 需按 underlying 请求）且期权 symbol 错误；WS 订单簿推送不带 instId 导致永远不出簿；新增 books 通道 crc32 校验（demo 推送 checksum 恒为 0，视为无校验）；已成交订单 `Cost` 为 0；`EditOrder` 回显价格未取整。未改动：`Fee.Cost` 沿用 OKX 的负号（与 binance 的正数口径不一致，待统一）。根包问题：`isSecretKey`（websocket.go）漏掉 passphrase 与 ok-access-sign（已修）。运行：`OKX_LIVE=1 OKX_DEMO_KEY/SECRET/PASSPHRASE=… go test ./exchanges/okx -run TestLiveDemo -v`（缺环境变量则跳过，强制 Env=test）。
- `Market.TimeZone`：`DayTimes/NightTimes` 改为该时区下的本地时刻偏移（空=UTC，china 仍用 UTC 值）；`Market.Location()`。tushare、longbridge 已采用。
- `Ticker` 增加 `OpenInterest/Settle/PrevSettle/UpperLimit/LowerLimit`；tqsdk、deribit 已填。tushare 的涨跌停（stk_limit）待补；`DayTimes` 口径已统一（2026-12-08）：只表示常规时段，盘前盘后隔夜只经 `CalendarProvider` 的带类型 `TradingSession` 表达，美股 `NightTimes` 留空；alpaca/massive/webull/tiger/longbridge 全部由 `SetMic` 填。
- `venue_option.go`：`OptionGreeks` + `GreeksFetcher`；deribit 已实现并实盘验证；okx 已实现（`public/opt-summary` 按期权族一次取整条链，实盘公共端点验证，Delta 等取 BS 美元口径，无 Rho）；binance 已实现（2026-12-08，`/eapi/v1/mark` + `/eapi/v1/index`，IV 为小数，无 Rho，公共端点实盘验证；同时修复期权市场此前加载为 0 个、`Active` 恒为 false、符号带多余小数；aster 用同名空方法屏蔽该能力）；bybit 已实现（`/v5/market/tickers?category=option`，需 `baseCoin` 或 symbols，无 Rho，公共端点实盘验证）。
- 未做：RPC 会话层、订单簿发布对象共用检查（ST/停牌状态、TTM 已于 2026-12-08 完成，见末尾「核心结构体收尾」）。每连接订阅硬上限已做（`Exchange.WsMaxSubs` 钩子，按市场类型返回上限，mexc 现货 30 采用；kis 的 41 是每 app key 一个会话的注册数、hyperliquid 的 1000 官方文档写的是全连接合计，都不是每连接上限，不适用，未改；kucoin/bitget/lighter/cryptocom/bingx/htx 的每连接上限未能从官方文档核实，未采用）。
- [x] `clip`（2026-12-08）：eodhd、tushare、oanda、ctrader 四份合为 `utils.Clip`；kucoin/mexc 的订单裁剪合为 `banexg.ClipOrdersSince`。`ratio` 只是 eodhd 内部的闭包，不算重复；longbridge/kis 的裁剪带排序或二分，保留。
- WS 握手请求头钩子：tqsdk（token）、pacifica（ApiConfigKey）都需要，目前只能自写 `WsDial`。
- [x] base58 已移到 `onchain.Base58Encode/Base58Decode`（2026-12-08）；hyperliquid 与 pacifica 的逐单累计成交跟踪合为根包 `FillProgress`（与 `FillTracker` 不同：后者由订单快照推成交，前者由逐笔成交推累计与终态，没法套用）；cloid 命名空间哈希合为 `banexg.NamespaceHash32`；`roundTo` 合为 `utils.RoundTo`；账户持仓缓存合并合为 `Account.MergePositions`（kucoin、backpack、gate、mexc、htx、kraken 已用）；随机 16 字节十六进制合为 `utils.RandHex`；大小写敏感的 WS 字段读取合为 `utils.Fields`/`DecodeFields`（bingx、backpack 已用；其余只是在结构体里同时声明大小写两个字段，没有重复代码；extended 的 `decodeExact` 按键写入多个目标，只有一家在用，保留）。
- WS 握手请求头钩子：评估后暂不加——tqsdk 的自定义拨号不止为了请求头，pacifica 的请求头是可选的限流 key，尚无必须的使用方。
- [x] massive、databento、ustreasury 的「不支持的 Has 列表」已删除：`HasApi` 对没有登记的键本来就返回 false，显式写 `HasFail` 是空操作（其余适配器里为非继承型场所写的 `HasFail` 项同理，可逐步清理；aster 这类继承 binance 表的才需要）。
- [x] 交易所后缀↔MIC↔时区表：已合并为根包 `mic.go`（`MicOf`、`MicsOfSuffix`，一个后缀可对应多个 MIC，如 US）；eodhd 只保留「交易所代码→MIC」，saxo 直接用根包表。逐条核对出的修正：KOSDAQ 的 MIC 由 XKRX 改 XKOS；韩国/印度后缀由 KR/IN 改为库约定的 KS/NS（kis、zerodha 已用）；saxo 里不能确认 Saxo 会返回的 XNMS/XNCM/XNGS/IEXG/XATH/XPRA/XBUD/XDUB 删除（未知 MIC 回落到国家代码与接口返回的 TimeZoneId，结果相同）。`MicInfo.Day` 为常规交易时段（只填已核实的 XNAS/XNYS/ARCX/XASE/BATS、XHKG、XSHG/XSHE/BJSE、XSES、XKRX/XKOS、XNSE/XBOM；OTCM 未核实留空），`SetMic(market, mic)` 一行填 `ExgReal/TimeZone/DayTimes`；alpaca/massive/webull/tiger/longbridge/kis/zerodha/tushare/eodhd 已改用，删除各自的时区与时段常量。残留：databento/tradovate 的 MIC/时区常量（期货，本次不动）；期货交易所（XCME 等）未收录。
- 无挂单量的报价转订单簿：已统一为根包 `NewQuoteBook`/`OrderBook.SetQuote`/`Exchange.QuoteBook`（数量 0 = 未知），ctrader、ig、saxo、alpaca、massive 已采用；新适配器的 BBO 推送一律用它。
- [x] 市场缓存已重做：键=场所名+`MarketsKey`+OptFees+生效的 Hosts（实盘/测试网/变体/自定义），按市场类型分条存、各自过期，实例只取自己 `CareMarkets` 的类型、只拉缺的类型，不再累加；同时修正「未过期反而不用缓存」的反向判断。saxo/ig/oanda/tradovate 改名绕缓存的写法已删除，ctrader 改用 `MarketsKey`。同进程多实例隔离已审计（41 个适配器）：按账户区分目录的 ctrader、oanda、ig 用 `Exchange.AccountMarketsKey()`（账户 UID，无则凭证哈希前缀）设 `MarketsKey`；ig（Epics/SearchTerms/NavNodes/AccountId）、saxo（AssetTypes/Exchanges）、tushare（Assets）、massive（Types）、eodhd（Delisted）、kis（MasterURL）、tiger（Markets/ServerUrl）、webull（Categories）、tqsdk（WithExpired）把改变目录的选项写入键；saxo 的价位档位表改存 `Market.Info`（原先只存在拉取实例里，命中缓存的实例按最小价位取整）；`utils.ParseTimeFrame` 的无锁包级缓存和 china 的原始品种表无锁判空已修（并发写 map / 读到半成品）。Hosts 的 Prod/Test/Variants 在各适配器 `New` 内逐实例新建，`Select` 原地改写只影响本实例。残留：缓存的 `*Market` 在实例间共享，加载后须只读（审计未发现加载后的写入）；`CareMarkets` 为空的适配器整体缓存不过滤；databento/eodhd(Exchanges)/tradovate(Products) 已改用 `MarketsKey`（2026-12-08，`Name` 保持稳定）；tradovate/saxo 的目录是否随账户权限变化未证实，暂未按账户区分。
- [x] `FillTracker` 由 `Order.Cost` 反推成交价：已定约定 `Cost = Filled × Average`、不含合约乘数（types.go、workflow），已审计，tqsdk/tradovate 已改。
- [x] WS 拨号样板：重复的其实是 grvt、extended、edgex 三家（paradex 用根包默认拨号，没有自写）；抽成根包 `Exchange.GorillaDial(GorillaOpts)`（`stream_hooks.go`：握手头/签名 URL 回调、读超时、客户端 ping、应用层心跳、401/403 回调，自动退避重连并调 onReConn）。tqsdk/ig/oanda/longbridge/tradovate/ctrader 的连接是惰性拨号或自有协议，未合并。有了握手头回调，上面「WS 握手请求头钩子」对走 gorilla 的场所已可用 `GorillaDial` 解决。
- 已加：`Exchange.HttpTimeout`（`OptHttpTimeout`，默认 60 秒，作用于没有 deadline 的单次 HTTP 尝试）。
- 已修：同一实例并发调用 `LoadMarkets` 时只有第一个调用方能收到结果、其余永久阻塞（`MarketsWait` 通道）；改为每实例一把锁同步加载（`TestLoadMarketsSameInstanceConcurrent`）。`reload` 期间读 `e.Markets` 的保护已做，见末尾「核心结构体收尾」。
- 测试网验证（2026-12-08）：dydx 签名与广播被测试网节点接受，水龙头 USDC 未到账，需资金的路径未验证（`TestLivePrivate`）；paradex 的 onboarding、JWT、私有 REST 查询、私有 WS 订阅已验证，账户未入金（需网页或 Sepolia 充值），下单路径未验证（`TestLivePriv_Trading`）。各场所取得测试凭证的门槛见 `docs/research/demo_keys.md`。
- 测试网验证（2026-12-08）binance：所有者的测试密钥属于现货 testnet（testnet.binance.vision，HMAC），在 demo-api / demo-fapi / demo-dapi / testnet.binancefuture.com 均返回 -2015，故 U 本位/币本位合约、杠杆与持仓模式、reduceOnly、触发单平仓、资金费率与收入流水、Demo Trading（demo-api）接入均未验证。现货已实盘验证：账户/余额/费率、限价挂单查撤、市价成交与历史分页（since/until/limit）、IOC/FOK/post-only、止损限价与止盈单、错误映射（余额不足/最小名义/步长/撤不存在单/重复 clientOrderId/时间戳）、公共与私有 WS（现货 listenKey 已于测试网返回 410，改走 WS API 签名订阅，订单/成交/余额推送与 REST 一致）。修复：浮点参数被写成 `1e-05` 导致小数量/低价币下单被拒、现货订单 `Remaining`/`Average` 为 0、-1013/-1111 未映射为 `PrecisionViolation`、测试环境 `FetchAccountAccess` 因无 sapi 而 panic。2026-12-08 补：现货 `FetchMyTrades`（`/api/v3/myTrades`，since 起按 fromId 翻页取最旧 limit 条，无 since 取最新，`until` 本地截止）与现货 `EditOrder`（cancelReplace，STOP_ON_FAILURE，仅限 LIMIT/LIMIT_MAKER，新单 ID 与原单不同）已在测试网实盘验证；OCO 未实现（不在统一接口内，仅能走原始 `Call`）。运行：`BANEXG_BINANCE_TEST_KEY/SECRET=… go test ./exchanges/binance -run TestLive -v`（无环境变量则跳过，强制 Env=test）。
- 测试网验证（2026-12-08）gate：所有者的测试密钥属于 Gate 合约测试网（api-testnet.gateapi.io，经 Env=test；USDT 永续账户 1000 USDT，单向持仓，非统一账户）。官方文档核对：REST `api-testnet.gateapi.io/api/v4`、spot ws `wss://ws-testnet.gate.com/v4/ws/spot`、usdt ws `.../v4/ws/futures/usdt` 无误；btc 合约 ws 官方为 `wss://fx-ws-testnet.gateio.ws/v4/ws/btc`（已修正 Hosts.Test，原写错成 ws-testnet.gate.com 同族路径），但测试网 REST 不提供 `/futures/btc/*`（404），故 Env=test 时跳过 inverse 市场与杠杆分层。已实盘验证（USDT 永续）：余额/持仓/杠杆与全仓逐仓切换/手续费、限价单增查改撤、IOC/post-only/FOK、市价开平与 reduceOnly、成交记录与收入流水分页、止损/止盈触发单增查撤、资金费率与历史、错误映射、私有 WS（成交/持仓/余额推送与 REST 一致）、公共 REST/WS。现货仅验证只读查询、触发单增查撤与"余额不足"映射（测试网无现货资金，现货下单成交与现货私有 WS 未验证）；双向持仓、统一账户、btc 合约、订单簿增量（适配器只用 top-N 快照，无序号）均未验证。发现并修复：触发单 `is_reduce_only` 未解析、现货触发单缺 `put.time_in_force`、`WatchBalance/WatchPositions` 首次快照误读现货、FetchOrders/FetchIncomeHistory 带 since+limit 返回的是最新而非最早的行、仓位缺 `MaintMargin`、ORDER_FOK/INCREASE_POSITION/LEVERAGE_EXCEEDED/MARKET_ORDER_SIZE_TOO_LARGE 标签未映射。运行：`BANEXG_LIVE=1 GATE_TEST_KEY=… GATE_TEST_SECRET=… go test ./exchanges/gate -run TestTestnet -v`（无环境变量则跳过，强制 Env=test）。

## 核心结构体收尾（2026-12-08）

- 股票状态：`Market.Status`（`StatusSuspended/StatusDelisting/StatusRisk`，空=正常；停牌时 `Active=false`）。tushare（名称前后缀推断 ST/退市整理，`suspend_d` 取当日停牌，失败只告警）与 kis（品种主文件的停牌/정리매매/관리종목标志）已填；每手股数沿用 `Precision.Amount` 与 `Limits.Amount.Min`，未加字段。longbridge/tiger/webull/zerodha/eodhd/china/tqsdk 的品种数据里没有同类信息（tiger 的 `tradeable`、eodhd 的退市已映射到 `Active`；longbridge 的 `trade_status` 是逐笔报价状态，仍在 `Ticker.Info`）。tushare 新增 `TickerFetcher`（最近日线 + `stk_limit` 涨跌停价）。
- `FinReport` TTM：根包 `TTMReports(季度报表, cumulative)`（单季口径或年初至今累计口径），tushare `period="ttm"` 已接入（仅利润表/现金流量表）；eodhd 已接（2026-12-08，demo token 实测 AAPL 四季之和等于年报值，确认为单季口径）。
- 默认有效期：`Exchange.DefaultTif(market)` / `PopTif(args, market)`：股票、ETF、期货为 `DAY`，其余取 `e.TimeInForce`（默认 GTC），选项 `TimeInForce` 显式设置优先。tiger/webull/zerodha/longbridge/kis 已迁移并删掉各自的“空则 DAY”；tqsdk 的 GFD 订单改报告为 `DAY`（仍接受 GTC）。saxo（市价 DAY、其余 GTC）、alpaca 未迁移（禁改目录），tradovate 不传由服务端默认。
- 开平标志与今昨仓：`ParamOffset` 本就够用；补 `Order.Offset`（返回订单的标志）与 `Position.Today`（今仓，昨仓=`Contracts-Today`），tqsdk 已填（原放 `Info`）。china 是本地模拟，无订单/持仓。
- `reload` 并发：`setMarkets` 本来就整体替换而非原地改写；真问题是字段指针无锁读取，以及 longbridge/china 按需追加品种时原地写。新增 `GetMarkets()`（不可写快照）与 `AddMarkets()`（写时复制），根包与 htx/edgex/dydx/longbridge/china 已改；`-race` 测试 `TestMarketsReloadAndAddRace`。deribit/ctrader/tradovate/longbridge/binance/kraken/cryptocom 的读取已于 2026-12-08 改用 `GetMarkets()`，适配器非测试代码中只剩 china 加载流程内的整体替换。
- `Order.Cost` 约定：`Cost = Filled × Average`，不含合约乘数（手数计价期货的名义价值 = `Cost × SizeMul`）；见 types.go 与 `docs/exg_workflow.md`。

## 架构审查落地（docs/research/arch_review.md，2026-12-08 起）

已定的设计（所有者确认 / 主流程决定）：
- [x] **`Info` 改为惰性的原始 JSON**（所有者 2026-12-08 确认，已落地：`utils.Info`/`banexg.Info`，约定见 docs/exg_workflow.md）：核心结构体的 `Info` 不再在解码时展开成 `map[string]interface{}`，只保留原始字节；提供快捷读取方法，首次调用时解析一次并缓存，之后的读取不再重复解析（并发安全）；序列化时原样输出原始 JSON。适配器内部把 `Market.Info` 当私有存储用的地方改为类型化的私有槽。
- 成交金额口径：`Cost = Filled × Average`，与 `Filled` 同单位，不含合约乘数（已落地，见 docs/exg_workflow.md）。
- 合约数量口径：统一为基础资产单位，反向合约与手/股/份计价品种为例外（已落地，见 docs/exg_workflow.md“字段语义口径”）。
- 手续费符号：正数表示支付，负数表示返佣（已落地）。
- 下单参数：保留 `map` 签名，根包提供统一解析 `ParseOrderOpts`（已落地，迁移进度见报告）。
- 单向持仓的 `PositionSide` 取值统一为 `PosSideBoth`（已落地）。
- `Ticker` 涨跌基准统一为前收盘价、`Percentage` 为百分数；时间戳统一 UTC 毫秒；`FillTracker` 过期淘汰；`GetArgsMarket` 不再改写实例状态（已落地）。

已完成（根包性能与并发项，2026-12-08）：
- [x] A1 全仓改用标准库 `sync` 锁（订单簿一次三档增量 580 ns -> 15 ns，`SetQuote` 1159 ns -> 7 ns），`go-deadlock` 不再被任何文件引用（go.mod 依赖已移除）。
- [x] A2 默认 WS 解码只存原文（每帧 1504 ns/4146 B/34 次分配 -> 41 ns/240 B/2 次）；`banexg.DecodeWsMap` 由 binance、aster、cryptocom、deribit 显式装上。
- [x] `WsClient.JobInfos` 并发读写加 `jobLock`（`-race` 测试 `TestWsJobInfosConcurrent`）。
- [x] `TimeDelay` 删除（时钟校准由 `bntp` 的 NTP 偏移承担，`Nonce()` 即 `MilliSeconds()`）。
- [x] `OdBookSide` 注释与订单簿约定对齐；`OrderBook.Update` 的 `TimeStamp/Nonce/Cache` 改在锁内写。
- [x] A8 删除 `Exchange` 的 `PrecPadZero/Flags/OnWsErr/AuthWS/KeyTimeStamps`，`WsTimeout/WsIntvs` 下沉到 binance；默认表 `DefReqHeaders/DefRetries/DefChanCaps` 改为克隆后再合并选项（原先直接改全局表）。
- [x] 订单簿推送对象的读写：aster/bitget live 测试改用带锁读取，binance/bitget 新增离线 `-race` 测试。
- [x] A9 `banexgtest` 测试脚手架（HTTP 桩、假 WS、夹具读取、带超时收发、live 门控与重试）：见 docs/exg_workflow.md 第 6 步；各适配器测试已迁移，保留自写的见迁移报告。
- [x] A3 HTTP 通用错误映射上移：根包 `mapHTTPFailure` 先处理 429/418 与下单类 5xx，再调适配器的 `MapApiError`（新增可选 `MapRiskyError`，仅 cryptocom 用）；`Retry-After` 本来就由根包读取并驱动按主机等待，无需再接。约 30 家适配器删去各自的前奏（含 binance/bingx/bitget/bybit/deribit/gate/htx/kraken/kucoin/mexc/okx/oanda/backpack/grvt/extended/kis/ig/longbridge/paradex/hyperliquid/lighter/dydx/alpaca/webull/tiger/zerodha/coinbase/edgex/saxo/tradovate/cryptocom）。
- [x] A7 `(*Exchange).MarketOf/SymbolOf` 进根包，约 26 家删除自写的 `marketOf/symbolOf/marketByID/marketByCoin`；kraken/tiger/saxo/tradovate/ctrader/oanda/backpack/zerodha/binance 等有特殊逻辑的保留。
- [x] A6 `Market.Limits`、`MarketLimits`、`CodeLimits` 及 `LimitRange` 改值类型（零值即无限制），全仓去掉空 `LimitRange{}` 占位与 nil 判断；新增 `banexg.NewOrderBook`，去掉全部适配器的 `Cache: make(...)` 初始化（`OrderBook.Cache` 字段保留，只有 binance 用）。
- [x] A10 `NewExchange` 样板：`bex` 用 `WrapNew(pkg.New)` 注册，37 家删除 `NewExchange` 包装（aster、bybit 保持原样；deribit/saxo 已于 2026-12-08 删除）。未做：`pub/priv` 请求包装（各家签名、成本、鉴权标记各不相同，抽取后每家仍要保留一个本地包装，净收益接近零），`clip`/`ItemOf` 等小件已由 `utils` 承担。
- [x] A4 WS 保活声明化（2026-12-08）：根包 `Exchange.WsPing{Every, Msg, OnFrame}`，一个协程服务全部客户端，随 `Close` 结束，根包测试覆盖多连接发送、不重复启动、停止、服务端心跳应答。dydx/lighter/pacifica/hyperliquid/bitget/okx/gate/kucoin/kraken/bybit/mexc 的 ping 循环已删除（mexc 只留 listenKey 续期）；`GorillaOpts.PingEvery/OnFrame` 并入 `WsPing`（grvt/edgex）。未迁：binance（静默检测）、deribit（令牌续期）、zerodha（静默检测）不是 ping。htx/bingx 已于 2026-12-08 迁到 `OnFrame`（原先「要多解一次压」的理由不成立：根包在传输层已解压 gzip，htx 自己的 `inflate` 是多余的，已删）。
- [x] A5 订阅骨架上移（2026-12-08）：根包 `Exchange.WsSubMsgs`（订阅协议）、`WsClient.Subscribe/Unsubscribe`、`banexg.Watch[T]`、`Exchange.Unwatch`、`WsEach`、`FlatKeys`、默认重连恢复 `RestoreSubs`；`WsWriteKeys` 改为同一实现的薄封装。已迁移：gate、kucoin、kraken、backpack、paradex、edgex、grvt、dydx、coinbase、hyperliquid、pacifica、lighter、htx、bingx、mexc、kis；alpaca 的 watch 改用 `WatchChan`。okx/bybit/bitget 已于 2026-12-08 随 `WsAuth` 迁到 `WsSubMsgs`；未迁：cryptocom/deribit（私有频道订阅在鉴权应答回调里写）、zerodha、massive、binance（逐键超时重订阅）；deribit 的 `watch/unwatch` 经评估不迁：根包 `Subscribe` 写消息不带回调，deribit 每次写订阅要先发心跳、私有频道要在鉴权应答回调里订阅。标记价格 map 写入（约 14 家各 6-8 行）未抽：各家键、锁、通道名都不同，抽出的函数只剩加锁加赋值两行。
- [x] 订单簿 `TimeStamp/Nonce`（2026-12-08）：`OrderBook.Apply(asks, bids, ts, nonce)`（两侧增量与时间戳/序号在两侧锁内一步完成）与 `OrderBook.Snapshot(n)`（前 n 档加时间戳/序号的一致拷贝）；字段保持普通字段以保留 JSON 形态。okx、bybit、bitget、coinbase、mexc、extended、kraken、cryptocom、binance 的推送簿写入点已迁移，测试 `TestOrderBookApplySnapshotConsistent`（`-race`）。deribit 的写入点已迁移（2026-12-08）。
- B6 增量订单簿同步 helper：评估后不抽。现状 okx/cryptocom/deribit/extended/kraken 期货只有「`book==nil || book.Nonce != prev` 则丢弃并重订阅」这 3-4 行相同，其余（binance 缓存回放、mexc/backpack 的区间对齐加 REST 快照、okx/kraken/dydx 的校验和）协议各异；`Apply` 已拿走增量应用加时间戳那一半。抽出 `ApplySeq` 约省 15 行、根包加 12 行，净收益近零。
- [x] **反向（币本位）合约的 `Cost`**（所有者 2026-12-08 确认，已落地）：取计价币面值 = 成交张数 × 每张面值（`ContractSize`），根包 `banexg.FillCost(market, amount, price)`；binance（改前取 `cumBase`）、bybit（改前取币本位 `execValue`）、gate（改前 0）、kucoin/mexc/okx/deribit（已是面值，改用 `FillCost`）覆盖订单、REST/WS 成交、公共成交；`FillTracker` 对反向合约取 `Average` 作成交价；`SizeMul` 对反向合约恒为 1。bitget 币本位目录当前为空且数量是币个数，不属该例外。okx 线性合约（及期权）的 `Precision.Amount/Limits.Amount.Min` 已换算为基础单位（反向保持张数）；gate/kucoin/mexc/htx/bingx/cryptocom/kraken 核对一致无需改。deribit 数量是 USD 额，`ContractSize=1`（每数量单位 1 USD），步长在 `Precision.Amount`。

## 待决事项收尾（2026-12-08）

破坏性改动（不留兼容）：删除 `Market.DayTimes/NightTimes`、`Market.GetTradeTimes()`、根包默认的 `FetchAccountAccess`；各家自定义下单键（`extendedHours`、`outsideRth`、各家的 `session` 枚举、`expireDate`/`expireTime`、`tradeID`/`dealId`、`trailPrice`/`trailAmount`/`trailingAmount`）改为根包统一键。下游（banbot）需同步。

- [x] **1 接口真实反映能力**：41 家审计，没有无条件返回「不支持」的桩；补 63 条编译期断言（20 家），按市场类型修正 `Has` 表；aster 用同名空方法屏蔽从 binance 继承但不可用的 `GreeksFetcher`、四个 Archive fetcher、`DerivativesMetricsFetcher`（归档接口读 data.binance.vision，会把 Binance 数据当成 Aster 的）。接口粒度修正：`LeverageManager` = `LeverageSetter` + `LeverageBrackets`（bingx/htx/mexc 只有前者，china 只有后者）；`FetchAccountAccess` 从 `BalanceFetcher` 拆成 `AccountAccessFetcher`（binance/okx/bybit/grvt/edgex/extended/paradex/dydx/tradovate 真实实现）；`DataSource` 收窄为 `Venue + OHLCVFetcher`，报价与盘口移入 `TradingVenue`。现状：`BanExchange` = binance/okx/bybit/bitget/gate/hyperliquid/pacifica/aster；`SpotExchange` = kucoin/kraken/lighter（差 `IncomeFetcher`）、cryptocom/deribit（差 `PositionWatcher`）、htx/bingx/mexc/backpack；`TradingVenue` = alpaca/longbridge/webull/tiger/kis/saxo/zerodha/oanda/ctrader/ig/tqsdk/tradovate/coinbase/dydx/edgex/extended/grvt/paradex；`DataSource` = massive/eodhd/tushare/databento/ustreasury；china 只有品种目录与杠杆分档。残留：aster 的屏蔽是逐个手写的，binance 每新增一个 aster 不支持的能力都要补一个。
- [x] **6 数据源与交易场所分离**：`bex` 注册表改为 `Entry{Name, Assets, New}`；`bex.Supports[T](name)` 不创建实例判断能力，`bex.Find[T](assets...)` 按能力与资产类别列出场所（`Find[OHLCVFetcher](AssetStock)` 是全部股票数据源，`Find[OrderTrader](AssetStock)` 只剩券商）。`WrapNew` 由 `reg` 取代。
- [x] **2 Market 分层**：时段模板 `Market.Sessions []SessionSpec{Kind, Days, Start, End}`（`TimeZone` 本地分钟、星期掩码、可跨日；`SessionsOn(date)` 展开为具体时段，各家日历与市场共用同一份模板）取代 `DayTimes/NightTimes`，消除 china 按 UTC、股票按本地的两种口径。类别子结构：`Stock{LotSize, Fractional, ISIN}`、`Futures{DeliveryMonth}`（不叫 `Future`：与已有布尔字段重名）、`Forex{PipSize}`、`Bond *BondInfo`（加 `Type`）；跨类别扁平字段 `Underlying`、`MarginRate`、`Ticks`（分段价位表，`PrecPrice` 按档取整，saxo/kis/tiger 已用并删掉各自的私有实现）；`StatusCloseOnly`（ctrader、ig）。评估后不加（没有适配器能填）：结算周期 T+N、涨跌停幅度百分比、首次通知日、交割方式、期权行权方式、套保/投机标志；外汇每手单位（ig 与 ctrader 的数量语义不一致）。残留：`Sessions` 表达不了「某日期起才有」的时段（massive 的美股隔夜一律带上，生效日期判断留在日历里）；alpaca/longbridge 未加隔夜时段（来源数据不足）；ctrader 日程按分钟取整（`86399` 秒这类边界差 1 秒）；tqsdk 逐合约时段只有郑商所白糖的夹具对照。
- [x] **3 Ticker/Order/Position 跨市场字段**：`Order.Session`/`ExpireTime`；`Position.Currency`/`Frozen`（不可卖数量，可卖 = `Contracts - Frozen`；不用「可卖数量」是因为 0 无法区分「全部在途」与「场所不提供」）/`OpenTime`/`StopLossPrice`/`TakeProfitPrice`；`Asset.Equity`/`Margin`/`MarginFree`/`BuyingPower`；`Ticker.Status`。下单参数统一：`ParamSession`（`OrdSession*`）、`ParamGoodTillDate`（UTC 毫秒）、`ParamPositionId`、`ParamTrailingDistance`；`ParseOrderOpts` 新增 `OrdSession/OrdGTD/OrdPosID`，`OrdTrigger` 只管触发价、新增 `OrdSLTP` 管附带止损止盈。顺带修复：okx 期权与交割合约不设 `Strike/OptionType/Expiry`；bybit 期权 `OptionType` 大小写与 `Ticker.OpenInterest`；tradovate GTD 不带到期时间；kis 市场时段与日历不一致；longbridge `CreateOrder` 的 `ClientOrderID` 恒为空。行为变化：alpaca、tradovate 改用 `ParseOrderOpts` 后，不支持的选项报 `CodeNotSupport` 而不再静默忽略。（`ParamTrailingDelta` 已删除，见 `docs/upgrading.md`。）未验证（按文档或枚举名推断）：ig `EDITS_ONLY`→只平仓、longbridge 停牌状态枚举与负可用量（按 0 处理）、webull/tiger 时段请求值、tqsdk 冻结量与保证金字段名。
- [x] **5 流式连接抽象**：二进制帧/可插拔解码、WS 以外的传输（oanda HTTP 流、ig Lightstreamer、tqsdk）此前已由 `WsDial`/`WsDecode` 覆盖。本次：`Exchange.WsAuth{Need, Login, Ack, Wait}` + `WsClient.AuthWait`（`ws_auth.go`）统一「先登录、应答后才订阅、重连重新登录并恢复」，htx/bitget/bybit/okx/kraken 已迁移并删除各自的状态机（合计约 +226/-923 行），登录被拒须返回永久性错误码（`CodeUnauthorized`）以免反复重登；`Exchange.WsReadLimit`（默认关闭）给默认传输加读超时，kraken 合约连接订阅 `heartbeat` 并设 30 秒（解决其私有连接无保活）；mexc 现货私有流接 `WsRefreshURL`（重拨时续期或新建 listenKey）；htx/bingx 心跳迁到 `WsPing.OnFrame`；tqsdk 连接层并入 `GorillaDial`（新增 `Lazy/Compression/Permanent/OnFail/OnConnect` 选项，净减约 135 行）；longbridge 输出通道改走根包，`SetOnWsChan` 生效。未验证：okx 私有推送迁移后没有做 Demo 实盘回归（无凭证，只有离线假服务器）；kraken 私有连接上订阅 `heartbeat` 未经真实账户验证。评估后不做：tradovate/ctrader/longbridge 的会话骨架抽取（三家登录后功能均无实盘验证）、统一 listenKey 管理器（binance/bingx/mexc 的失败回落各不相同）、cryptocom/deribit 并入 `WsAuth`（订阅流程里嵌着 settle 等待、`set_heartbeat`、定时重鉴权）。

