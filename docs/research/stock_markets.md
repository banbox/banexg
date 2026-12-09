# 股票市场接入调研（券商 / 数据商 API 选型）

调研日期：2026-12-07。信息来自官方文档与 2026-09 至 2026-11 的第三方评测、社区帖。标注「待核实」的条目只有二手来源，落地前须再对官方文档确认。价格、限频、准入条件变动频繁，以官方页面为准。

## 0. 结论速览

1. 股票市场不能像加密所一样直连，需要「券商 API（交易 + 行情）」加「数据商 API（行情 / 基本面 / 复权 / 公司行动）」两类接入点。banexg 的 `BanExchange` 应在股票场景拆为「Broker 适配器」和「DataVendor 适配器」，后者只实现只读的可选接口。
2. 纯 HTTP/WebSocket、无需本地网关、Go 无需 CGO 的券商，当前最合适的是：Longbridge（HK/US/A股通行情，官方 Go SDK）、Webull OpenAPI（US/HK/A股通/JP，官方 Go SDK，HTTP + MQTT + gRPC）、Alpaca（US，官方 Go SDK）、Tiger（US/HK/SG/AU/A股，OAuth2 或 RSA 签名，官方 SDK 无 Go，但协议是 HTTP）、KIS 韩投（KR + 美/港/日/中，REST + WS）。
3. 需要网关的：IBKR TWS（socket，需 IB Gateway 登录）与 IBKR Client Portal Gateway（Java 网关，每日浏览器登录）；Futu/moomoo（OpenD，protobuf over TCP）；kabuステーション（Windows 应用常驻）。这些覆盖面很广但与「纯 Go 无网关」目标冲突，只作为可选后端。
4. A 股个人实盘 API 的合规现状：2025-07-07 起沪深北《程序化交易管理实施细则》生效，加上 2026-09 起社区反映多家券商收紧或关停 miniQMT 零售通道。不建议把 A 股个人实盘直连作为 P0。A 股推荐「行情 / 复权 / 基本面走数据商，交易走 Longbridge、Webull、Tiger、Futu 的沪深港通通道（仅北向标的）」。
5. 数据商首选：Massive（原 Polygon.io，US 深度）、EODHD 或 Twelve Data（全球 EOD / 复权 / 公司行动）、Tushare + AKShare（A 股，需注意授权与稳定性）。FMP 作为基本面补充。

## 1. 推荐接入点清单

优先级定义：P0 = 第一批实现；P1 = 第二批；P2 = 有需求再做。「需网关」指是否要求用户本机常驻非本项目进程。

### 1.1 券商（交易 + 行情）

| 接入点 | 覆盖市场 | 官方文档 | 协议 / 鉴权 | 需网关 | 优先级 |
|---|---|---|---|---|---|
| Longbridge OpenAPI | HK、US（含 OPRA 期权）、CN 行情（A股）；交易 HK/US | https://open.longbridge.com/docs | REST + 自有二进制 WebSocket 协议（quote/trade 两条 ws）；OAuth2（推荐，Bearer，自动刷新）或 AppKey/Secret/AccessToken | 否 | P0 |
| Webull OpenAPI | US、HK（仅 developer.webull.hk 站点）、A股（沪深港通）、JP、SG/AU/TH（US 股票/ETF） | https://developer.webull.com/apis/docs ；HK：https://developer.webull.hk/api-doc | HTTP（交易/快照/历史）+ MQTT（行情推送）+ gRPC（订单事件）；App Key/Secret 签名；Connect API 为 OAuth2（第三方平台，需审批） | 否 | P0 |
| Alpaca | US 股票/ETF/期权/加密 | https://docs.alpaca.markets | REST + WebSocket；API Key/Secret 头；Broker API 另有 | 否 | P0（美股最易落地，有 paper） |
| Tiger Open API | US、HK、SG、AU、A股（股票/期权/期货/窝轮） | https://docs.itigerup.com/docs/faq 、 https://docs-en.itigerup.com | HTTP + Protobuf over TLS 推送；个人用户 OAuth2（授权最长 15 天），机构/TBHK 用 RSA 签名（tiger_id + 私钥） | 否 | P1 |
| KIS（한국투자증권） | KR；海外：US、HK、JP、上海/深圳、越南；国内外期货期权 | https://apiportal.koreainvestment.com | REST + WebSocket；AppKey/Secret 换 OAuth2 token（24 小时，签发每分钟 1 次） | 否 | P1（韩国唯一成熟入口） |
| Futu / moomoo OpenAPI | HK、US、CN(A股通)、SG、MY、JP 等 | https://openapi.moomoo.com/futu-api-doc/en | OpenD 网关 + 自有协议（`FT` 头 + protobuf，RSA/AES），TCP 11111；账户走 OpenD 登录 | 是（OpenD） | P1（覆盖强、协议公开，社区 Go SDK 可参考） |
| Interactive Brokers | 全球 150+ 市场（US/HK/JP/UK/EU/IN/AU/SG/KR 等） | https://www.interactivebrokers.com/campus/ibkr-api-page/webapi-doc/ ；OAuth2：https://www.interactivebrokers.com/docs/web-api/authentication/oauth-2/introduction | 见 2.1 | 视方式（见下） | P1（Web API 方式），TWS socket P2 |
| Charles Schwab Trader API | US 股票/期权 | https://developer.schwab.com | OAuth2；access 30 分钟、refresh 7 天必须人工浏览器重登；无沙箱；非订单请求 120/分钟 | 否 | P2（7 天重登不适合无人值守） |
| Tastytrade | US 股票/期权/期货/加密 | https://developer.tastytrade.com | OAuth2（access 15 分钟）；行情走 dxFeed DXLink WebSocket（token 24 小时） | 否 | P2 |
| Tradier | US 股票/期权 | https://docs.tradier.com | REST + 流式；Bearer token | 否 | P2（期权场景再做） |
| Saxo OpenAPI | 欧洲为主的多资产全球市场 | https://www.developer.saxo | REST + WebSocket 流；OAuth2/SAML2；模拟环境提供 24 小时 token | 否 | P1（欧洲主入口，需 Saxo 账户） |
| Trading 212 Public API | 欧洲 ISA/Invest（US/EU/UK 股票） | https://docs.trading212.com | REST；API Key:Secret 的 HTTP Basic；**Beta**，仅 Invest 与 Stocks ISA，仅主账户币种，无多币种账户 | 否 | P2（Beta，能力受限） |
| Zerodha Kite Connect | IN（NSE/BSE/F&O） | https://kite.trade/docs/connect/v3/ | REST + WebSocket；api_key + 每日登录 request_token，access_token 每日午夜失效；下单需静态 IP | 否 | P1 |
| Upstox API | IN | https://upstox.com/developer/api-documentation | REST + WS；OAuth2，token 每日 03:30 IST 失效；API 单笔费用随政策变（待核实） | 否 | P2 |
| Dhan / Fyers / Angel One SmartAPI | IN | 各家官网 | 订单 API 免费；Dhan 数据 API 收费（约 499 INR/月）；Fyers 官方有 Go SDK（待核实） | 否 | P2（待核实，Zerodha 之外的备选） |
| kabuステーション API（三菱UFJ eスマート証券） | JP 现物/信用/先物OP | https://kabucom.github.io/kabusapi/ptal/ | 本地 REST + WebSocket（连本机 kabuステーション）；要求 Professional 级别并有近期成交；发注 5 req/s、情报 10 req/s；据报道已要求手机认证（待核实） | 是（Windows 应用常驻） | P2 |
| 立花証券 e支店 API | JP 现物/信用 | https://www.e-shiten.jp/e_api/ | HTTP(URL 请求) 单一入口，无需特定 OS；免费；日本股票专用；文档风格陈旧 | 否 | P2 |
| Webull Japan | JP 股票 + 美股/ETF/期权 | https://developer.webull.co.jp（站点由 Webull SDK 文档指向，待核实地址） | 同 Webull OpenAPI | 否 | 并入 Webull 适配器 |
| Kiwoom REST API / Toss Securities Open API | KR（2026-07 起 Kiwoom 支持美股；Toss 2026-08-13 正式上线，国内 + 美股） | 各家官网 | REST（Toss 无 WS，待核实） | 否 | P2（KIS 之后） |
| 中国券商 QMT/miniQMT/PTrade | A 股 | 迅投、恒生 | 本地客户端 + Python；PTrade 在券商云端跑 | 是（终端） | 不接入，见第 4 节 |

### 1.2 纯数据源

| 接入点 | 覆盖 | 官方文档 | 鉴权 / 限频 / 费用（2026-10~11 数据） | 优先级 |
|---|---|---|---|---|
| Massive（原 Polygon.io，2025-10-30 改名，旧域名与密钥仍有效） | US 股票、期权、指数、期货、外汇、加密 | https://massive.com/docs | API Key；免费 5 次/分钟、EOD、2 年历史；Starter $29、Developer $79（15 分钟延迟）、Advanced $199（实时、WebSocket）；各资产类别单独计费；商业用途 $2,499 起 | P0（US 数据） |
| EODHD | 60+ 交易所、15 万+ 代码、30 年历史，含基本面、公司行动、复权收盘价 | https://eodhd.com/financial-apis/ | API token；全球 EOD €19.99/月起，Fundamentals $59.99，All-in-One $99.99；免费仅 20 次/天且为 demo 代码；实时/期权为附加项；商用需另外套餐 | P0（全球 EOD 与公司行动） |
| Twelve Data | 90+ 交易所（按套餐 27~85+），含基本面与技术指标 | https://twelvedata.com/docs | API Key；免费 8 credits/分钟、800/天，含美股实时（非展示）；付费价格有 $29/$99/$329 与 $79/$229/$999 两套说法，**待核实**；每次请求按 credit 计 | P1 |
| Financial Modeling Prep (FMP) | 全球股票 + 基本面、财报三表、估值、公司行动 | https://site.financialmodelingprep.com/developer/docs | API Key；免费 250 次/天，付费约 $22/月（年付）起；最广覆盖需最高套餐 | P1（基本面） |
| Finnhub | 美股实时 + 基本面基础 + 新闻；国际市场与详细财报需付费 | https://finnhub.io/docs/api | API Key；免费 60 次/分钟，全局 30 次/秒；WS 50 个代码；免费层定位个人非商用，商用须书面批准 | P2 |
| Tiingo | 美股 EOD、IEX 实时、基本面 | https://www.tiingo.com/documentation | token；免费 50 次/小时、1000/天（待核实） | P2 |
| Alpaca Market Data | US（IEX 免费；SIP $99/月） | 同 Alpaca | 免费 200 次/分钟、30 WS 代码；Algo Trader Plus $99/月 | 随 Alpaca 适配器提供 |
| Yahoo Finance（非官方） | 全球 | 无 | 无鉴权/凭 crumb cookie；无 SLA，曾有 48 小时中断；条款不允许商用 | 仅作兜底，不进主线 |
| Tushare Pro | A 股（行情、财务、指数成分、`adj_factor`） | https://tushare.pro/document/2 | token + 积分；120 分仅非复权日线，2000 分起约 200 次/分钟；协议为个人非商业使用 | P1（A 股数据，授权风险需标注） |
| AKShare | A 股/港/美/期货/宏观，爬虫聚合 | https://akshare.akfamily.xyz | 无鉴权；依赖东方财富/新浪等网页，易失效，2025 起东方财富反爬收紧；数据仅供学术 | P2（Go 难复用，只作字段参考） |
| 新浪 / 腾讯 / 东方财富 公共行情接口 | A 股/港股/美股快照 | 无官方文档 | 无鉴权，稳定性中等，无保障 | P2（兜底） |
| Baostock | A 股历史日线/分钟，免费 | http://baostock.com | 免费，日更约 17:30 | P2 |
| IEX Cloud | 已关停 | - | - | 不接入 |

### 1.3 参考 SDK（各取最流行的两个）

| 接入点 | SDK 1 | SDK 2 |
|---|---|---|
| Longbridge | https://github.com/longbridge/openapi-go （官方 Go） | https://github.com/longbridge/openapi （官方 Rust 核心 + 多语言） |
| Webull | https://github.com/webull-inc/webull-openapi-go-sdk （官方 Go） | https://github.com/webull-inc/webull-openapi-python-sdk |
| Alpaca | https://github.com/alpacahq/alpaca-trade-api-go （官方 Go，v3） | https://github.com/alpacahq/alpaca-py |
| Tiger | https://github.com/tigerfintech/openapi-python-sdk （Python/Java/C++/C#，无 Go；包名 tigeropen） | https://github.com/tigerfintech/openapi-java-sdk |
| KIS | https://github.com/koreainvestment/open-trading-api （官方样例） | https://github.com/Soju06/python-kis |
| Futu | https://github.com/hyperjiang/futu （Go，社区） | https://github.com/FutunnOpen/py-futu-api （官方 Python） |
| IBKR | https://github.com/scmhub/ibapi + https://github.com/scmhub/ibsync （Go，TWS socket，非官方） | https://github.com/ib-api-reloaded/ib_async （Python） |
| Schwab | https://github.com/tylerebowers/Schwabdev | https://github.com/alexgolec/schwab-py |
| Zerodha | https://github.com/zerodha/gokiteconnect （官方 Go） | https://github.com/zerodha/pykiteconnect |
| Saxo | https://github.com/SaxoBank/openapi-samples-js | https://github.com/SaxoBank/openapi-samples-python |
| Massive/Polygon | https://github.com/polygon-io/client-go （官方 Go，路径待核实是否迁移到 massive-com） | https://github.com/polygon-io/client-python |
| Tushare / AKShare | https://github.com/waditu/tushare | https://github.com/akfamily/akshare |
| kabu | https://github.com/kabucom/kabusapi | https://github.com/kabu-station（社区封装，待核实） |

注：Tiger、Saxo、KIS、kabu 等仓库地址凭文档指向与记忆整理，未逐个访问，实施前应各自打开确认。

## 2. 重点候选详述

### 2.1 Interactive Brokers：哪种适合「纯 Go、无本地网关」

| 方式 | 传输 | 登录 / 网关 | 适用 |
|---|---|---|---|
| TWS API | TCP socket，必须连接已登录的 TWS 或 IB Gateway | 官方不支持无头登录，需 GUI 登录窗口；Go 实现为非官方 `scmhub/ibapi` | 全功能但必须带网关 |
| Web API，Client Portal Gateway | HTTPS REST + WebSocket；个人账户经本地 Java 网关 | 每日需在同一机器浏览器登录，官方不支持自动化；每用户名同时仅一会话 | 个人账户的唯一 REST 路线，仍有网关 |
| Web API，OAuth 1.0a/2.0 | 请求直达 IBKR API 服务器，无网关 | OAuth 1.0a 面向第三方开发者与机构；OAuth 2.0 面向经批准的机构、顾问、介绍经纪（官方文档措辞：licensed Organizations, Financial Advisors, and IBrokers）；个人账户能否获得存在不确定（2026-04 有用户称被告知仅限非个人客户） | 唯一真正无网关路线，但个人用户拿不到 |
| FIX | 机构 DMA | 需机构资质 | 不考虑 |

结论：对个人用户，IBKR 无法同时满足「无网关」与「无人值守」。banexg 建议用 Web API（Client Portal 同一套 REST 端点，同时兼容 OAuth 直连），网关地址做成配置项，登录由用户或外部进程负责。IBKR 费用：API 本身无额外费用，需已入金的 IBKR Pro 账户，市场数据另收费。保持 P1，因为它是一个接入点覆盖日、英、欧、印、韩、新、澳的唯一选择。

### 2.2 Futu / moomoo

- 协议：OpenD 本地网关暴露 TCP 端口（默认 11111），二进制头 `FT` + protobuf 正文，InitConnect 阶段 RSA、之后 AES-CBC。SDK 官方有 Python/Java/C#/C++/JavaScript，Go 仅有社区实现。
- 覆盖：HK、US、CN(A股通)、SG、MY、JP；期权/期货/加密。
- 门槛：富途账户 + 完成 OpenAPI 问卷协议，行情权限按账户与行情卡分级。
- 取舍：协议公开、可纯 Go 实现，但仍需用户部署 OpenD，且浮点价格有精度问题（SDK 需四舍五入）。归为 P1 可选后端，不放 P0。

### 2.3 Longbridge

- 报价覆盖 HK（含窝轮、牛熊证）、US（含 OPRA 期权）、CN 股票/ETF/指数；交易支持 HK、US 股票与 ETF，窝轮/牛熊证 HK，期权 US。
- 限频：交易 API 30 秒内不超过 30 次，两次调用间隔不小于 0.02 秒；Quote 限频由 SDK 内部处理，Trade 需自行处理。
- 鉴权：OAuth2 为推荐方案，旧版 AppKey/Secret/AccessToken 仍支持。
- 官方 Go SDK 已有，且 `openapi-protocol` 仓库给出了 Go 的二进制协议实现，说明自研核心可行。

### 2.4 Webull OpenAPI

- 多站点：US（developer.webull.com）、HK（developer.webull.hk，覆盖 HK、US、A股沪深港通）、JP、SG/AU/TH。账号需开户，实盘审核 1~2 个工作日，沙盒 key 自动批准。API 本身免费，美股实时行情需单独订阅。
- 订单：US 支持限价、市价、止损、止损限价、MOO、MOC、碎股、盘前盘后；HK 支持增强限价。
- 协议三套：HTTP、MQTT（行情）、gRPC（订单事件），实现成本高于纯 REST+WS，但官方有 Go SDK，可参考而非重写。

### 2.5 Alpaca

- Trading API（`api.alpaca.markets` / `paper-api`）、Market Data（`data.alpaca.markets`）、Broker API（给开发 B 端用）。
- 数据：免费 IEX 实时（约占美股成交量 2.5%）+ 15 分钟延迟 SIP；$99/月为全 SIP + OPRA。公司行动与复权（raw/split/dividend/all）在数据 API 内提供。零佣金。
- 官方 Go SDK `alpaca-trade-api-go/v3`。美股首选，有纸面交易，利于 CI。

### 2.6 Tiger Open API

- 覆盖 US/HK/SG/AU/A股的股票、期权、期货，HK 含窝轮牛熊证；订单支持 MKT/LMT/STP/STP_LMT/TRAIL、附加订单、TWAP/VWAP 算法单。
- 官方说明服务地址内置为 `openapi.tigerfintech.com`，推送为 Protobuf over TLS；个人用户用 OAuth2（无需私钥，授权最长 15 天，需重新授权，需自动化续期方案），机构/TBHK 用 RSA 签名。
- 官方 SDK 无 Go，但 HTTP 协议公开，自研 Go 适配器可行。

### 2.7 KIS（한국투자증권）

- 限频：2026-04-20 公告，实盘 18 次/秒、模拟 1 次/秒，按 AppKey 计；新申请 3 天内 3 次/秒；WebSocket 单 AppKey 1 会话、合计 41 个订阅。access token 有效 24 小时，签发每分钟 1 次。
- 海外股票：美、港、日、沪深、越南；海外订单不支持市价（仅限价）。
- 其他韩国入口：Kiwoom REST（2026-07-02 起支持美股）、Toss（2026-08-13 正式）、LS、KB（Beta）。均晚于 KIS，P2。

### 2.8 A 股：个人实盘 API 合规现状

- 监管：2024 年证监会《证券市场程序化交易管理规定（试行）》，2025-07-07 沪深北三所同步实施《程序化交易管理实施细则》。高频认定：单账户每秒申报/撤单 ≥300 笔，或全日 ≥20,000 笔；高频账户需额外报告服务器位置、系统测试、应急方案并差异化收费；四类异常交易（瞬时申报速率异常、频繁瞬时撤单、频繁拉抬打压、短时大额成交）；全面暂停融券 T+0；沪深股通执行同样规则。券商对客户程序化交易承担管理责任。交易所口径称触发异常指标的主要是机构，普通个人正常交易不受影响。
- QMT/miniQMT（迅投）：本地客户端，Python 的 `xtquant`，要求 Windows 客户端常驻。券商准入门槛差异大，从 2 万到 100 万不等（社区报道，非官方）。**2026-09 社区帖称 miniQMT 零售通道进入关停/收紧流程，已有券商发正式通知，未开通的散户大概率不再新增**；该帖为二手评论，未点名券商与日期，须逐家券商确认。
- PTrade（恒生）：策略托管在券商云端运行，无本地进程，不暴露可供外部程序调用的下单 API，不符合 banexg「外部进程驱动」模型。
- 掘金量化等第三方平台：依赖券商合作通道，未做深入核实。
- 结论：A 股交易建议只做经 Longbridge / Webull / Tiger / Futu 的沪深港通通道（仅北向标的、仅限这些券商允许的品种），不直接对接 A 股券商柜台。A 股数据走 Tushare（需 token，注意非商用条款）。

### 2.9 Zerodha / Upstox / 其他印度券商

- Kite Connect：个人版免费但无行情；Connect 版 ₹500/月/应用（2026-11 数据，此前为 ₹2,000），含实时 WS 与历史 K 线；每日需重新登录；下单需静态 IP。
- Upstox：数据免费，每个订单 API 调用有费用；token 每日 03:30 IST 失效。
- Dhan 数据 API 约 ₹499/月，Fyers/Angel One 免费，均待核实。
- 印度共性：每日登录是无人值守的最大障碍，适配层需抽象「会话刷新器」接口。

### 2.10 日本

- kabuステーション API：REST + WebSocket，但必须在本机运行 kabuステーション（Windows）。要求 Professional 级别（信用/先物OP 开户 + 近期成交）。
- 立花証券 e支店 API：免费、无 OS 限制、仅日本现物与信用，社区反映文档与维护质量一般。
- 其他：Webull Japan OpenAPI 提供日本股票；SBI、松井、moomoo 证券未发现个人官方下单 API（二手来源，2026-07 时点）。
- 结论：日本市场优先走 IBKR / Webull JP / Futu，本地券商 API 为 P2。

### 2.11 欧洲 / 英国 / 新加坡 / 澳洲

- Saxo OpenAPI：REST + 流式 WebSocket，OAuth2，覆盖全部 Saxo 资产类别，提供含 100,000 模拟资金的 simulation 环境及 24 小时开发 token。欧洲主入口。
- Trading 212：官方公共 API 仍为 Beta，仅 Invest 与 Stocks ISA，订单只能用账户主币种。
- DEGIRO：无官方 API，只有逆向的非官方库，条款风险与稳定性均差，不推荐。
- IBKR、Tiger（SG/AU）、Webull（SG/AU）、Longbridge（SG 待核实）可覆盖新加坡/澳洲，英国与欧洲主要靠 IBKR、Saxo。

## 3. 市场覆盖矩阵

图例：T = 交易 + 行情；M = 仅行情/数据；(G) = 需网关；— = 不覆盖；? = 待核实。

| 接入点 | US | HK | CN(A股) | JP | UK | EU | IN | KR | SG | AU |
|---|---|---|---|---|---|---|---|---|---|---|
| Longbridge | T | T | M（行情；交易走 HK 通道待核实） | — | — | — | — | — | ? | — |
| Webull（多站点） | T | T | T（沪深港通） | T（JP 站） | — | — | — | — | T（US 股票/ETF） | T（US 股票/ETF） |
| Alpaca | T | — | — | — | — | — | — | — | — | — |
| Tiger | T | T | T | — | — | — | — | — | T | T |
| Futu/moomoo (G) | T | T | T（A股通） | T | — | — | — | — | T | — |
| IBKR (G 或 OAuth) | T | T | T（沪深港通） | T | T | T | — | T | T | T |
| KIS | T | T | T（上海/深圳） | T | — | — | — | T | — | — |
| Kiwoom / Toss | T（美股） | — | — | — | — | — | — | T | — | — |
| Schwab / Tastytrade / Tradier | T | — | — | — | — | — | — | — | — | — |
| Saxo | T | T | ? | T | T | T | — | ? | T | T |
| Trading 212 | T(受限) | — | — | — | T | T | — | — | — | — |
| Zerodha / Upstox 等 | — | — | — | — | — | — | T | — | — | — |
| kabu / 立花 | — | — | — | T | — | — | — | — | — | — |
| QMT / PTrade (G) | — | T（港股通） | T | — | — | — | — | — | — | — |
| Massive | M | — | — | — | — | — | — | — | — | — |
| EODHD | M | M | M | M | M | M | M | M | M | M |
| Twelve Data | M | M | M | M | M | M | M | M | M | M |
| FMP | M | M | M | M | M | M | M | M | M | M |
| Finnhub | M | 付费 | 付费 | 付费 | 付费 | 付费 | 付费 | 付费 | 付费 | 付费 |
| Tushare | — | — | M | — | — | — | — | — | — | — |

说明：IBKR/Saxo 的具体市场细分、各数据商对每个交易所的覆盖，以官方交易所列表为准，本表仅为方向性结论。

### 3.1 建议的十来个「接入点」

按市场归并的「接入点」（一个接入点 = 一个 banexg 交易所 ID，可对应多个后端）：

1. `alpaca`（US 交易 + 数据）
2. `longbridge`（HK/US 交易，A 股行情）
3. `webull`（US/HK/A股通/JP，多站点）
4. `tiger`（US/HK/SG/AU/A股）
5. `futu`（需 OpenD，HK/US/A股通/JP/SG）
6. `ibkr`（Web API，全球）
7. `kis`（KR + 海外）
8. `saxo`（欧洲）
9. `zerodha`（IN）
10. `massive`（US 数据）
11. `eodhd` 或 `twelvedata`（全球 EOD / 公司行动）
12. `tushare`（A 股数据）

## 4. 股票类共性领域模型

### 4.1 设计原则

1. 区分「Venue/Exchange（交易所 MIC）」与「Broker（接入点）」。加密所里二者同一，股票里是多对多：一个 Broker 可路由多个 Venue。`Market.Exchange` 字段应为 MIC（XNYS、XNAS、XHKG、XSHG、XSHE），接入点另存。
2. 代码规范：统一 `代码.后缀`，如 `AAPL.US`、`0700.HK`、`600519.SH`、`000001.SZ`、`7203.JP`。Longbridge 与 Futu 均采用类似表示，但大小写、前导零不同，适配层负责互转。
3. 交易规则做成「市场规则表」而非散落在代码里，按市场 + 板块 + 品种类型索引。
4. 可选能力走可选接口，类型断言，沿用 banexg 现有 `venue_*.go` 风格：
   - `CalendarProvider`（交易日历/时段）
   - `CorporateActionsFetcher`（公司行动）
   - `AdjustFactorFetcher`（复权因子）
   - `FundamentalsFetcher`（基本面/财务三表/估值）
   - `ShortableFetcher`（可卖空/借券费率）
   - `TickSizeProvider`（价位表）
   - `LotSizeProvider`（每手股数）
5. 数据商适配器只实现只读接口，`CreateOrder` 等返回 `ErrNotSupported`（沿用现有 errs 约定）。

### 4.2 概念清单

| 概念 | 建议建模 |
|---|---|
| 交易时段 | `Session{Kind: preopen_auction/pre/regular/lunch/post/closing_auction/overnight, Start, End, TZ}`，一个日历日可有多个；半日市在日历里覆写 |
| 交易日历 | `Calendar{MIC, Date → {open, close, sessions[], isHalfDay}}`，由数据商或固定规则 + 假日表生成；A 股存在周末调休上班日 |
| 复权 | 见 4.3 |
| 公司行动 | `CorpAction{Type: split/dividend/rights/bonus/spinoff/merger/symbol_change, ExDate, RecordDate, PayDate, Ratio, CashAmount, Currency}` |
| 基本面 | 财报三表（利润/资产负债/现金流，按 period+通报类型），估值（PE/PB/PS/EV-EBITDA/股息率），股本（总股本/流通股本）。不同数据商字段名差异很大，需要统一字段 + 原始 JSON 透传 |
| 最小交易单位 | `LotSize`（A 股 100 / 科创板 200 起 / 港股按股票 / 美股 1 或碎股）与 `AmountStep`，可碎股标志 `Fractionable` |
| 价位表 | `TickTable []{PriceFrom, PriceTo, Tick}`，市场 + 品种级 |
| 涨跌停 | `PriceLimit{Mode: fixed_pct/volatility_band/none, UpPct, DownPct, Reference}`，前收盘计算，ST/新股有例外 |
| T+0 / T+1 | `SettleCycle`（资金/证券分别），`DayTradeAllowed`（卖出当日买入是否允许） |
| 融资融券/卖空 | `Shortable`、`BorrowFee`、`MarginRatio`；卖空规则（uptick）与借券 locate |
| 订单类型 | 通用集 + 市场特有扩展，见 4.5 |
| 币种 | 账户多币种余额 `Balance[ccy]`；订单币种 = 标的币种；跨币种换汇由券商处理，SDK 只透传 |

### 4.3 复权的两种主流表达

1. **累计复权因子序列（A 股 / Tushare 风格）**：每个交易日一个累计因子 `adj_factor`，后复权价 = 未复权价 × 因子；前复权价 = 未复权价 × 因子 / 最新因子。优点：任意区间可算，天然对齐；缺点：全量因子依赖整段历史，新增一次除权会改变前复权的所有历史价格。
2. **事件流（US / Polygon、Alpaca、Yahoo、EODHD 风格）**：返回拆股 `split_from/to` 与分红 `cash_amount` 事件，客户端自行滚动计算（或服务端用 `adjustment=raw|split|dividend|all` 直接给调整后 K 线）。优点：可审计，可选择「仅拆股」或「含分红」；缺点：需要拿到整段区间事件，客户端算法要处理复利。
3. 统一建议：内部以「事件流」为真源（分红 + 拆股 + 送转股 + 配股），提供 `AdjustFactors(symbol, from, to)` 派生累计因子；对只提供累计因子的数据源（Tushare），反推出相邻因子比作为事件。K 线接口带 `Adjust: none/pre/post/split_only` 参数；默认未复权，复权在本地或服务端一次完成并在返回结构里标明 `AdjustMode`。
4. 注意：Yahoo 的 `Close` 是仅拆股调整，`Adj Close` 同时调整分红；A 股前复权与后复权的含义与美股「调整收盘价」不同，A 股的送股、转增、配股、派息都计入因子，且需考虑配股价；缓存时需把「复权方式 + 数据获取时间」作为缓存键，因为前复权历史会随新除权变动。

### 4.4 美股 / 港股 / A 股对照表

| 项目 | 美股 | 港股 | A 股 |
|---|---|---|---|
| 币种 | USD | HKD（部分 RMB 柜台，双柜台） | CNY；B 股用 USD/HKD |
| 时区 | America/New_York（含夏令时） | Asia/Hong_Kong（无夏令时） | Asia/Shanghai |
| 盘前 | 04:00–09:30 ET（各券商开放时段不同） | 开市前集合竞价 09:00–09:30（报价阶段 09:00–09:15 左右，具体以 HKEX 为准） | 集合竞价 09:15–09:25，09:15–09:20 可撤单，09:20–09:25 不可撤 |
| 常规交易 | 09:30–16:00 ET | 09:30–12:00，13:00–16:00 | 09:30–11:30，13:00–15:00 |
| 午休 | 无 | 12:00–13:00（2026-12-03 HKEX 发布咨询文件，拟议增设 06:00–09:00 早盘与 18:00–01:00 晚盘，保留午休；反馈期至 2027-01-29，仅为咨询） | 11:30–13:00 |
| 收盘竞价 | 有（NYSE/Nasdaq Closing Cross） | 有，收市竞价交易时段 16:00–16:08~16:10（2024-07 起，随机收市） | 深交所 14:57–15:00 收盘集合竞价；上交所自 2018 年起同样为 14:57–15:00（待核实当前适用板块） |
| 盘后 | 16:00–20:00 ET | 无 | 科创板、创业板盘后固定价格交易 15:05–15:30 |
| 夜盘 | 约 20:00–04:00，由 Blue Ocean 等 ATS 经部分券商提供；Longbridge 有 `EnableOvernight` 开关、Webull 提供 Overnight 行情；Nasdaq 24 小时交易的上线时间未核实 | 无 | 无 |
| 半日市 | 感恩节次日、平安夜等 13:00 收 | 除夕/圣诞/元旦前夕只开早市，12:00 后收市竞价 12:08~12:10 | 无半日市，节假日整日休市，存在周末调休 |
| 每手 / 最小单位 | 1 股，多数券商支持碎股 | 每股票不同的 board lot（几十股到数千股），可零股但流动性差 | 买入 100 股整数倍，卖出可零股一次卖清；科创板 200 股起、之后 1 股递增 |
| 价位 | 一般 $0.01（≥$1）；SEC 对 Rule 612 修订引入更小价位，生效细节待核实 | 分档价位表（价格越高价位越大）；HKEX 2025-08-04 起对约 300 只证券降价位，第二阶段预计 2026 年中，进度待核实 | 0.01 元；ETF/基金/部分债 0.001 |
| 涨跌幅限制 | 无固定涨跌停，个股 LULD 限价带 + 市场熔断 | 无涨跌停，波动调节机制 VCM（部分指数成份股）；另有市场层面无熔断 | 主板 ±10%，ST ±5%，创业板/科创板 ±20%，北交所 ±30%，新股上市首日（科创板/创业板前 5 日）无涨跌幅 |
| 日内回转 | T+0，FINRA 2026-06-04 起以盘中保证金标准取代 PDT 与 $25,000 门槛，券商可过渡至 2027-10-20 | T+0 | 股票 T+1（当日买入次日方可卖出）；ETF/债/货基部分 T+0 |
| 清算周期 | T+1（2024-05 起） | T+2 | 证券 T+1，资金次日可取（交收规则以中国结算为准） |
| 卖空 | Reg SHO，需 locate；可有 alternative uptick rule | 仅限指定证券，卖空需符合 tick 规则 | 融券，有标的名单；2025-07 暂停融券 T+0 |
| 订单类型 | 市价、限价、止损、止损限价、跟踪止损、MOO/MOC/LOO/LOC、IOC/FOK/GTC、extended-hours 标志 | 竞价单、竞价限价单、限价单、增强限价单（最多 3 个价位）、特别限价单；市价单多经券商转换 | 限价单；市价单需指定类型（对手方最优、本方最优、即时成交剩余撤销、全额成交或撤销、五档即成剩撤） |
| 印花税/费用 | SEC/FINRA TAF 微量 | 印花税 0.1% 双向，另有证监会征费等 | 印花税仅卖出，另有过户费、经手费 |
| 沪深港通 | — | 港股通（A 股投资者买港股） | 北向（港/外资买 A 股，仅沪深股通标的） |
| 公司行动 | 现金分红、拆股/合股、拆分/分拆 | 现金分红、红股、供股、配售、拆合股 | 现金分红、送股、转增、配股 |
| 报价/行情 | NBBO + 多交易所分散；免费源多为 IEX 子集 | 单一交易所，买卖盘深度（10 档）需付费 | 交易所 Level-1（5 档），Level-2 逐笔需额外权限，近期收紧 |

三地相同：均有集合竞价开收盘、涨跌幅或波动保护机制（形式不同）、股票有拆合并分红公司行动、需要交易日历与假日表、都需区分普通股/ETF/权证等品种、都有手续费与印花税/监管费。

三地不同的要点会影响接口设计：时段数量与形态、午休、每手、价位表、涨跌停形态、可否碎股、T+N、订单类型集合、币种与复权方式。因此「订单类型」「时段」「价位」「手数」应为市场级的元数据，不能写死在统一接口里。

### 4.5 订单类型与参数建议

- 通用：`Side`、`Type(limit/market/stop/stop_limit/trailing)`、`TIF(day/gtc/ioc/fok/opg/cls)`、`ExtendedHours bool`、`Fractional/Notional`。
- 市场扩展走 `Params map`：美股 `MOO/MOC`；港股 `auction`、`enhanced_limit`、`special_limit`；A 股 `market_subtype`。适配器在不支持时返回明确的 `errs` 错误，而不是静默降级。
- 订单状态沿用 banexg 标准状态；部分成交、拒单原因需透传券商文案，因为股票端拒单原因（如无库存可卖、超过涨跌停、未满足最小手数）与加密所差异很大。

## 5. 不推荐的接入点

| 项目 | 理由 |
|---|---|
| A 股券商极速柜台 / miniQMT 直连 | 准入门槛高、2025-07 程序化交易新规、2026-09 起零售通道收紧或关停，且需 Windows 本地终端，无法由 Go 纯协议实现 |
| PTrade | 策略在券商云端运行，不提供外部驱动的下单 API |
| DEGIRO（非官方） | 逆向接口，随时可能失效，账户封禁与条款风险 |
| Yahoo Finance 非官方接口 | 无 SLA（曾中断 48 小时）、条款限制，只能作兜底 |
| AKShare / efinance / 东财新浪接口 | 爬虫聚合，字段漂移频繁，数据仅限学术，反爬收紧；Go 无法复用 Python 库 |
| IEX Cloud | 已关停 |
| Schwab（降级为 P2） | 7 天 refresh token 必须人工浏览器重登，无沙箱，不适合无人值守 |
| IBKR TWS socket 作为主路径 | 需要常驻已登录的 TWS/IB Gateway，无头运行不被官方支持 |
| Finnhub / Alpha Vantage 免费层 | 非商用限制、字段不全，Alpha Vantage 免费每天 25 次几乎不可用 |
| Trading 212（P2） | API 仍为 Beta，能力受限 |
| Futu 作为 P0 | 需要 OpenD，违背「纯 Go 无本地网关」 |

## 6. 建议实施顺序

**阶段 0：领域模型与基础设施（先于任何适配器）**
- 在 `types.go` 增加 `Market` 的股票字段（MIC、LotSize、TickTable、Currency、Fractional、PriceLimit），以及 `Session`、`Calendar`、`CorpAction` 类型；可选接口放入 `venue_*.go`。
- 设计「会话刷新器」接口，用于 Kite、Schwab、Tiger OAuth、IBKR 网关等需要周期性登录的场景。

**阶段 1（P0）：只读 + 美股交易，验证模型**
1. `alpaca`：REST + WS，有 paper 环境，便于跑集成测试；可参考官方 Go SDK。
2. `massive` 数据适配器（US K 线、拆分、分红、快照）：验证事件流型复权。
3. `longbridge`：覆盖 HK/US 实盘与 A 股行情，验证港股手数、价位表、午休与二进制协议；参考官方 `openapi-go`。
4. `webull`：补 US/HK/A 股通/JP，处理多站点与 MQTT/gRPC。

**阶段 2（P1）：扩大市场**
5. `eodhd`（或 `twelvedata`）：全球 EOD、复权收盘价、公司行动、基本面；用来验证数据商与券商适配器共用同一 `Market` 模型。
6. `tushare`：A 股日线、`adj_factor`，验证「累计因子序列」型复权与交易日历（含调休）。
7. `tiger`、`kis`：增加新加坡、澳洲、韩国。
8. `ibkr`：基于 Web API（Client Portal 端点，网关地址与 OAuth 均可配置），覆盖日、英、欧、印等其余市场。
9. `saxo`（欧洲）、`zerodha`（印度）。
10. `futu` 作为可选后端（OpenD 地址配置），共享 `longbridge`/`webull` 已建立的 HK/US 规则表。

**阶段 3（P2，按需求）**
`schwab`、`tastytrade`、`tradier`、`upstox`、`kabu`、立花、Kiwoom、Toss、`fmp`、`finnhub`、`tiingo`。

**每个接入点的验收清单**：鉴权与会话续期、限频、`LoadMarkets`（含手数/价位）、`FetchOHLCV`（含复权参数）、盘中与盘后时段字段、订单类型映射、拒单原因透传、WS 重连、模拟盘或沙箱测试、本地 mock 测试数据（沿用 `*/testdata`）。

## 7. 待核实清单（实施前逐项确认）

- IBKR 个人账户是否能申请 OAuth（官方文档要求机构/顾问/介绍经纪，社区说法不一）。
- miniQMT 关停的具体券商、日期与监管依据（目前仅有社区帖）。
- Twelve Data 当前套餐价格（存在两套数字）、Tiingo 免费额度、Finnhub 国际市场准入。
- Massive 官方 Go SDK 仓库是否已迁移命名。
- Longbridge 是否支持新加坡/其他市场的交易；Tiger Go SDK 是否存在。
- kabuステーション API 的手机认证要求（二手来源）、立花証券的限频。
- SEC Rule 612 修订的生效日期与 Nasdaq/NYSE 24 小时交易上线日期。
- HKEX 价位表第二阶段进度；上交所收盘集合竞价的适用范围。
- Webull Japan 与其他站点的开发者文档地址，以及各站点是否共用同一套签名与 SDK。
