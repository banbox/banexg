# 期货 / 外汇 / 债券市场接入调研

调研日期：2026-12-07。范围：为 banexg 扩展国内期货、海外期货、外汇、债券四类市场，每类约 5-6 个接入点。仅调研，未改动代码。

核实说明：标注「已核实」的条目来自本轮网络检索（供应商官网、GitHub、行业文章）。标注「未核实」的条目来自既有知识，本轮没有查到可靠来源，落地前需再确认。第三方博客给出的价格和门槛可能滞后，以供应商官网为准。

## 0. 结论摘要

1. 纯 HTTP/WebSocket、Go 无需 CGO、无需本地网关的接入点：OANDA v20、cTrader Open API（protobuf over TCP/WS）、Tradovate、IG（REST + Lightstreamer）、Saxo OpenAPI、Capital.com、天勤 TqSdk（DIFF 协议，WebSocket）、Rithmic R|Protocol、CQG WebAPI、Ironbeam xAPI。数据类还有美国财政部 FiscalData、FRED。
2. 国内期货真实柜台（CTP、飞马、易盛、UFT）没有纯 Go 方案，都是 C++ 动态库，要么 CGO，要么走中继。务实路径是：天勤 DIFF（纯 Go，P0）加 CTP 适配（CGO，build tag 隔离，P1）。openctp 的 TTS 仿真与 CTP 兼容库让同一份 CTP 适配覆盖 TTS、飞马、易盛、XTP 等多个柜台。
3. 外汇是四类里最容易做的：OANDA 和 cTrader 两个适配器能覆盖绝大多数零售外汇经纪商。
4. 债券：能交易的路径很窄。只读数据源（FiscalData、FRED、中债曲线）做成独立的轻量 DataSource；可交易通过 IB 或 Saxo；国债期货走期货适配器。Tradeweb、MarketAxess、Bloomberg、CFETS 本币交易系统都是机构会员制，不建议做。
5. 通用 FIX 适配层暂不建议先做：各家 FIX 方言差异大，且目标场所多为机构。可在第二阶段用 quickfixgo 做一个很薄的会话层，等有两个以上具体 FIX 场所再抽象。
6. 先在领域模型层补齐「合约到期、乘数、开平、结算、手数、点值、应计利息」等字段，再接具体适配器，否则每个适配器都会各自发明一套。

## 1. 现有 china/ 实现与可复用之处

已读 `china/` 下 readme.md、entry.go、types.go、symbol.go、biz.go、common.go、markets.yml（1363 行）。

已实现（本地静态模拟，不联网）：

| 能力 | 位置 | 说明 |
| --- | --- | --- |
| 六大交易所元数据 | `markets.yml` 的 `exchanges` | SHFE、INE、DCE、CZCE、CFFEX、GFEX 的代码、后缀、品种大小写规则、年月位数（CZCE 为 3 位）、期权是否带短横线 |
| 品种规则表 | `markets.yml` 的 `contracts` | 带继承模板（`extend`）。每个品种含：合约乘数 `multiplier`、最小变动 `price_tick`、涨跌停 `limit_chg_pct`、保证金率 `margin_pct`、日盘/夜盘时段 `day_ranges`/`night_ranges`（YAML 里为 UTC 时间，如 01:00 对应北京 09:00）、手续费 `fee`（按手 `lot` 或按万分比 `wan`，含平今 `val_ct`、日内 `val_td`） |
| 符号解析 | `biz.go` 的 `parseMarket`、`common.go` 的 `toSymbol` | 交易所原始代码与标准符号互转（如 `rb2510.SHF`），处理 CZCE 的 3 位年月 |
| 手续费计算 | `makeCalcFee` | 支持按手/按万分比，支持 `closeToday` 参数选平今费率 |
| 杠杆 | `FixedLvg: true`、`GetLeverage` | 以保证金率换算固定杠杆 |
| 时区 | `data.go` | Asia/Shanghai |
| 价格符号能力 | `symbol.go` | `PriceSymbolParts` 返回 base、CNY、CNY、合约 ID |

未实现（`Has` 里全部为 `HasFail`）：行情、K 线、订单簿、下单、持仓、余额、WebSocket、`Close()`。另外缺少：合约到期日与交割月、主力连续与换月规则、每日结算价、交易日历（节假日、夜盘归属交易日）、开平标志与平今平昨拆分、交割规则。

可复用结论：

1. `markets.yml` 可作为国内期货「品种规格」的静态真源，真实适配器（天勤、CTP）只需补动态数据（行情、账户、合约列表、到期日）。CTP 的 `ReqQryInstrument` 会返回乘数、最小变动、到期日、交割月，可用来校验或自动刷新 yml。
2. `ItemMarket`、`Fee`、`Exchange` 的字段是国内期货领域模型的雏形，可提升为通用的 `FuturesSpec`（见第 4 节）。
3. 手续费的 `lot`/`wan` 双模式、`closeToday` 参数，可原样复用到 CTP 和天勤适配器的 `CalcFee`。
4. 时段表需要补一个「交易日历」。夜盘属于下一个交易日，这点必须在模型里明确，否则日线聚合会错。
5. china/ 的定位建议保持为「国内期货的规格与模拟层」，真实连接放到新增的子包（如 `tq/`、`ctp/`），通过组合复用 china 的符号和费率逻辑。

## 2. 推荐接入点清单

优先级定义：P0 为第一批实现；P1 为第二批；P2 为有需求再做；X 为不推荐。「需 CGO/网关」栏：无 = 纯 Go 直连；CGO = 需要 C/C++ 动态库；本地网关 = 需要本机常驻进程；云桥 = 需要第三方云服务。

### 2.1 A. 国内期货

| 候选 | 官方文档 URL | 优先级 | 需 CGO/网关 | 鉴权 | 覆盖与功能 | 准入与费用 |
| --- | --- | --- | --- | --- | --- | --- |
| 天勤 TqSdk（DIFF 协议） | https://doc.shinnytech.com/tqsdk/latest/ | P0 | 无（WebSocket + JSON） | 快期账户 + 期货公司账户 | 期货、期权、部分指数行情，Tick/K 线历史，下单、撤单、持仓、账户；有模拟交易与回测 | 免费版：期货/期权实时行情免费，实盘仅限指定期货公司；专业版（付费）可选其他期货公司。每个快期账户可绑定 3 个实盘账户（已核实）。依赖信易科技的行情与交易中继服务，非直连交易所 |
| CTP（上期技术） | https://www.sfit.com.cn/ （官网需注册下载 SDK） | P1 | CGO，C++ 动态库（thostmduserapi_se、thosttraderapi_se） | 期货公司账号 + BrokerID + AppID + AuthCode（看穿式认证） | 国内全部六所期货期权；合约查询、行情、下单、持仓、手续费率与保证金率查询、结算单 | 需在期货公司开户并向期货公司申请 AppID 和授权码；实盘与程序化报备见第 3 节。SDK 为闭源，再分发条款需自行确认（未核实） |
| openctp TTS 仿真与 CTP 兼容库 | https://github.com/openctp/openctp 、http://www.openctp.cn/TTS-CTPAPI.html | P1（先用于测试） | CGO（同 CTP 接口，替换动态库即可） | BrokerID 9999，无需 AppID/AuthCode（已核实） | 7x24 仿真环境（回放前一日行情），仿真环境按实盘时段，品种含期货、期权、股票、债券、基金；另提供飞马、易盛 TAP、XTP、TORA、IB 等柜台的 CTPAPI 兼容库 | 仿真账号需向 openctp 申请，暂无自助出入金；不提供实时行情，行情需直连实盘行情前置（已核实）。已知缺口：合约状态推送、结算单、浮动盈亏、组合合约 |
| 易盛 TAP / 飞马 FEMAS / 恒生 UFT | 各期货公司提供 SDK | P2 | CGO | 期货公司授权码 | 各柜台自有协议，vn.py 都有网关 | 不单独接，优先通过 openctp 的 TAP-CTPAPI、FEMAS-CTPAPI 兼容库让 CTP 适配器覆盖 |
| 交易所官网数据（SHFE、INE、DCE、CZCE、CFFEX、GFEX） | 各所官网，见 `china/markets.yml` 的 `index` 字段 | P1（只读规格） | 无（HTTP 抓取） | 无 | 每日结算参数、合约规格、保证金与手续费、交易日历、交割月 | 免费。无统一 API，格式各异；应用于生成或校验 `markets.yml`，不做实时适配器。具体端点未核实 |
| Go 封装库参考 | 见 2.1.1 | 参考 | - | - | - | - |
| 公开行情 HTTP（新浪、东方财富等） | 无官方文档 | P2 | 无 | 无 | 延迟行情、日线 | 非官方、易变，仅作兜底或测试 |

#### 2.1.1 两个最流行的参考 SDK

- 天勤：
  - 官方 Python：https://github.com/shinnytech/tqsdk-python
  - Go 非官方实现：https://github.com/pseudocodes/tqsdk-go （基于 DIFF 协议，含行情、交易、回测，需 Go 1.21+，已核实）
  - Rust 版：https://github.com/pseudocodes/tqsdk-rs
- CTP 的 Go 封装：
  - https://github.com/pseudocodes/go2ctp （CGO 封装，支持生产、测评、OpenCTP 版本，Linux 与 macOS，对应 CTP 6.7.11，提供静态与动态加载两种方式，已核实）
  - https://github.com/haifengat/goctp （支持 Windows 与 Linux x64，SWIG 之外的另一条路线，已核实）
  - 注意：pseudocodes/goctp 已标注不再维护，推荐迁移到 go2ctp。
- vn.py 网关生态：https://github.com/vnpy/vnpy （v4.4.0，2026-05；网关含 CTP、CTP Mini、飞马、恒生 UFT、易盛、中泰 XTP、华鑫奇点、东方证券 OST、盈透、易盛外盘 9.0、直达期货、融航、TTS、中亿汇达 Comstar 银行间等，已核实）。可作为「柜台字段对照与坑点」参考，无法直接复用（Python）。

#### 2.1.2 国内期货的实现路线建议

- 首选 `tq/` 适配器，直接对接 DIFF 协议的 WebSocket。理由：纯 Go、无需 CGO、免 AppID 申请（天勤作为已备案软件接入，需核实当前是否仍如此，2019 年资料称无需 AppId），并带历史 Tick 与 K 线。风险：依赖第三方服务可用性与条款；DIFF 协议是增量合并模型（单一内存树 + diff 补丁），需要实现一个 JSON merge store；tqsdk-go 为非官方，需评估许可证与维护活跃度。
- 之后做 `ctp/` 适配器，用 build tag（如 `ctp`）隔离 CGO，默认构建不依赖动态库。动态库路径在运行期加载（go2ctp 的 `ctp_dyn` 方式）可降低编译复杂度。
- 先用 openctp TTS 仿真环境做集成测试，避免占用真实资金账户。

### 2.2 B. 海外期货

| 候选 | 官方文档 URL | 优先级 | 需 CGO/网关 | 鉴权 | 覆盖与功能 | 准入与费用 |
| --- | --- | --- | --- | --- | --- | --- |
| Interactive Brokers（Client Portal Web API / TWS API） | https://www.interactivebrokers.com/campus/ibkr-api-page/ | P0（多资产枢纽，同时覆盖外汇与债券） | 本地网关：个人账户需运行 IB Gateway/TWS，或 Client Portal Gateway（Java 小程序）；OAuth 直连仅开放给顾问、机构、IB 与软件商（已核实） | 用户名密码 + 2FA 由网关完成 | 全球期货（CME、Eurex、ICE、SGX、HKEX 等）、外汇、债券、股票、期权；合约详情、行情、下单、持仓 | 需资金账户（IBKR Pro）；API 本身无费，行情订阅按用户名收费；FIX CTCI 有每月 1500 美元最低佣金（已核实） |
| Tradovate | https://api.tradovate.com/ | P1 | 无（REST + WebSocket） | REST 获取 access token，约 80 分钟过期需续；WebSocket 携带 token；单用户最多 50 个连接（已核实） | CME 集团期货（微型合约等）；下单、持仓、行情、合约 | 需实盘账户且权益至少 1000 美元，另加 API 附加包 25 美元/月；模拟与评估（prop）账户不可申请；实时行情另需 CME 个人许可（约 290-500 美元/月，来自第三方文章，需核实）（已核实） |
| Rithmic R|Protocol | https://www.rithmic.com/apis | P2 | 无（WebSocket + protobuf，任何语言可用） | 通过期货经纪商（FCM）开通，需先通过 Rithmic 的一致性测试 | CME、Eurex、Nasdaq 期货等，下单与行情，Tick 级 | 需申请开发包，在 Rithmic Test 环境开发，通过 conformance 才发实盘凭证；费用由 FCM 定（Ironbeam 例：25 美元/月 + 每手 0.10 美元）（已核实）。门槛高，适合有机构身份或已有合作 FCM 时 |
| CQG WebAPI | https://www.cqg.com/products/cqg-api | P2 | 无（WebSocket + protobuf） | 通过 FCM 开通 | 全球期货，行情与交易 | 需 CQG Integrated Client，基础约 595 美元/月，API 另有附加费（来自第三方整理，需核实） |
| Ironbeam xAPI | https://www.ironbeam.com/ | P1（待实测） | 无（REST + WebSocket） | 经纪商账户凭证 | CME 系期货 | 经纪商 Ironbeam 账户；Level 1 行情每交易所 3 美元/月起（已核实，条款来自第三方）。文档与稳定性需实测 |
| Databento（仅数据） | https://databento.com/docs | P1（仅历史数据） | 无（历史为 HTTP；实时为专有 TCP 协议） | API key | CME Globex（2010-06 起）、ICE、CFE、Eurex 等；历史 K 线、Tick、订单簿；合约参考数据 | 按量计费（约 0.5 美元/GB 起），或按数据集订阅（CME Globex 标准版 199 美元/月，2026-06 起，已核实）。官方客户端仅 Python、C++、Rust，无 Go，实时需自行实现 TCP 协议，历史走 HTTP 容易 |
| TradeStation / NinjaTrader / AMP | 各自官网 | P2 / X | TradeStation 为 REST + OAuth2（未核实）；NinjaTrader 无公开 REST（.NET 扩展）；AMP 是经纪商，自身 API 经 CQG、Rithmic | - | - | 未核实，不在第一批 |
| Eurex、ICE、SGX、HKEX 交易所原生接口 | https://www.eurex.com/ex-en/support/technology/t7 等 | X | 通常需 C 库或 FIX/二进制协议，需会员或 ISV 资质 | 会员证书 | 本交易所 | 例如 HKEX OAPI 为 RHEL 的 C 库，需认证；Trading Technologies 等 ISV 负责对接（已核实）。个人和小团队不可行，改走 IB 或 FCM |

参考 SDK（各取两个流行实现）：

- IB：官方 TWS API https://github.com/InteractiveBrokers/tws-api ；Client Portal Web API 的 Go 封装 https://github.com/tomlister/ibclient （较早期，功能不全，已核实）；Python 封装 https://github.com/Voyz/ibind （451 星，已核实）。TWS 套接字协议有社区纯 Go 实现，是否值得采用需评估（未核实）。
- Tradovate：官方示例 https://github.com/tradovate/example-api-js ；社区 Go 客户端本轮未找到成熟实现（未核实）。
- Rithmic：官方提供 Protocol Buffers 定义与示例，非公开仓库，需向 Rithmic 申请开发包。社区封装多为 Python（如 pyrithmic）（未核实）。
- Databento：https://github.com/databento/databento-python 、https://github.com/databento/databento-rs 。

海外期货的现实结论：大多数 HTTP/WebSocket 的接入都挂在经纪商之下（Tradovate、Ironbeam），交易所原生接口基本不对个人开放。建议 IB 一个适配器覆盖多交易所，Tradovate 做第二个（纯 Go）。注意 CME 的实时行情有交易所许可费，用户需自行订阅。

### 2.3 C. 外汇

| 候选 | 官方文档 URL | 优先级 | 需 CGO/网关 | 鉴权 | 覆盖与功能 | 准入与费用 |
| --- | --- | --- | --- | --- | --- | --- |
| OANDA v20 REST | https://developer.oanda.com/rest-live-v20/introduction/ | P0 | 无（REST + HTTP 流式） | 个人访问令牌（Bearer） | 外汇与 CFD；账户、订单、成交、持仓、交易记录、定价；2005 年起的历史 K 线（5 秒到月）；有 bid/ask；流式定价与交易流。公开限额：每秒 120 次请求，每 IP 20 个流（已核实） | 有免费 fxTrade Practice 模拟账户，接口与实盘一致（已核实）。OANDA Global Markets 实体不可用 v20（已核实）。需确认用户所在地区可用 |
| cTrader Open API | https://openapi.ctrader.com/ | P0 | 无（protobuf over TCP/WebSocket，另有 JSON 模式） | OAuth2 应用（client id/secret）+ 账户 token | 凡使用 cTrader 平台的经纪商（Pepperstone、IC Markets 等）；行情订阅、下单、持仓、品种列表。同一套协议覆盖多家经纪商，性价比最高 | 需注册应用并获 Spotware 审批；账户在支持 cTrader 的经纪商开设。Go SDK 已有（见下） |
| Interactive Brokers | 见 2.2 | P0（复用） | 本地网关 | - | 外汇现货与 IDEALPRO | 同 2.2 |
| IG（REST + Streaming） | https://labs.ig.com/ | P1 | 无（REST + Lightstreamer 流） | API key + 账户登录，会话令牌；会话有时长限制 | 外汇、指数、大宗、股票、加密 CFD；有 REST 与 FIX | 个人开户即可申请 API key；Lightstreamer 协议需自实现（无官方 Go 客户端，未核实）。各地监管不同，部分地区不可用 |
| Saxo OpenAPI | https://www.developer.saxo/ | P1 | 无（REST + WebSocket 流） | OAuth2 + 刷新令牌 | 外汇、债券、期货、股票、期权等多资产；有沙盒 | 默认可免费获取外汇与约 5000 只可在线交易债券的流式价格（Saxo 页面所述，已核实）。需开 Saxo 账户；机构有 FIX |
| Capital.com | https://open-api.capital.com/ | P1 / P2 | 无（REST + WebSocket） | API key + 会话，会话约 10 分钟需保活（来自第三方整理，已核实） | 外汇与 CFD；有 demo | 按地区开放，需核实用户所在地 |
| MetaTrader 4/5 云桥（MetaApi、MetaTraderAPI 等） | https://metaapi.cloud/docs | P2 | 云桥（第三方托管终端，REST/WebSocket） | 云服务 API token + MT 账户 | 任意 MT4/MT5 经纪商，下单、持仓、行情 | MetaApi 约 30 美元/月起 + 按量；其他云桥约 12-15 欧元或美元/账户/月（均为第三方公开价格，已核实）。账户凭证需交给第三方，有托管与隐私风险。MT5 官方 Python 包仅 Windows |
| FXCM | https://github.com/fxcm | P2 | REST + socket.io（旧接口，未核实当前状态） | token | 外汇与 CFD | 当前可用性和区域限制未核实 |
| Dukascopy | https://www.dukascopy.com/swiss/english/forex/api/fix-api | P2 | FIX 4.4，或 JForex（Java） | 专业客户资质 | 仅外汇，FIX API 使用净头寸模式（已核实） | 面向专业客户；历史 Tick 数据可公开下载（未核实） |
| LMAX、Forex.com/GAIN、Pepperstone | 各官网 | P2 / 间接 | LMAX 为 FIX；Pepperstone 经 cTrader 或 MT；Forex.com 有 REST（未核实） | - | - | Pepperstone 通过 cTrader Open API 或 MT 云桥间接覆盖，无需单独适配器 |

参考 SDK：

- OANDA：https://github.com/xtordoir/goanda （Go，REST v20 与流式定价）；https://github.com/davidhintelmann/Oanda-Go （Go，已核实）。
- cTrader：https://github.com/fxnity/ctrader 、https://github.com/diegobernardes/ctrader （两个 Go SDK，需 Go 1.22+；成熟度需评估，已核实存在）。协议 protobuf 定义可从官方仓库获取，也可以直接生成 Go 代码，减少对第三方库的依赖。
- IG：https://github.com/ig-python/trading-ig （Python，未核实）。
- Saxo：官方示例以 JavaScript、C#、PHP 为主，无打包 SDK（已核实），建议直接按 OpenAPI 文档自实现。

### 2.4 D. 债券与利率

| 候选 | 官方文档 URL | 优先级 | 可做成 | 需 CGO/网关 | 说明 |
| --- | --- | --- | --- | --- | --- |
| 美国财政部 FiscalData API | https://fiscaldata.treasury.gov/api-documentation/ | P0 | 只读数据 | 无 | 无需 key、无需注册；国债未偿余额、平均利率、拍卖结果、汇率等；filter/page 语法（已核实） |
| 财政部每日国债收益率曲线 | https://home.treasury.gov/resource-center/data-chart-center/interest-rates | P0 | 只读数据 | 无 | 官方按年的 CSV/XML，无需 key，各期限 par 收益率（已核实） |
| FRED API | https://fred.stlouisfed.org/docs/api/fred/ | P0 | 只读数据 | 无 | 免费 API key；80 万以上序列，含 DGS10 等国债收益率；与财政部同源但有滞后（已核实） |
| Interactive Brokers 债券 | https://www.interactivebrokers.com/campus/ibkr-api-page/twsapi-doc/ | P0（经 IB 适配器，不单独做） | 可交易 | 本地网关 | TWS API 中 `secType=BOND`，Symbol 为 CUSIP；美国国债佣金约面值 0.002%（首 100 万），最低 5 美元；无加价（已核实）。覆盖美债与公司债，不覆盖中国银行间 |
| Saxo 债券 | https://www.developer.saxo/ | P1 | 可交易 | 无 | 约 5000 只可在线交易债券有免费流式价格（已核实） |
| 中债估值（CCDC）收益率曲线 | https://yield.chinabond.com.cn/ | P1 | 只读数据 | 无 | 网页公开查询；商业使用与衍生产品需授权（页面声明，已核实）；Tushare `yc_cb` 属于单独权限接口（已核实）；AKShare 有 `bond_china_yield`、`bond_zh_us_rate`（已核实）。官方未提供稳定公开 API，抓取有合规与稳定性风险 |
| CFETS 中国货币网 | https://www.chinamoney.com.cn/ | P2 | 只读公告与指数 | 无 | 公告、CFETS 指数等公开；本币交易系统为银行间会员制，不对个人开放（已核实指数渠道含 CMDS 信息商接口与本币交易系统） |
| 国债期货（CFFEX：TS、TF、T、TL） | https://www.cffex.com.cn/ | P0（随国内期货适配器） | 可交易 | 随 CTP/天勤 | 已在 CFFEX 范围内，不单独做债券适配器。标的为可交割券篮子，需要「最便宜可交割券与转换因子」字段（见第 4 节） |
| 港交所 5 年期中国国债期货 | https://www.hkex.com.hk/ | P2 | 可交易 | 经 HK 期货经纪商或 IB | 2026-08-03 上市，人民币计价，2026-08-03 至 2027-07-30 交易费五折（已核实）。经 IB 适配器自然覆盖 |
| 债券 ETF | 视为股票 | P2 | 可交易 | 视交易所/券商 | 按股票处理，不做债券专用逻辑 |
| 交易所债券（上交所、深交所）经券商 | 券商柜台，如 XTP、QMT | P2 | 可交易 | 通常 CGO 或本地客户端 | openctp 支持债券仿真（已核实）；真实交易需证券账户与柜台权限，范围超出本次 |
| Tradeweb、MarketAxess、Bloomberg | 各官网 | X | 机构 FIX 与专有 API | - | 需机构资质、会员与合同，个人和小团队不可得 |
| 中亿汇达 Comstar（银行间） | vn.py 有网关 | X | 机构 | CGO | 银行间市场机构接入，不适合 |

TreasuryDirect（个人购买美国国债/储蓄债）：本轮未查到面向个人的下单 API，结论为不可程序化交易，只能读拍卖和证券数据（该结论依赖既有知识，未核实）。

务实结论：

- 债券做成只读数据源：FiscalData、财政部收益率曲线、FRED（以及可选的中债曲线）。这些不需要账户和交易语义，建议作为一个独立的 `datasource` 概念，不要塞进 `BanExchange` 的下单接口。
- 能交易的债券：IB（美债、公司债等）、Saxo；国内为国债期货（CTP/天勤）。
- 中国银行间现券：个人无渠道，机构需 CFETS 会员，不做。

### 2.5 E. 通用协议：FIX 与 quickfixgo

| 项 | 结论 |
| --- | --- |
| 库 | https://github.com/quickfixgo/quickfix ：支持 FIX 4.0 至 5.0SP2、FIXT 1.1，Go 1.21+，会话存储可选 SQL、MongoDB、文件、内存，日志、故障转移（已核实）。主要生成代码仓库（如 enum）版本较旧（enum 最新 v0.1.0，2023-01，已核实），最近发布时间本轮未核实 |
| 覆盖的接入点 | IG FIX、Saxo FIX、Dukascopy FIX 4.4、IBKR FIX CTCI、LMAX、Tradeweb、MarketAxess、各 FCM 的 FIX（Ironbeam 等）、大多数机构场所 |
| 门槛 | FIX 多为机构服务：IBKR FIX 每月最低佣金 1500 美元；Dukascopy 为专业客户；Tradeweb 与 MarketAxess 需会员 |
| 方言 | 自定义 tag、登录方式、会话重置规则、品种标识都不同，「通用 FIX 适配层」实际仍要每家一份映射 |
| 建议 | 暂不先做。等出现两个以上目标 FIX 场所时，抽取一个很薄的 `fixsession` 辅助包（会话、心跳、重连、NewOrderSingle 与 ExecutionReport 与 `banexg.Order` 的基础映射），各场所只写差异映射。这符合项目「最少代码、不提前设计」的准则 |

## 3. 国内期货的准入与监管要求

已核实：中国证监会《期货市场程序化交易管理规定（试行）》（公告〔2025〕12 号），2025-06-13 发布，2025-10-09 起施行。施行前已从事程序化交易者，须自施行之日起 6 个月内满足第七至十二条要求（即约 2026-04-09 前）。

要点：

1. 程序化交易定义为通过计算机程序自动生成或下达交易指令。高频交易以报撤单频率与笔数判断，具体标准由交易所制定。
2. 从事程序化交易前须向期货公司报告并收到确认后方可交易；报告内容含账户信息、交易软件名称与基本功能、开发主体等；高频者另需报告策略类型、最高报撤单频率、服务器所在地、测试报告、应急方案等。
3. 期货公司需定期核查，未按规定报告且督促不改的，期货公司应拒绝其继续开仓。
4. 期货公司不得向客户开放交易信息系统管理权限；程序化交易者不得利用系统对接非法经营期货业务。
5. 非期货公司会员直接接入交易所的，不得从事高频交易。
6. 加强主机托管与席位管理，交易所对异常报撤单实时监控。

对 banexg 的含义：

- 每个国内期货适配器的文档要写明：用户需自行完成程序化交易报备，适配器只提供技术对接，不代办。
- 看穿式监管：CTP 直连需要期货公司发放的 AppID 与授权码（vn.py 与 goctp 文档都要求 AppID、授权码字段，已核实）。天勤的资料称用户无需向期货公司申请 AppId 即满足看穿式信息采集要求（2019 年知乎资料，需核实当前状态）。openctp TTS 仿真无需 AppID（已核实）。
- 适配器应内置报撤单频率限速（`RateLimit`），并支持用户配置上限，避免触发交易所异常交易监控。`china/readme.md` 已收集各所异常交易监控标准链接。
- 实盘需在期货公司开户（vn.py 文档：联系客户经理开通接口权限，已核实）。

## 4. 共性领域模型对照

下表对比三类新市场与现有数字货币永续、股票，指出统一接口应新增或泛化的字段。

### 4.1 期货（国内与海外）

| 概念 | 说明 | 与数字货币永续的差异 | 与股票的差异 | 建议字段 |
| --- | --- | --- | --- | --- |
| 合约月份与到期 | 每个品种有多个月份合约，到期后失效；CZCE 年月 3 位，其余 4 位（china 已处理） | 永续无到期；数字货币交割合约才有 | 股票无到期 | `Expiry`、`DeliveryMonth`、`LastTradeDate` |
| 主力连续与换月 | 主力合约按持仓量或成交量判定，连续合约由换月规则拼接，需要复权/价差处理 | 无 | 无 | `ContinuousSpec{Rule, RollDay, AdjustMode}`，作为派生视图，不是真实合约 |
| 合约乘数 | 每手对应的标的数量，决定价值 | 永续有合约面值 `contractSize` | 股票每手 100 股类似但固定 | `ContractSize`（china 的 `multiplier`） |
| 最小变动与涨跌停 | `price_tick`、涨跌停板（国内期货有，海外 CME 为动态价格带） | 永续无涨跌停，有价格限制 | A 股有涨跌停 | `PriceTick`、`LimitUpPct/LimitDownPct` 或 `PriceBand` |
| 保证金 | 按比例，交易所与期货公司分层，随结算与节假日调整；可有投机/套保/套利档 | 永续有杠杆档位与维持保证金 | 股票现金交易为主，融资融券另算 | `MarginRate`（初始与维持）、`MarginBySide`；`GetLeverage` 可用 1/保证金率 |
| 每日结算价与逐日盯市 | 每日按结算价计算盈亏并划转，结算价不等于收盘价 | 永续按标记价与资金费率结算 | 股票无逐日盯市 | `SettlePrice`、`PreSettlePrice`；持仓同时记录「昨结算盈亏」与「浮动盈亏」 |
| 开平标志与平今平昨 | 持仓分多/空双边，订单有开仓、平仓、平今、平昨；SHFE/INE 平今与平昨手续费与规则不同 | 多数交易所用 `reduceOnly` | 股票无 | `OffsetFlag`（Open/Close/CloseToday/CloseYesterday），持仓拆 `TodayQty` 与 `YdQty`。china 已有 `closeToday` 参数 |
| 持仓模式 | 国内期货为对冲（多空双向），海外净头寸或对冲视柜台 | 永续有单向与双向 | 股票为净持仓 | `PositionMode`（Net/Hedge） |
| 日盘夜盘与交易日 | 夜盘归属下一交易日；各品种时段不同；节假日不同于自然日 | 7x24 | 单一连续时段 | `TradingSession`、`TradingDay` 字段与交易日历服务 |
| 交割 | 实物或现金交割，交割月前套保与个人持仓限制（如不允许个人客户持有至交割月） | 永续无 | 无 | `DeliveryType`、`FirstNoticeDate`；风控提示 |
| 手续费 | 按手或按成交金额万分比，平今不同 | 按成交额百分比，分 maker/taker | 佣金加印花税等 | 沿用 `Fee{Unit, Val, ValCT, ValTD}` |
| 合约符号 | 品种加年月，交易所后缀 | `BTC/USDT:USDT` 风格 | 代码加交易所 | 沿用 `PriceSymbolParts` 思路，增加 `Product`（品种）与 `Series`（连续）层 |

### 4.2 外汇

| 概念 | 说明 | 与数字货币的差异 | 与股票的差异 | 建议字段 |
| --- | --- | --- | --- | --- |
| 点（pip）与点值 | 多数货币对 pip 为 0.0001，日元对 0.01；点值需换算到账户币种 | 数字货币按价格精度，无 pip | 股票按最小价位 | `PipSize`、`PipValue(accountCcy)`、`PricePrecision`（含 pipette） |
| 手数（lot） | 标准手 10 万基础货币，迷你与微型手；OANDA 按单位数，MT 按手 | 数字货币按币数量 | 股票按股数 | `LotSize`、`MinLots`、`LotStep`，数量统一内部用基础货币单位 |
| 点差 | 经纪商 bid/ask 即成本，无显式手续费或加佣金 | 有订单簿，maker/taker | 有买卖盘 | Ticker 必须同时有 bid 与 ask，K 线可选 bid/ask/mid 价格类型 |
| 隔夜利息 swap | 持仓跨越结算时刻按利差计息，周三三倍 | 永续有资金费率（周期固定） | 股票无（融资有利息） | `SwapLong`、`SwapShort`、`RolloverTime` |
| 无中心化交易所 | 报价来自经纪商或流动性提供商，同一货币对各家价格不同，成交价依赖经纪商 | 有交易所与订单簿 | 有交易所 | 适配器 ID 即经纪商；不假设全局市场价 |
| 24x5 | 周日晚到周五晚连续交易，周末休市；各经纪商时点略有不同 | 24x7 | 有交易时段 | `TradingHours`，K 线补洞策略要避开周末 |
| 保证金与杠杆 | 按品种杠杆，监管按地区限制（如欧洲 1:30） | 永续有杠杆档位 | 无或融资 | `Leverage` 按品种；沿用 `GetLeverage` |
| 净额与对冲持仓 | OANDA 美国账户为 FIFO 净额，其他地区可对冲；MT4 可对冲，MT5 视账户 | 永续有单向/双向 | 净持仓 | `PositionMode`（同期货） |
| 持仓表示 | 一个货币对多笔「成交单」（trade），各有开仓价 | 通常一个持仓 | 一个持仓 | 增加 `Trade` 实体（OANDA 称 trade，MT 称 position） |

### 4.3 债券

| 概念 | 说明 | 建议字段 |
| --- | --- | --- |
| 票面利率与付息 | 票面利率、付息频率、起息日 | `Coupon`、`CouponFreq`、`IssueDate` |
| 到期日 | 一次性到期，另有可赎回、可回售 | `Maturity`、`CallSchedule` |
| 净价、全价、应计利息 | 市场多按净价报价，成交结算用全价 = 净价 + 应计利息；应计利息依赖计息规则（ACT/ACT、30/360 等） | `CleanPrice`、`DirtyPrice`、`AccruedInterest`、`DayCount` |
| 收益率 | 到期收益率 YTM、即期与 par 收益率；中国银行间常按收益率报价与成交 | `Yield`、`YieldType`；订单可 `QuoteBy`（Price/Yield） |
| 久期与凸性 | 利率敏感度，用于风控与对冲比率 | `Duration`、`DV01`（可选，通常由数据源给） |
| 报价与最小变动 | 美债报价以 1/32 或 1/64 点；中国交易所按元，银行间按收益率 | `PriceTick` 之外增加 `QuoteConvention`（Decimal、32nds、Yield） |
| 场外询价 | 多数债券场外成交，RFQ、做市商双边报价、一对一询价，无中央订单簿 | 订单类型需支持 RFQ；`FetchOrderBook` 可能不可用，退而求其次是 `FetchQuote` |
| 标识 | CUSIP、ISIN、中国债券代码 | `Identifiers{CUSIP, ISIN, Local}` |
| 面值与手数 | 面值 100 或 1000，美债最小 1000 美元，债券 ETF 按份额 | `FaceValue`、`MinTradeUnit` |
| 国债期货特有 | 可交割券篮子、转换因子、CTD、基差 | 仅在期货规格中增加 `DeliverableBasket`（只读参考） |
| 税与结算 | T+0 或 T+1 结算、全价净价清算 | `SettleCycle` |

### 4.4 与数字货币永续和股票的整体对照

| 维度 | 数字货币永续 | 股票 | 期货（国内/海外） | 外汇 | 债券 |
| --- | --- | --- | --- | --- | --- |
| 到期 | 无 | 无 | 有，换月 | 无（现货滚动） | 有 |
| 市场结构 | 中心化交易所订单簿 | 交易所订单簿 | 交易所订单簿 | 经纪商报价，OTC | 多为 OTC，部分交易所 |
| 交易时间 | 7x24 | 分时段 | 日夜盘，海外近 24x5 | 24x5 | 视市场 |
| 价格形态 | 成交价与标记价 | 成交价 | 成交价、结算价 | bid/ask | 净价、全价、收益率 |
| 融资成本 | 资金费率 | 融资利息 | 保证金占用与结算盈亏 | swap | 应计利息、回购 |
| 开平 | 无或 reduceOnly | 无 | 有 | 无（净额模式下隐含） | 无 |
| 持仓 | 净或双向 | 净 | 对冲 | 净或对冲 | 净 |
| 杠杆与保证金 | 档位保证金 | 现金为主 | 比率保证金 | 比率保证金 | 现金为主 |
| 数量单位 | 币数量或张 | 股（手 100） | 手 | 单位或手 | 张或面值 |
| 现有 banexg 复用度 | 基准 | 部分（china/stocks） | china 与 `Fee`、`GetLeverage` 可复用 | 需新增 pip、swap、lot | 需新增债券专用字段 |

设计提示（遵循项目既有做法「可选能力通过可选接口提供，调用方类型断言使用」）：

- 在 `Market` 上通过 `Info` 扩展或新增子结构承载期货、外汇、债券的专用字段，不要把它们全塞进 `BanExchange` 主接口。
- 开平标志、结算价、点值、应计利息等用可选接口（如 `FuturesCapability`、`ForexCapability`、`BondCapability`），与现有 `PriceSymbolCapability` 保持同一风格。
- 下单参数用 `params` 传递 `offset`、`closeToday` 等（china 已有先例），减少对核心签名的改动。
- 债券只读数据源建议独立于交易所接口，避免给只读源实现一堆 `HasFail` 的方法。

## 5. 不推荐及理由

| 候选 | 理由 |
| --- | --- |
| 自研 CTP 协议纯 Go 实现 | FTD 协议为私有二进制，需逆向且违反 SDK 许可，看穿式认证依赖官方库加密，风险和维护成本极高 |
| 直连 SHFE、DCE、CZCE、CFFEX、GFEX 等交易所交易接口 | 仅会员（期货公司）可接入，个人与普通团队不可得 |
| Eurex T7、ICE、SGX、HKEX OAPI 等交易所原生接口 | 需会员或 ISV 资质，二进制协议和 C 库，个人不可得；改走 IB 或 FCM |
| Tradeweb、MarketAxess、Bloomberg 债券交易接口 | 机构会员与合同；FIX 配置因机构而异 |
| CFETS 本币交易系统、中亿汇达 Comstar | 银行间会员制 |
| 把 MetaApi 等云桥作为首选外汇方案 | 需把交易账户凭证交给第三方，有隐私与托管风险，且按账户长期付费；cTrader 与 OANDA 已覆盖主流需求。仅在用户必须使用 MT4/MT5 经纪商时作为 P2 |
| 使用公开行情页面抓取（新浪、东方财富）作为核心行情源 | 非官方、易变、有合规风险；仅作测试兜底 |
| 第一阶段做通用 FIX 适配层 | 方言差异大，目标场所多为机构门槛，收益低 |
| TreasuryDirect | 未发现个人下单 API，不适合作为交易渠道 |
| Tradovate 的 prop 与评估账户 | 官方明确不可申请 API（已核实），文档中提醒用户 |
| Databento 实时流（作为 P0） | 无 Go 客户端，自有 TCP 协议；历史数据足够起步 |

## 6. 建议实施顺序

阶段 0（前置，半周到一周）：领域模型补齐

1. 在 `types.go` 层确定期货、外汇、债券的可选能力接口与字段（见 4.4 的设计提示），并以 china 的 `markets.yml` 字段为蓝本确认期货规格。
2. 为期货加入 `Expiry`、`OffsetFlag`、`TradingDay`、`SettlePrice`；为外汇加入 `PipSize`、`LotSize`、`Swap`；为债券做独立 `datasource` 概念，暂不扩展交易接口。
3. 补充 china/ 的交易日历与到期日（可先从各所官网静态整理）。

阶段 1（P0，纯 Go，优先出可用成果）

1. OANDA v20（外汇，结构最简单，REST + 流，有免费模拟账户，适合验证外汇模型）。
2. 天勤 TqSdk DIFF 适配器（国内期货，WebSocket，不需 CGO）；参考 pseudocodes/tqsdk-go，先做行情与 K 线，再做交易。
3. 债券只读数据源：FiscalData、财政部收益率曲线、FRED。

阶段 2（P0/P1，覆盖面扩大）

1. cTrader Open API（一个适配器覆盖多家外汇经纪商）。
2. Interactive Brokers 适配器（Client Portal Web API 优先，其次 TWS 协议），一次覆盖海外期货、外汇、债券；README 里明确本地网关要求。
3. Tradovate（海外期货，纯 Go，需 1000 美元账户和 25 美元/月，需用户自备）。
4. Databento 历史数据（HTTP，作为海外期货历史 K 线的数据源）。

阶段 3（P1，带 CGO 的可选构建）

1. CTP 适配器（`//go:build ctp`），基于 go2ctp 或自写薄封装；先用 openctp TTS 仿真环境做集成测试，再接真实期货公司。
2. 国债期货随 CTP 与天勤自动覆盖（CFFEX）。
3. IG、Saxo（含债券）。

阶段 4（P2，按需）

- Rithmic、CQG、Ironbeam（需合作 FCM 与合规测试）。
- FIX 薄会话层（quickfixgo），首个用例例如 IG 或 Saxo 的 FIX。
- MetaTrader 云桥、Capital.com、FXCM、Dukascopy。
- 中债曲线抓取（先确认授权条款）、港交所国债期货（经 IB）。

验收建议：每个适配器都要有「仿真账户集成测试」「`Has` 能力表」「限速配置」「文档中的准入与风险提示」；国内期货文档必须包含第 3 节的程序化交易报备说明。

## 7. 待核实事项清单

1. 天勤 DIFF 协议的使用条款、是否允许第三方 Go 客户端商用、免费版实盘支持的期货公司名单、tqsdk-go 的许可证与活跃度。
2. 天勤当前是否仍免除用户向期货公司申请 AppID。
3. CTP SDK 的再分发条款，是否可以在仓库中附带头文件或动态库。
4. 各交易所官网可抓取的结算参数、合约规格端点（用于自动生成 `markets.yml`）。
5. TWS 套接字协议的社区纯 Go 实现（是否值得采用）。
6. TradeStation、FXCM、Forex.com 的当前 API 状态，以及 IG Lightstreamer 的 Go 实现方案。
7. quickfixgo 最近一次发布时间与维护状态。
8. cTrader 两个 Go SDK 的成熟度，或直接用官方 protobuf 自行生成。
9. Tradovate 的 CME 行情许可费用（本轮仅见第三方文章数字）。
10. TreasuryDirect 是否有面向个人的程序化接口。

## 8. 主要来源

- 证监会《期货市场程序化交易管理规定（试行）》：https://www.gov.cn/gongbao/2025/issue_12226/202508/content_7036966.html
- openctp：https://github.com/openctp/openctp 、http://www.openctp.cn/TTS-CTPAPI.html
- go2ctp：https://github.com/pseudocodes/go2ctp
- tqsdk-go：https://github.com/pseudocodes/tqsdk-go ；天勤文档：https://doc.shinnytech.com/tqsdk/latest/dev_framework.html ；专业版说明：https://tqsdk-python.readthedocs.io/en/latest/profession.html
- vn.py 交易接口：https://www.vnpy.com/docs/cn/community/info/gateway.html
- Tradovate 与期货 API 对比：https://thortradecopier.com/blog/futures-trading-apis-compared 、https://crosstrade.io/blog/tradovate-api-add-on-fee-cme-license-webhook
- Databento 价格：https://stockmarketstack.com/tools/databento
- IB 接口说明：https://fincodelabs.com/en/blog/interactive-brokers-api-key 、https://interactivebrokers.github.io/cpwebapi
- IB 债券合约：https://www.interactivebrokers.com/docs/tws-api/contracts/bonds
- OANDA：https://www.oanda.com/sg-en/platforms/rest-api 、https://github.com/xtordoir/goanda
- cTrader：https://openapi.ctrader.com/ 、https://github.com/fxnity/ctrader
- Saxo：http://www.home.saxo/en-hk/platforms/api
- Dukascopy FIX：https://www.dukascopy.com/swiss/english/forex/api/fix-api
- MetaApi 价格对比：https://www.api2trade.com/blog/api2trade-vs-metaapi
- FiscalData：https://apisforpeople.com/entries/treasury-fiscal-data-api ；收益率曲线：https://www.quadesto.com/blog/free-treasury-yield-curve-data
- AKShare 债券：https://akshare.akfamily.xyz/data/bond/bond.html ；Tushare 收益率：https://tushare.pro/wctapi/documents/201.md
- 中债指数声明：http://yield.chinabond.com.cn/cbweb-mn/indices/single_index_query?locale=
- 港交所国债期货：https://www.chnfund.com/article/AR20260802015600477
- quickfixgo：https://github.com/quickfixgo/quickfix
- HKEX OAPI 与 ICE API 变更（TT 公告）：https://tradingtechnologies.com/support-updates/sgx-delisting-of-single-stock-futures-hkex-introduction-of-new-contracts-on-partition-3-and-more
