# 新增交易所调研（2026-12-07）

目标：在已支持 Binance / OKX / Bybit / Bitget / Gate / Hyperliquid 的基础上，再新增约 20-25 个交易所，总数 25-30+。

## 0. 说明与核实口径

- 本文基于 2026-12 的联网检索：CoinGecko 2026 年度报告、CoinGlass/CryptoRank/Castle Labs 排名、各所官方文档、ccxt 官方 `exchanges.json` 与文档、关停与事故新闻。
- 标记约定：
  - **[已核实]**：本次检索直接看到来源。
  - **[待核实]**：来自既有知识或二手信息。实施前须到官方文档复核，主要是具体 GitHub 仓库 URL、签名细节和版本号。
- 成交量数字波动大，只作量级参考。2026 年 10.10 清算事件后，全行业成交量和未平仓量明显下降：CEX 永续 OI 从约 2100 亿美元降到约 990 亿美元（2026-04）。山寨币现货量大幅萎缩。
- 市场背景 [已核实]：
  - CEX 仍占 top20 现货量的 81.5% 和永续量的 90%（CoinGecko，2026-10）。
  - Binance 永续份额 36.9%。
  - Hyperliquid 是永续成交量第二大的单一场所，也是最大的永续 DEX（2026-12-06 约占 DEX 永续量的 52%）。
  - 2026 年的趋势是股票、大宗商品等 TradFi/RWA 永续成为主要增量。Hyperliquid 上非 BTC/ETH 部分的 69% 已是股票和大宗商品。

### 2026 年的存续风险事件 [已核实]

选型时必须排除或降级相关场所：

| 事件 | 时间 |
|---|---|
| BitMEX 宣布永久关闭 | 2026-09-23 关闭 |
| BitMart 停止交易，平台 2027-01-31 终止 | 2026-08-26 停止交易 |
| AscendEX 停止运营，提现转人工审核，储备据称近空 | 2026-07-01 |
| Bit.com 分阶段关停 | 2026-03-31 完成 |
| EXMO 清算，客户资金存在缺口 | 2026-07 起 |
| Knaken（荷兰）因无 MiCA 牌照破产 | 2026-06/07 |
| Zondacrypto 提现停止，爱沙尼亚运营方破产 | 2026-04/08 |
| Gemini 退出英国、欧盟、澳大利亚 | 2026-03/04 |
| Drift（Solana 永续 DEX）被盗约 2.85 亿美元，改名 Velocity 重启 | 2026-04-01 |
| Binance 热钱包被盗约 63 亿美元，已垫付并分阶段恢复提现；已有适配器，需做好异常处理 | 2026-10-29 |
| Mercado Bitcoin 被攻击后暂停 | 2026-11 |

另有 MiCA 过渡期于 2026-07-01 截止，未取得 CASP 牌照的欧盟服务商被迫停运。

---

## 1. 推荐清单

优先级定义：
- P0：流动性大、API 成熟、有 ccxt 参考，且与现有代码复用度高。
- P1：重要但有额外实现成本，或体量次一级。
- P2：观察或补充。

### 1.1 CEX（15 个）

| 交易所 | 类型 | 支持市场 | 最新官方 API 文档与版本 | 鉴权 | 参考 SDK | 优先级 | 备注风险 |
|---|---|---|---|---|---|---|---|
| **KuCoin** | CEX | 现货、杠杆、U 本位永续、币本位 | https://www.kucoin.com/docs-new ；**UTA API V2**（统一账户，2026-08 更新）与经典 v1/v3 并存 [已核实] | HMAC-SHA256(base64) + passphrase，头 `KC-API-*` | ① https://github.com/Kucoin/kucoin-universal-sdk（官方，多语言含 Go）[待核实路径] ② https://github.com/ccxt/ccxt | P0 | 沙箱已停维护；经典与 UTA 两套账户模型要选定一个，建议 UTA V2 优先、兼容经典 |
| **MEXC** | CEX | 现货、U 本位/币本位永续 | https://www.mexc.com/api-docs/spot-v3/introduction（spot v3）；合约 https://www.mexc.com/api-docs/futures/update-log [已核实] | HMAC-SHA256(hex)，头 `X-MEXC-APIKEY`，路径风格与 Binance 现货 `/api/v3` 一致 | ① https://github.com/mexcdevelop/mexc-api-sdk（官方，仅现货，无合约客户端）[已核实] ② ccxt | P0（现货）/ P1（合约） | **合约下单/撤单 API 长期对普通用户关闭（仅做市商）**，合约只能读。无测试网。合约 OI 排名全球第三，但程序化交易价值受限，需先确认当前开放情况 |
| **Coinbase** | CEX | 现货、美国合规衍生品、Global Derivatives 永续（125+ 合约，含股票和商品永续）| https://docs.cdp.coinbase.com/coinbase-app/advanced-trade-apis/overview（Advanced Trade v3；新 Global Derivatives 用 JSON-RPC 2.0，取代 INTX）[已核实] | CDP Key，JWT 签名（官方文档写 ECDSA/ES256；官方 SDK 称 Ed25519 也可，文档自相矛盾，需实测）[已核实] | ① https://github.com/coinbase/coinbase-advanced-py（官方，PyPI 活跃维护）[待核实路径] ② ccxt（coinbase / coinbaseinternational）| P0 | 美国合规入口，机构用户多；现货 REST、WS 行情分两个域名；衍生品协议与现货不同（JSON-RPC），建议拆成两个适配器。旗下 Deribit 已并入 |
| **Kraken** | CEX | 现货、杠杆、永续与定期合约（Futures 独立体系）| https://docs.kraken.com/api/ （Spot REST + WS v2）；Futures https://docs.kraken.com/api/docs/futures-api/ [已核实有 WS v2、FIX 4.4、Futures demo 环境] | Spot：HMAC-SHA512（nonce + SHA256(postdata) 后对 path 签名）；Futures：另一套 HMAC-SHA512，独立 Key | ① https://github.com/btschwertfeger/python-kraken-sdk（社区，现货+合约）[待核实] ② ccxt（kraken / krakenfutures）| P0 | **现货与合约是两个独立系统、两套 Key，需做成两个子模块**；受监管，合规风险低；OI 排名约第 16 |
| **HTX** | CEX | 现货、U 本位永续（linear-swap）、币本位永续、交割 | https://www.htx.com/en-us/opend/newApiPages/ ；spot v1、linear-swap v1 [待核实] | HMAC-SHA256(base64)，签名参数放 query，需按字典序排序 | ① https://github.com/HuobiRDCenter/huobi_Golang（官方 Go，旧）[待核实] ② ccxt | P0 | 现货、合约、币本位各自 host 与路径体系，碎片化严重；2026 永续 OI 份额约 4-5% |
| **Deribit** | CEX | 期权、永续、期货、现货（BTC/ETH 期权约占全球 85%）| https://docs.deribit.com ；API v2（JSON-RPC 2.0 over HTTP/WS）[待核实版本] | OAuth2 client_credentials，或每请求 HMAC-SHA256 签名 | ① https://github.com/deribit/deribit-api-clients（官方生成客户端）[待核实] ② ccxt | P0 | **整个项目唯一的主流期权场所**；2025 年被 Coinbase 以 29 亿美元收购；协议为 JSON-RPC，需新增 WS 优先的调用模型 |
| **BingX** | CEX | 现货、U 本位永续、币本位、标准合约、股票 CFD 永续 | https://bingx-api.github.io/docs/ （swap v2/v3，spot v1）[待核实] | HMAC-SHA256（query 签名，头 `X-BX-APIKEY`）| ① ccxt（含 WS）② 官方 demo 仓库（GitHub 组织 BingX-API）[待核实] | P1 | 2026 年增速最快的永续 CEX（份额 3%→5%，排名第 7）；盘口深度排名靠前；与 Binance 风格相似，适配成本低 |
| **Crypto.com** | CEX | 现货、杠杆、永续、期货 | https://exchange-docs.crypto.com/exchange/v1/rest-ws/index.html ；Exchange API v1 [待核实] | HMAC-SHA256(hex)，签名内容是 `method+id+api_key+排序后的params+nonce`，参数在 JSON body | ① ccxt ② 官方 GitHub 组织 crypto-com [待核实] | P1 | 现货量全球前列（CoinGecko 现货 top10）；协议是 JSON-RPC 风格 body 签名 |
| **Upbit** | CEX | 韩国 KRW/BTC/USDT 现货 | https://docs.upbit.com ；REST + WS [待核实] | JWT（HS512），query 参数用 SHA512 哈希 | ① https://github.com/sharebook-kr/pyupbit（社区）[待核实] ② ccxt | P1 | CoinGecko 现货 top10；仅现货，面向韩国用户，需韩国实名，海外使用受限 |
| **Bitfinex** | CEX | 现货、杠杆、永续（Derivatives）、融资市场 | https://docs.bitfinex.com ；v2 REST/WS [待核实] | HMAC-SHA384(hex)，签名 `/api/{path}{nonce}{body}` | ① https://github.com/bitfinexcom/bitfinex-api-go（官方 Go）[待核实] ② ccxt | P1 | 老牌，API 稳定；融资（lending）是特色，需自定义接口 |
| **WhiteBIT** | CEX | 现货、U 本位永续 | https://docs.whitebit.com ；v4 [待核实] | HMAC-SHA512，body 先 base64 再签 | ① ccxt ② GitHub 组织 whitebit-exchange [待核实] | P1 | 欧洲系，永续 24h 量约 54 亿美元（CryptoRank）；合规较好 |
| **Bitunix** | CEX | 现货、U 本位永续（含股票和商品永续）| https://openapidoc.bitunix.com [待核实] | 双重 SHA256 签名（nonce + timestamp + key + 参数）[待核实] | ① 仅社区 SDK（npm bitunix 等）② 无 ccxt | P1 | 2026 CoinGlass 衍生品前十，日交易量自称 50 亿美元；官方称储备 2.12 亿美元，自称，需谨慎；无 ccxt 参考，只能靠官方文档 |
| **Deepcoin** | CEX | 现货、U 本位永续、币本位 | https://www.deepcoin.com/docs （ccxt 已有适配）[待核实] | 头风格与 OKX 类似（HMAC-SHA256 base64 + passphrase）[待核实] | ① ccxt ② 无官方 SDK | P1 | **2026 年永续量升至第 3**（CoinGecko，$488B/10 个月，OI 却持续下降），量真实性存疑；因接口类 OKX，增量成本小 |
| **Phemex** | CEX | 现货、U/币本位永续 | https://phemex-docs.github.io ；v1/v2 [待核实] | HMAC-SHA256，签名 `path+query+expiry+body` | ① https://github.com/phemex/phemex-api-docs（官方文档与示例）[待核实] ② ccxt | P2 | 体量中等 |
| **WOO X** | CEX | 现货、永续 | https://docs.woox.io ；v3 [待核实] | v3 支持 Ed25519，v1/v2 HMAC-SHA256 | ① ccxt（woo）② 官方 GitHub 组织 [待核实] | P2 | 流动性在 Orderly 体系内共享 |
| **Bitstamp**（Robinhood 旗下）| CEX | 现货、永续（2026 新增）| https://www.bitstamp.net/api/ | HMAC-SHA256 | ① ccxt ② 官方 Python/JS 示例 [待核实] | P2 | 被 Robinhood 收购，合规强但永续规模很小（OI 约 3100 万美元）|

### 1.2 DEX（11 个，全部为订单簿/永续型）

| 交易所 | 类型 | 支持市场 | 最新官方 API 文档与版本 | 鉴权 | 参考 SDK | 优先级 | 备注风险 |
|---|---|---|---|---|---|---|---|
| **Aster** | DEX（多链 off-chain 撮合）| U 本位永续（含股票/大宗）、现货 | https://asterdex.github.io/aster-api-website ；**Futures v3** `https://fapi.asterdex.com/fapi/v3/*`；v1(HMAC) 已不能新建 Key [已核实] | v3：用户主钱包授权 Agent 钱包，每请求 **EIP-712**（域名 `AsterSignTransaction`，chainId 1666，nonce 为微秒时间戳）；v1：Binance 式 HMAC | ① https://github.com/asterdex/aster-connector-python [已核实] ② https://github.com/asterdex/aster-skills-hub、API-demo [已核实] ；ccxt 有 aster | P0 | **路径、参数、WS 流名与 Binance Futures 几乎一致**（`/fapi/v3`、`symbol@stream`），可大量复用 binance 包。成交量曾被 DefiLlama 因数据来源质疑下架（与 Binance 相关性约 1），需标注；认证后须先充值才能调用（错误码 -5050）|
| **Lighter** | DEX（zk-rollup，Ethereum 结算）| U 本位永续（含 RWA），现货 | https://docs.lighter.xyz/api （apidocs.lighter.xyz 跳转至此，含 OpenAPI 与 llms.txt）[已核实]；REST `mainnet.zklighter.elliot.ai`，WS `/stream`，chain id 304 | **自定义 ZK 签名**：账户下有编号的 API Key 槽，注册公钥；下单、撤单是用私钥签名的交易，经 `sendTx` / `sendTxBatch` 提交；读接口用 auth token | ① https://github.com/elliottech/lighter-python（官方，签名走原生二进制）[已核实] ② https://github.com/elliottech/lighter-go（**官方 Go 签名器，可直接复用**）[已核实] ；ccxt 有 lighter | P0 | 2026-12 24h 量约 31-142 亿美元，常居 DEX 前三；限速标准账户 60 次/分；需管理 nonce；另有 Robinhood Chain 上的独立 Lighter 实例，账户和 Key 不互通 |
| **dYdX v4** | DEX（Cosmos 应用链）| U 本位永续 | https://docs.dydx.xyz ；Indexer（读）+ Node gRPC/REST（写）[已核实] | **无 API Key**：订单是 protobuf 编码的 Cosmos 交易，用链上私钥（secp256k1）签名后广播；短期订单与长期订单、good-til-block 语义 | ① https://github.com/dydxprotocol/v4-clients（官方 TS/Python）[已核实] ② ccxt 有 dydx；Go 可直接用 https://github.com/dydxprotocol/v4-chain 的 protobuf 类型 | P1 | 与其他场所**完全不同的模型**，是 Cosmos 类的唯一代表；需 `cosmos-sdk` 依赖；Indexer 是独立基础设施，需多节点容灾；DYDX 回购恢复中，Q4 2025 成交量 343 亿美元 |
| **Paradex** | DEX（Starknet 应用链）| U 本位永续、永续期权、现货 | https://docs.paradex.trade ；REST（OpenAPI）+ WS [已核实] | **Starknet 签名**换 JWT：头 `PARADEX-STARKNET-ACCOUNT/SIGNATURE/TIMESTAMP`；下单另需对订单做 Starknet 签名 | ① https://github.com/tradeparadex/paradex-py（官方）[待核实路径] ② ccxt 有 paradex | P1 | 代币已于 2026-03 上线；Starknet 签名可与 Extended 共用；账户 JWT 默认 30 分钟，最长 1 周，需自动续期 |
| **Extended** | DEX（Starknet）| U 本位永续（含 RWA）| https://api.docs.extended.exchange [已核实] | 读：`X-Api-Key`；写（下单、转账、提现）：**API Key + Stark 签名** | ① https://github.com/x10xchange/python_sdk（官方）[待核实路径] ② ccxt 有 extended | P1 | 与 Paradex 同属 Starknet 签名族；WS 服务器每 15 秒发 ping，10 秒内必须回 pong |
| **GRVT** | DEX（zk 链，混合托管）| U 本位永续、现货、期权 | https://api-docs.grvt.io [已核实] | API Key 登录或钱包登录（EIP-712 `WalletLogin`）换 session cookie；下单还需 **EIP-712 订单签名** | ① https://github.com/gravity-technologies/grvt-pysdk（官方）[待核实路径] ② ccxt 有 grvt（文档页直接链接）[已核实] | P1 | 代币已发；Cookie 会话 + EIP-712 订单签名，可复用 `onchain` 包 |
| **Backpack** | DEX/CEX 混合（Solana 生态，持牌）| 现货、U 本位永续、借贷 | https://docs.backpack.exchange ；REST + `wss://ws.backpack.exchange/`，带 OpenAPI [已核实] | **Ed25519**：对 `instruction=<端点指令名>&参数(排序)&timestamp&window` 签名，头 `X-API-Key/X-Signature/X-Timestamp/X-Window`，密钥 base64 种子 | ① ccxt 有 backpack [已核实] ② 官方 GitHub 组织 backpack-exchange（bpx-api-client 等）[待核实] | P1 | 持牌（含 FTX 债权相关背景，自称合规）；永续 OI 约 3000 万美元，体量小但 API 质量高；Ed25519 签名简单，Go 标准库即可 |
| **edgeX** | DEX（zk，Starkex 演进）| U 本位永续 | https://edgex-1.gitbook.io/edgeX-documentation/api-v2 ；V2 [已核实] | REST/私有 WS：**HMAC**（API Management 中获取）；交易 L2 签名：**EIP-712**（V2 起取代 V1 的 StarkEx Pedersen 签名）| ① 官方 Go SDK、Python SDK（文档列出）[已核实，仓库 URL 待核实] ② ccxt 暂未收录 | P1 | 2026-12 单日量约 31 亿美元（DEX 第二），但 CoinGecko 显示 1-10 月量下降 78.8%，波动大；Signer Key 需从 API Management 获取 |
| **Pacifica** | DEX（Solana，off-chain 撮合）| U 本位永续（约 80 个，含外汇和股票）| 官方文档站（`pacifica.fi` 文档）；REST + WS，有 Builder 计划 [待核实 URL] | **Solana Ed25519** 对 JSON 消息签名，可用 Agent 钱包 | ① https://github.com/pacifica-fi/python-sdk（官方）[待核实路径] ② ccxt 有 pacifica [已核实] | P1 | Solana 最大的订单簿永续（30 天约 106 亿美元）；2026 才上线，Ed25519 签名与 Backpack 同构 |
| **Derive**（原 Lyra）| DEX（EVM，自有 L2）| 期权、永续、现货 | https://docs.derive.xyz [待核实] | EVM 钱包：Session Key + EIP-712 action 签名 | ① https://github.com/derivexyz （官方）[待核实] ② ccxt 有 derive [已核实] | P2 | **链上期权的主要场所**，补充 Deribit；与 Hyperliquid 的 EIP-712 同族 |
| **Variational**（Omni）| DEX（Arbitrum 结算，P2P 做市）| 永续（含股票和商品）| https://docs.variational.io ；**只读 API 已上线，交易 API 未上线** [已核实] | 文档已列出 Ed25519 规范（`variational-omni-api/v1` 规范化字符串签名）| ① 社区只读 Go SDK https://github.com/tonymontanov/go-variational [已核实] ② 无 ccxt | P2（待交易 API）| 2026-12 单日量约 10-11 亿美元，OI 约 5.3 亿美元；暂无法交易，**先不实现，仅观察** |

---

## 2. 按对接相似性分组

### 组 A：Binance 风格 REST（路径、参数、WS 流名相近）
- 成员：**Aster**、**MEXC 现货**、**BingX**，以及已有的 Binance 本身。
- 可复用：`binance/` 的市场解析、订单状态映射、`/fapi` 路径、`symbol@stream` WS 订阅与深度合并逻辑、精度与过滤器处理。
- 要新写的：
  - Aster v3 的鉴权层。EIP-712，`user`、`signer` 和微秒 `nonce`，签名内容就是最终 querystring。
  - MEXC 头名为 `X-MEXC-APIKEY`。其合约部分是另一套（`contract.mexc.com`）。

### 组 B：「时间戳+方法+路径+body → HMAC-SHA256 → Base64」+ passphrase
- 成员：已有的 OKX、Bitget，加 **KuCoin**、**Deepcoin**（待核实）、**WEEX**（待核实，P2）、**BloFin**（未在清单，P2）。
- 可复用：OKX/Bitget 的签名函数、请求包装、错误码映射、统一账户余额解析。
- KuCoin 额外要处理的：
  - 经典与 UTA V2 两套账户。
  - 现货与合约的 host 分离。
  - WS 需先调接口取 token 与 endpoint。
- 这一组的增量成本最低。

### 组 C：JSON-RPC 风格
- 成员：**Deribit**（JSON-RPC 2.0，HTTP+WS）、**Crypto.com**（`method/id/params/nonce/sig` body 签名）、**Coinbase Global Derivatives**（JSON-RPC 2.0）。
- 可复用：复用现有 `websocket.go`；需要新增「请求 id ↔ 响应」关联层，Deribit 通过 WS 下单更自然。
- 注意：与 REST 路径式适配器的 `Apis` 表结构不同，需要在 `entry.go` 里把 method 名映射到 JSON-RPC method。

### 组 D：各家自定义 HMAC / JWT（互相几乎不复用，签名函数单独写）
| 交易所 | 签名 |
|---|---|
| Kraken | HMAC-SHA512 + SHA256(nonce+postdata)，现货与合约两套 |
| Bitfinex | HMAC-SHA384 |
| WhiteBIT | HMAC-SHA512，body 先 base64 |
| HTX | HMAC-SHA256 base64，query 排序 |
| Phemex | HMAC-SHA256，含 expiry |
| Upbit | JWT HS512 |
| Coinbase 现货 | JWT ES256 或 Ed25519 |
| Bitunix | 双重 SHA256 |

- 可复用：`base.go` 的重试、限频、`Apis` 路由和通用解析。
- 每家要写自己的签名与响应解析，没有跨家复用。

### 组 E：EVM 钱包 / EIP-712 类 DEX
- 成员：已有 **Hyperliquid**，加 **Aster v3**、**GRVT**、**edgeX V2**、**Derive**。
- 可复用：`onchain/` 的钱包、keccak256 和 EIP-712 签名（Hyperliquid 已用）。
- 差别：
  - Aster：签的是 querystring，且是 Agent 钱包。
  - GRVT：session cookie + 订单签名。
  - edgeX：REST 用 HMAC，仅交易 L2 用 EIP-712。
  - Derive：Session Key。
- 共同点：都是「主钱包授权一个 Agent/Session 密钥」的模型，可抽象成统一的 `Signer` 配置项（主账户地址、Agent 密钥、nonce 策略）。

### 组 F：Starknet 签名类
- 成员：**Paradex**、**Extended**。
- 可复用：一次实现 Stark 曲线 ECDSA 与 Pedersen/Poseidon 哈希，两家共用。Go 可选 Nethermind 的 `starknet.go`，或 gnark-crypto 的 stark-curve。
- 差别：Paradex 用 Starknet 签名换 JWT，Extended 用 API Key + Stark 订单签名。

### 组 G：Ed25519 消息签名类（Solana 系或 API Key 式）
- 成员：**Backpack**（API Key 式，base64 种子）、**Pacifica**（Solana 钱包/Agent 钱包，签 JSON）、**Variational**（待上线）。
- 可复用：Go 标准库 `crypto/ed25519` 即可，签名规范化（排序键、instruction 前缀）各家不同，但适配代码量很小。
- 备注：Coinbase、WOO X 也提供 Ed25519，可共用同一个签名辅助函数。

### 组 H：Cosmos 应用链
- 成员：**dYdX v4**（唯一）。
- 需要：Cosmos SDK 交易构造、protobuf、序列号管理（sequence）、Indexer + Node 双通道。
- 独立工作量最大，与其他组无复用，建议放在后面。

### 组 I：自定义 ZK 签名
- 成员：**Lighter**（唯一）。
- 官方 Go 签名器（`lighter-go`）可直接引入，工作量主要是 nonce 管理与 `sendTx` 的字段对应，难度小于 dYdX。

### 账户模型维度

| 模型 | 成员 |
|---|---|
| 统一账户 | KuCoin UTA V2、Coinbase 组合（portfolio）、Aster（跨保证金）、Paradex、Hyperliquid |
| 现货与合约完全分离的 Key 和 host | Kraken（现货 vs Futures）、HTX、MEXC |
| 子账户 | Lighter（账户下有编号的 API Key 槽）、GRVT（Trading Account）、Hyperliquid（vault/子账户）|

建议在 `Exchange` 层继续沿用现有 `Accounts` 多账户抽象，不要为统一/分离账户另加分支。

### 可选接口的使用
- 期权：Deribit、Derive，通过可选接口断言。
- 融资借贷：Bitfinex、Backpack，可选接口。
- 链上操作（充提、授权 Agent）：DEX 组共用。

---

## 3. 明确不推荐 / 暂缓

| 对象 | 理由 |
|---|---|
| **BitMEX** | 2026-09-23 已永久关闭 [已核实] |
| **BitMart、AscendEX、Bit.com、EXMO、Knaken、Zondacrypto、Mercado Bitcoin** | 已关停、破产、停止提现或遭攻击 [已核实] |
| **Gemini** | 2026 年已退出英国、欧盟、澳大利亚，并裁员 [已核实] |
| **Drift / Velocity** | 2026-04 被盗约 2.85 亿美元，虽有 Tether 牵头约 1.5 亿美元救助并重启，但创始人离任，仍在恢复中，不建议接入 [已核实] |
| **Vertex** | 2025-07 已关闭；后继 Nado（Ink 链）体量小，先不做 [已核实] |
| **Jupiter Perps / GMX / gTrade / Flash 等预言机池类永续** | 没有订单簿；下单是链上程序调用（Solana Anchor / EVM 合约），无 REST+WS 交易 API；流动性来自池子，滑点和价格影响费模型与 `BanExchange` 订单语义不匹配。最多以后做只读行情 |
| **Uniswap、PancakeSwap、Raydium 等 AMM 现货 DEX** | 虽然 DEX 现货量占比达约 10-20%（Uniswap 是现货第二大场所），但它们是链上 swap：没有订单簿，没有挂单和撤单的概念，吞吐受 gas 和 MEV 影响，需要路由、报价和授权。**建议不纳入 `BanExchange` 主接口**。如有需求，另做独立的 `swap` 可选接口，对接聚合器（0x、1inch、Jupiter Swap API）而非单个 AMM |
| **Variational（交易）** | 交易 API 未上线，只读可用 [已核实]；上线后再评估 |
| **XT、CoinW、Tapbit、BYDFi、KCEX、Bitget 系仿盘类小所** | 在 CoinGecko 排名上永续量大但 OI 与现货量不匹配，成交量真实性存疑（刷量风险），合规不透明；ccxt 虽收录部分（xt、bydfi），不建议作为首批 |
| **Binance.US、OKX US、Bybit EU 等区域镜像** | 属于现有适配器的配置变体，不是新交易所；Coinbase 的现货 + 衍生品拆分才是新增 |
| **Bithumb、Coinone、Bitvavo、Coincheck、Zaif、NDAX 等区域现货所** | 只服务单一法币地区，程序化用户少；Upbit 因量大保留，其余暂缓 |
| **HitBTC、Poloniex、LBank、CoinEx 等长尾现货所** | 流动性和 OI 低，已有 ccxt 但边际价值小；可放 P2 之后 |
| **Aster 的量数据** | 保留接入，但在备注中说明成交量曾被 DefiLlama 质疑 [已核实]，不要把它的量作为选型依据 |

---

## 4. 建议实施顺序

每批约 5-7 个。批次内先做复用度最高的，先打通后再扩展。

### 第 1 批：主流 CEX + 最易复用的 DEX（6 个）

| 交易所 | 理由 |
|---|---|
| **KuCoin** | 组 B，复用 OKX/Bitget 签名；有官方 Go SDK 可对照 |
| **MEXC**（先做现货） | 现货量全球第三；与 Binance 现货同路径；合约下单关闭，只做读 |
| **Kraken**（现货 + Futures 两个子模块） | 监管友好，两套体系有代表性 |
| **Coinbase**（Advanced Trade 现货先行） | 美国入口，机构用户；Global Derivatives 放第 2 批 |
| **HTX** | 量大，但接口碎片化；放在这批把「自定义 HMAC」模式摸清 |
| **Aster** | 复用 Binance 包 + `onchain` EIP-712，DEX 里成本最低 |

### 第 2 批：期权、JSON-RPC 与高流动性 DEX（6 个）

| 交易所 | 理由 |
|---|---|
| **Deribit** | 唯一主流期权场所，同时引入 JSON-RPC 模型 |
| **Crypto.com** | 复用 JSON-RPC 请求层 |
| **BingX** | 与 Binance 风格接近，增速快 |
| **Lighter** | DEX 前三；`lighter-go` 签名器现成 |
| **Backpack** | Ed25519，实现很小，API 质量高 |
| **Coinbase Global Derivatives** | 复用 JSON-RPC 层 |

### 第 3 批：Starknet / Cosmos / Solana / EVM 类 DEX（6 个）

| 交易所 | 理由 |
|---|---|
| **Paradex + Extended** | 一起做，共用 Stark 签名 |
| **GRVT** | 复用 EIP-712 |
| **edgeX** | EIP-712 + HMAC 混合 |
| **Pacifica** | 复用 Ed25519 辅助函数 |
| **dYdX v4** | 工作量最大，放在最后，需要引入 Cosmos 依赖 |

### 第 4 批：补全与长尾（约 6 个）

| 交易所 | 说明 |
|---|---|
| Upbit、Bitfinex、WhiteBIT | CEX 补全 |
| Deepcoin、Bitunix | 视真实流动性决定；Deepcoin 接口类 OKX，成本低 |
| Derive | 链上期权 |
| Phemex、WOO X、Bitstamp、Variational（交易 API 上线后） | P2 观察 |

### 汇总

- 第 1-3 批共约 18 个，加上第 4 批的约 6 个，共约 24 个新增，总数达到约 30 个。
- 每批开工前建议复核：[待核实] 项，特别是 GitHub 仓库 URL、各所当前 API 版本、MEXC 合约下单是否开放、Coinbase 的 Ed25519 与 ECDSA 说法。
- 在实现中按 AGENTS.md 的 DRY 准则：**先把组 B 的 Base64-HMAC、组 E/G 的签名器与 Agent 授权配置抽成 `onchain/` 和 `utils/` 的公共函数**，再写各所适配器。

---

## 5. 主要信息来源

- CoinGecko《CEX & DEX Trading Activity Report 2026》《2026 State of Crypto Perpetuals Report》、CoinGecko 现货份额研究。
- Castle Labs perp DEX 排名（2026-12-06）、CoinGlass、CryptoRank 永续排名。
- ccxt 官方 `exchanges.json` 与文档（docs.ccxt.com）。
- 各所官方文档：Aster、Lighter、dYdX、Paradex、Extended、GRVT、Backpack、edgeX、Variational、KuCoin、Coinbase CDP。
- 事故与关停：Tangem《2026 年关停的交易所》、Casa 交易所事故清单、The Block、Binance 事故报道（Farrer、MATT Security 等）。
