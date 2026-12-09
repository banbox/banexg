# 各场所测试环境与测试凭证获取调研

调研日期：2026-12-08。方法：只读公开官方文档（部分条目另有无认证的只读探活，已注明）；未注册任何账户、未提交任何表单。
适配器选项一列来自各适配器 `entry.go` / `readme.md`。通用约定：`Env: "test"` 即 `banexg.OptEnv="test"`。
凡标"未能确认"的，表示官方页面没写、读不到、或来源互相矛盾，不做猜测。标"(第三方)"的来源不是官方，使用前应复核。

分类：A=无需任何个人信息；B=需邮箱/第三方登录注册，无 KYC；C=需实名/KYC/入金/地区限制/付费/受邀；D=无测试环境。
注意：A/B 之分以"是否要把个人身份交给场所"为准。A 类中凡需要网页点击的（领币、建 key）都已写明，"全自动"指不需要所有者提供任何信息，不等于完全无需浏览器。

## 一、总表

| 场所 | 类 | 测试环境基址 | 适配器切换选项 | 获取凭证所需 | 备注 |
|---|---|---|---|---|---|
| dydx | A | indexer.v4testnet.dydx.exchange；链 dydx-testnet-4 | Env=test | 本地助记词 + 公开水龙头 | 无 API key，钱包签名 |
| paradex | A | api.testnet.paradex.trade/v1 | Env=test | 本地私钥，POST /onboarding，自动发 100 万测试 USDC | 无邀请码要求（referral 可选） |
| extended | A(半自动) | api.starknet.sepolia.extended.exchange | Env=test | 本地私钥；网页 Claim 领币、网页取 API key/Stark key | 每钱包每小时 1000 USDC |
| lighter | A(需 Sepolia ETH) | api.testnet.lighter.xyz | Env=test | 本地私钥；公共 Sepolia 水龙头；链上水龙头合约领测试币；注册 API key | 会硬重置；公共水龙头是否要验证未能确认 |
| kraken | A(仅合约) | demo-futures.kraken.com | Env=test（现货无沙盒，报 CodeSandboxApiNotSupport） | demo 站注册，邮箱自动生成，无需验证 | 现货无测试环境 |
| coinbase | A(仅 mock) | api-sandbox.coinbase.com | Env=test | 无需认证 | 静态假数据，只有账户和订单端点，无 ws，无撮合，不能验证签名与真实私有流 |
| eodhd | A(demo)/B | eodhd.com/api | OptApiKey="demo" | demo token 直接用；免费 key 邮箱注册 | demo 仅 6 个标的；仅数据，无交易 |
| binance | B | 现货 testnet.binance.vision；合约 demo-fapi.binance.com | Env=test | GitHub 登录（现货 testnet）；合约 demo 需 Binance 账号 | 现货 testnet 约每月重置；合约 demo 是否要 KYC 未能确认 |
| bybit | B | api-demo.bybit.com / api-testnet.bybit.com | Env=demo / Env=test | 主站账号，切到 Demo 后建 key | demo 订单保留 7 天；KYC 未能确认 |
| okx | B | 同主域 + 头 x-simulated-trading: 1；ws wspap.okx.com | Env=test | 主站账号，Demo Trading 里建 demo key | KYC 与测试币额度未能确认 |
| bingx | B | open-api-vst.bingx.com | Env=test | 主站账号，demo(VST) | 仅永续；KYC、是否独立 key 未能确认 |
| gate | B | api-testnet.gateapi.io/api/v4 | Env=test | 主站账号，建 Futures TestNet key | 主要是合约；现货 testnet 未能确认；btc 合约 ws 不提供 |
| deribit | B | test.deribit.com | Env=test | 邮箱注册，testnet 无需验证 | 账户与主站完全独立 |
| alpaca | B | paper-api.alpaca.markets | Env=test | 仅邮箱，建 Paper Only 账户 | 行情仅 IEX；paper 独立 key |
| oanda | B(有地区限制) | api-fxpractice.oanda.com | Env=test | 免费 demo 账户，AMP 里生成 token | OANDA Global Markets 与 TMS Brokers 分部除外 |
| saxo | B | gateway.saxobank.com/sim/openapi | Env=test | 开发者门户免费，领 24 小时 token | token 24 小时，SIM 无行情数据 |
| ctrader | B(需应用审批) | demo.ctraderapi.com:5036(JSON) | Env=test | cTID + Open API 应用，Spotware 审批 | token 约 30 天 |
| longbridge | B/C(未能确认) | 无独立基址，按凭证区分 | 无 | 开发中心启用 paper 取 token | 仅 HK/SG 账户有 paper；见下文风险 |
| webull | B 或 C | api.sandbox.webull.hk / .com | Env=test（HK 站加 Site=hk） | HK/SG 称"无需申请"，US 需先通过生产申请 | 沙盒行情仅 AAPL |
| grvt | B | edge.testnet.grvt.io 等 | Env=test | 邮箱或钱包注册，网页建 API key | 测试币流程未能确认 |
| pacifica | B | test-api.pacifica.fi/api/v1 | Env=test | Solana devnet 钱包 + 水龙头；可能需邀请码 | 邀请码要求未能确认 |
| aster | B(暂定) | fapi/sapi.asterdex-testnet.com | Env=test | 钱包 + 网页水龙头 + 网页建 API wallet | 白名单要求未能确认（来源矛盾） |
| massive | B(未能确认) | api.massive.com | OptApiKey | 免费 Basic 档，注册要求未能确认 | 5 次/分钟，仅数据 |
| tqsdk | B(模拟)/C(实盘) | 自管 ws | Env=test（快期模拟） | 信易/快期账号 | 免费账户仅部分品种行情 |
| hyperliquid | C | api.hyperliquid-testnet.xyz | Env=test | 本地私钥，但同地址须先在主网存过款 | 水龙头 app.hyperliquid-testnet.xyz/drip |
| bitget | C | 同主域 + 头 paptrading: 1 | Env=test | 官方写"KYC is needed" | ws wspap.bitget.com |
| ig | C | demo-api.ig.com(官方页未列，未能确认) | Env=test 或 demo | 需先有 IG 真实账户才能申请 API key | 一个账户一个 key |
| tradovate | C(未能确认) | demo.tradovateapi.com(未能确认) | Env=test | 社区称需资金账户 + 付费 API 订阅 | 官方与社区矛盾 |
| tiger | C(未能确认) | 走正式网关 | 无（用模拟账号） | 文档称模拟账户须入金后出现，另一页称注册即生成，矛盾 | 保守按 C |
| kis | C | openapivts.koreainvestment.com:29443(第三方) | Env=test | 韩国认证 + 手机验证；外国人资格未能确认 | 官方门户抓取 403 |
| cryptocom | C | uat-api.3ona.co/exchange/v1 | Env=test | UAT 仅限受邀机构账号 | 公共行情接口称无需账号(第三方) |
| databento | C | 无 ws，仅历史 HTTP | OptApiKey | 必须绑卡，送 $125 历史数据额度 | 到期规则官方说法不一 |
| tushare | C | api.tushare.pro | OptApiKey | 注册后 100 积分，关键接口需 2000 积分 | LoadMarkets 依赖 stock_basic，新账户用不了 |
| kucoin | D | 无 | New 直接拒绝 Env=test | 无 | 沙盒 2023-07 下线，官方公告 |
| htx | D | 无 | Env=test 复用主网 | 无 | 官方"无测试网"声明未能确认 |
| mexc | D | 无 | Env=test 复用主网 | 无 | 官方 API 页明说无沙盒 |
| backpack | D | 无 | 无 | 无 | 未发现官方测试网 |
| edgex | D | 第三方 SDK 里有 testnet.edgex.exchange，实测被 Cloudflare Access 拦截 | 无 | 无 | 内部环境，外部不可达 |
| zerodha | D | 无 | 无 | 无 | 官方 FAQ 称无沙盒 |

数量：A 7（dydx、paradex、extended、lighter、kraken、coinbase、eodhd，其中后三者有明显局限）；B 17；C 9；D 6。共 39 个（china、ustreasury 无需密钥，略）。

## 二、可全自动获取（A 类）

### dydx（A）
基址：Indexer `https://indexer.v4testnet.dydx.exchange/v4`，ws `wss://indexer.v4testnet.dydx.exchange/v4/ws`，水龙头 `https://faucet.v4testnet.dydx.exchange`，链 `dydx-testnet-4`，原生币 denom `adv4tnt`。探活：`/v4/time` 返回 200。仓库选项 Env=test。
步骤：
1. 本地生成助记词，派生 `dydx1...` 地址。
2. 调水龙头：官方 JS 客户端 `FaucetClient(TESTNET).fill(address, 0, 2000)` 领测试 USDC；`fill_native(address)` 领原生币（手续费用）。水龙头的原始 HTTP 路径本次未测，领币请求是否要验证码未能确认。
3. 用 subaccount 0 交易。无 API key，由钱包签名。
限制：额度与冷却官方未写（未能确认）；测试网会随链升级重置。
来源：https://docs.dydx.xyz/interaction/endpoints 、https://docs.dydx.xyz/nodes/network-constants 、https://docs.dydx.exchange/network/faucet

### paradex（A）
基址：`https://api.testnet.paradex.trade/v1`，ws `wss://ws.api.testnet.paradex.trade/v1`，基于 Ethereum Sepolia。探活 `/system/time`、`/markets` 返回正常。仓库选项 Env=test。
步骤：
1. 本地生成 EVM 私钥并派生 Starknet 账户。
2. `POST /v1/onboarding`，头带 `PARADEX-ETHEREUM-ACCOUNT`、`PARADEX-STARKNET-ACCOUNT`、`PARADEX-STARKNET-SIGNATURE`；`referral_code` 可选，不需要邀请码。
3. 账户创建后自动入账 1,000,000 测试 USDC，无单独水龙头；不够可建子账户，每个再给 100 万。
4. 用 Starknet 签名 `POST /auth/{pubkey}` 换 JWT（仓库已实现）。
限制：到账速度官方只写"不久"，未能确认；账户不能重置。
来源：https://docs.paradex.trade/docs/testnet-faqs 、https://docs.paradex.trade/api/testnet/authentication/onboarding

### extended（A，半自动）
基址：REST `https://api.starknet.sepolia.extended.exchange/api/v1`（`/info/markets` 200），ws `wss://starknet.sepolia.extended.exchange/stream.extended.exchange/v1`。仓库选项 Env=test。
步骤：
1. 本地生成 EVM 私钥。
2. 通过官方 SDK 的 onboarding 示例或连钱包建账户，每钱包最多 10 个子账户。
3. 在网页 API 管理页取每个子账户的 API key、Stark key、Vault 号（文档只写了界面操作，未见 API）。
4. 在测试网界面右下角 Account 区点 Claim，每钱包每小时 1000 USDC。
限制：领币和取 key 均需网页；文档只读了前约 10 万字符（全文约 25.7 万），邀请码要求未能确认。
来源：https://api.docs.extended.exchange/

### lighter（A，需 Sepolia ETH）
基址：REST `https://api.testnet.lighter.xyz`，ws `wss://api.testnet.lighter.xyz/stream`；L2 chain ID 300（主网 304，主网签名在测试网会被拒），L1 为 Sepolia（11155111）。`GET /api/v1/layer1BasicInfo` 探活返回 200。仓库选项 Env=test。
步骤：
1. 本地生成 EVM 私钥。
2. 从公共 Sepolia 水龙头取 gas 用 ETH（这些水龙头是否要登录、验证码或主网余额，本次未核对；若需要则本项退化为 B）。
3. 调 Sepolia 上的 Lighter 水龙头合约领测试 USDC 与 LIT，合约地址从 `/api/v1/layer1BasicInfo` 动态取，不要硬编码。
4. 通过 L1 存款开户，用 `accounts_by_l1_address` 查账户索引。
5. 注册 API key，索引用 4 到 254（0 到 3 保留给网页和移动端）。
限制：会硬重置并重新部署合约，账户、key、余额清空，需重做 2 到 5 步。文档没写开户的具体细节。
来源：https://docs.lighter.xyz/developers/getting-started/environments.md 、https://docs.lighter.xyz/api 、https://docs.lighter.xyz/developers

### kraken 合约 demo（A）
基址：`https://demo-futures.kraken.com`，ws `wss://demo-futures.kraken.com/ws/v1`，代码与生产一致仅基址不同。仓库选项 Env=test；现货在 Env=test 下返回 CodeSandboxApiNotSupport。
步骤：
1. 打开 demo-futures.kraken.com，点 Sign Up；官方称邮箱与密码自动生成，邮件功能关闭，无需验证，也无需真实邮箱。
2. 在 demo 站内生成 API key，得到 key 与 secret。
限制：仅合约；现货没有测试环境（官方来源中未发现，不是官方明确否定）。注册表单是否有验证码本次未核实，如有则需所有者点一下。
来源：https://docs.kraken.com/exchange/guides/futures/introduction 、https://support.kraken.com/articles/360024809011-api-testing-environment-derivatives

### coinbase Advanced Trade sandbox（A，但价值有限）
基址：`https://api-sandbox.coinbase.com/api/v3/brokerage`，无需认证。仓库选项 Env=test。
限制：响应是静态预定义的，可用自定义头 `X-Sandbox` 触发预设异常；仅账户与订单相关端点；无撮合、无 ws。因此只能验证请求/解析层，不能验证签名与真实私有流。
另（仓库未接）：Exchange sandbox `api-public.sandbox.exchange.coinbase.com`，需单独注册沙盒账号，可无限加假资金，KYC 要求未能确认，归 B；International(INTX) sandbox 需联系 Coinbase 客户经理，归 C。
来源：https://docs.cdp.coinbase.com/coinbase-app/advanced-trade-apis/sandbox 、https://docs.cdp.coinbase.com/exchange/introduction/sandbox 、https://docs.cdp.coinbase.com/international-exchange/introduction/sandbox.md

### eodhd demo token（A）
`OptApiKey="demo"` 可无限次调用 AAPL.US、TSLA.US、BTC-USD.CC、VTI.US、AMZN.US、EURUSD.FOREX 共 6 个标的，其他返回 403；`v2/exchange-details` 与目录接口 demo 用不了。免费 key（归 B）：邮箱注册，页面称无需信用卡，20 次/天，历史 1 年，延迟 15 分钟。仓库 `eodhd/readme.md` 只列了 AAPL、TSLA、VTI 等，实际是 6 个，可补全。仅数据，无交易。
来源：https://eodhd.com/financial-apis/api-for-historical-data-and-volumes 、https://eodhd.com/pricing

## 三、需要所有者协助（B 类，按工作量从小到大）

排序依据：是否只要邮箱、是否要手机/第三方账号、是否要审批、token 寿命。每项给出最少步骤和最终要交给我们的字段。

1. **deribit**（最省事）
   步骤：在 https://test.deribit.com 邮箱注册（官方称 testnet 无需验证、无需证件，账户与主站完全独立）；Account → API 建 key。
   提供：client_id、client_secret。测试币：官方称可随意充值，具体入口与额度未能确认。
   来源：https://support.deribit.com/hc/en-us/articles/28685393662365-Deribit-Testnet
2. **alpaca**
   步骤：仅邮箱建 Paper Only 账户（官方称任何人可建，未提 KYC 或国家限制），在 paper 面板生成 key。
   提供：key id、secret。Env=test。限制：行情仅 IEX；初始 10 万美元；重置规则官方两处说法矛盾，以面板为准。
   来源：https://docs.alpaca.markets/docs/paper-trading
3. **binance 现货 testnet**
   步骤：用 GitHub 账号登录 https://testnet.binance.vision（需所有者有 GitHub 账号），页面直接生成 key。
   提供：api key、secret。限制：约每月重置（key 保留，余额重新发放）；只有 /api，无 /sapi。合约：官方现行基址是 `demo-fapi.binance.com`，需 Binance 账号在 demo.binance.com 建 key，是否要 KYC 未能确认（第三方说法矛盾）；旧域名 testnet.binancefuture.com 是否已停用未能确认。另有现货 Demo Mode `demo-api.binance.com`，仓库目前未接。
   来源：https://www.binance.com/en-IN/support/faq/detail/ab78f9a1b8824cf0a106b4229c76496d 、https://developers.binance.com/docs/binance-spot-api-docs/testnet/general-info 、https://developers.binance.com/docs/derivatives/usds-margined-futures/general-info
4. **saxo**
   步骤：在开发者门户（免费）创建 Simulation 账户，一键领 24 小时 token（来自官方 Zendesk 搜索摘要，未逐页核实）。
   提供：access token（仅 24 小时，只适合手动联调，不适合长期自动化）。Env=test。SIM 无报告和行情数据；长期运行需 OAuth 应用凭证，SIM 应用能否自助注册未能确认。
   来源：https://www.developer.saxo/openapi/learn/environments 、https://saxobank.zendesk.com/hc/en-us/articles/5231611647517-How-do-I-get-started-with-OpenAPI
5. **oanda**
   步骤：注册免费 fxTrade demo 账户；登录 AMP，My Services → Manage API Access，同意协议后生成 token。
   提供：token、accountID。Env=test。限制：OANDA Global Markets 与 OANDA TMS BROKERS S.A. 分部除外；120 请求/秒/IP，20 路流/IP；demo 是否过期未能确认。
   来源：https://developer.oanda.com/rest-live-v20/introduction/ 、https://developer.oanda.com/rest-live-v20/development-guide/
6. **bybit demo**
   步骤：登录主站账号（是否要 KYC 官方未写，第三方称不需要，未能确认），切到 Demo Trading，头像处进 API 建 key。
   提供：key、secret。Env=demo（testnet 用 Env=test，注册要求未能确认，官方称 testnet 下的 demo 无意义）。限制：订单保留 7 天；不支持 WS Trade；`POST /v5/account/demo-apply-money` 每分钟 1 次，单次上限 USDT 10 万。
   来源：https://bybit-exchange.github.io/docs/v5/demo 、https://bybit-exchange.github.io/docs/v5/guide
7. **okx demo**
   步骤：登录主站账号，Trade → Demo Trading → 个人中心 → Demo Trading API，建 demo key。
   提供：key、secret、passphrase。Env=test（请求头 x-simulated-trading: 1，ws 走 wspap.okx.com）。限制：不支持充提、申赎；key 不因闲置过期；测试币额度、KYC 未能确认。
   来源：https://www.okx.com/docs-v5/en/#overview-demo-trading-services
8. **gate / bingx**
   gate：主站账号，在 API 管理页 "Futures TestNet APIKeys" 页签建独立 key（该点来自第三方，未核实官方）；测试币每天可领 0.1 BTC 或 1000 USDT，余额超 1000 USDT 不能再领，间隔至少 72 小时（官方帮助中心）。Env=test。现货 testnet、KYC 未能确认。来源：https://www.gate.com/docs/developers/apiv4/en/ 、https://www.gate.com/help/futures/futures-operation-tutorial/39101/how-to-trade-futures-on-testnet
   bingx：主站账号，demo 用 VST，新用户永续账户 10 万 VST，低于 2 万可申请更多（官方公告）；仅永续；KYC、是否独立 key 未能确认。来源：https://bingx.com/en/support/articles/15510995361817-perpetual-futures-demo-trading-is-now-live-simulate-futures-trading-with-zero-cost-
9. **grvt**：邮箱或钱包注册，网页建 API key（key、一次性显示的 secret private key、Trading ID 即 sub_account_id）。Env=test。测试币流程官方未写，未能确认。来源：https://api-docs.grvt.io/api_setup/
10. **aster**：钱包连网页，`/en/faucet` 每天领 1000 USDT 与 1000 ASTER，`/en/api-wallet` 建 API wallet（signer 地址与私钥）。提供：user 地址、signer 地址、signer 私钥。Env=test。官方文档未提白名单，但媒体称测试网启动时限 1000 名白名单用户（Discord 申请），矛盾，未能确认。测试网不支持充提与划转。来源：https://docs.asterdex.com/product/aster-chain/aster-testnet 、https://asterdex.github.io/aster-api-website/futures-v3/general-info/
11. **pacifica**：连 Solana Devnet 钱包，领 Devnet SOL，`/faucet` 领测试 USDP，建 Agent Wallet（测试网 key 对主网无效）。可能需要邀请码（`/referral`），来源仅第三方 Hummingbot 文档，官方只有截图，未能确认。Env=test。来源：https://hummingbot.org/exchanges/pacifica/ 、https://pacifica.gitbook.io/docs/testnet/how-to-start-trading/trading-via-api.md
12. **ctrader**（工作量大：要审批）
    步骤：用 cTID 登录 Open API 门户，Applications 页创建应用并等 Spotware 批准（该点来自搜索摘要，未核对原文）；Credentials 取 client_id、client_secret；Playground 选 scope 点 Get token 得 access/refresh token；还要有 demo 交易账户（创建方式未能确认）。
    提供：client_id、client_secret、access token、ctidTraderAccountId。Env=test（demo.ctraderapi.com:5036 JSON）。token 约 30 天，refresh token 无过期。
    来源：https://help.ctrader.com/open-api/proxies-endpoints 、https://help.ctrader.com/open-api/account-authentication/
13. **longbridge**
    步骤：需先有长桥账户，在开发中心启用 paper，取 App Key、Secret、Access Token。官方 FAQ 称开发调试不需要开真实证券账户，开发者认证要求未能确认。
    限制与风险：paper 仅限 HK/SG 账户，US(LBUS) 无 paper；paper 与 live 共用 App Key/Secret 但 Access Token 不同；官方警告 OAuth 模式下 paper 开关无效，live token 会被接受并返回真实数据。仓库按凭证区分环境，使用前务必确认拿到的是 paper token。
    来源：https://open.longbridge.com/docs/qa/general 、https://open.longbridge.com/docs/getting-started
14. **webull**
    HK/SG 站文档称沙盒"无需申请"并提供共享测试账户，但生成 key 需短信验证与交易密码（HK 站），共享测试账户的 key 位置本次未抄录；US(.com) 站需先有 Webull 账户并通过生产 Open API 申请才能用沙盒（来自搜索摘要，沙盒要求原文未能确认），按 C 处理。沙盒行情仅 AAPL。Env=test，HK 站加 Site=hk。沙盒与生产 key 不通用（第三方）。来源：https://developer.webull.hk/apis/docs/getting-started 、https://developer.webull.com/apis/docs/authentication/apply/
15. **massive / tqsdk**：massive 免费 Basic 档每资产类别 5 次/分钟，注册是否要信用卡或手机未能确认，来源 https://massive.com/knowledge-base/article/what-is-the-request-limit-for-massives-restful-apis 、https://massive.com/pricing 。tqsdk 的 TqSim/快期模拟也需要信易(快期)账号，注册要不要手机号未能确认，免费账户仅期货、商品期权、股指期权与四个指数的实时行情，来源 https://doc.shinnytech.com/tqsdk/latest/intro.html 、https://doc.shinnytech.com/tqsdk/latest/usage/mddatas.html 。仓库 tqsdk 字段：ApiKey=信易账户，ApiSecret=密码，Env=test。

## 四、门槛高或无测试环境（C/D）

C 类：
- hyperliquid：本地私钥即可，但同一地址必须先在主网存过款才能在 https://app.hyperliquid-testnet.xyz/drip 领 1000 mock USDC（官方硬性前提）。API 不需单独 key，私钥签名即可。来源：https://hyperliquid.gitbook.io/hyperliquid-docs/onboarding/testnet-faucet
- bitget：demo 页明写 "KYC is needed"。来源：https://www.bitget.com/docs/uta/demo-trading/rest-api
- ig：必须先有 IG 真实账户，再切 demo 并在 My Account → Settings → API Keys 生成 key；demo-api.ig.com 基址官方页未列出，未能确认。来源：https://labs.ig.com/gettingstarted
- tradovate：官方 API key 页只列字段（name、password、appId、appVersion、sec、cid），资金门槛与订阅未写；社区称需资金账户加约 25 美元/月 API 订阅且 demo 可用性矛盾，未能确认。来源：https://partner.ninjatrader.com/connect/overview/quick-setup/api-keys 、https://community.tradovate.com/t/how-do-i-access-the-api/2380
- tiger：文档称开通 OpenAPI 需已入金账户，且模拟账户在入金后才出现；另一页称注册开发者即自动生成，矛盾，保守按 C。凭证 tiger_id、私钥、账号。来源：https://docs-en.itigerup.com/docs/prepare 、https://docs-en.itigerup.com/docs/account-type
- kis：模拟与实盘 App Key 分开申请，流程要求韩国认证与手机验证；外国人资格、是否要先有真实账户未能确认；官方门户抓取返回 403，模拟域名来自第三方 https://wikidocs.net/453543
- cryptocom：UAT 仅限受邀机构账号。来源：https://help.crypto.com/en/articles/3511424-api
- databento：必须绑卡，送 $125 历史额度，官方博客称额度用完前不扣费、6 个月到期，但用户协议称到期日由其自行设定，未能确认。仓库适配器仅历史数据。来源：https://databento.com/docs/faqs/usage-pricing-and-data-credits 、https://databento.com/blog/why-payment-information-required
- tushare：注册送 100 积分，补全资料 +20；关键接口 2000 积分起，注册是否强制手机/实名未能确认。来源：https://tushare.pro/document/1?doc_id=13 、https://tushare.pro/document/1?doc_id=108

D 类（只能用实盘只读密钥，或录制回放/桩测试）：
- kucoin：沙盒 2023-07-10 下线，官方公告。https://www.kucoin.com/announcement/kucoin-will-delist-the-sandbox-mode-0629
- mexc：官方 API 页写明无沙盒。https://www.mexc.com/mexc-api
- htx：官方文档未找到测试环境；"无测试网"仅有第三方佐证（ccxt），官方声明未能确认。
- backpack：官方文档与支持站无 testnet，仅第三方对比页佐证。https://docs.backpack.exchange
- edgex：官方文档无测试网；第三方 SDK 里的 testnet.edgex.exchange 与 quote-testnet.edgex.exchange 实测 302 到 Cloudflare Access 登录页，外部不可达。
- zerodha：官方 FAQ 称无沙盒；个人版 API 免费但无行情，Connect 版 500 卢比/月。https://support.zerodha.com/category/trading-and-markets/kite-api/articles/what-are-the-charges-for-kite-apis

## 五、对本仓库的发现（只记录，未改代码）

- binance：官方现行合约 testnet 基址是 `demo-fapi.binance.com`（与适配器一致）；现货 Demo Mode `demo-api.binance.com` 仓库未接。
- coinbase：Exchange sandbox 与 INTX sandbox 仓库均未接。
- eodhd：readme 列的 demo 标的少于实际 6 个。
- longbridge：见上文 paper 开关在 OAuth 模式下失效的风险。
- cryptocom：UAT 基址已按 Env=test 接好，但仅受邀机构账号可用。

## 六、多个来源的可信度提示

- 官方文档直读：kraken、deribit、alpaca、paradex、coinbase、kucoin、mexc、zerodha、oanda、saxo、bitget 等。
- 部分条目来自搜索摘要或第三方，已在条目中标注；其中 binance 旧合约域名、tradovate、tiger、kis、pacifica、aster 白名单存在来源矛盾，需所有者实际操作时再确认。
- 无认证探活（2026-12-08）：hyperliquid、dydx、paradex、extended、lighter、grvt、pacifica、aster 的测试网主机均在线；edgex 测试域名被拦截。
