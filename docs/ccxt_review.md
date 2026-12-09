# ccxt 对照审计记录

对照 ccxt 最新代码（`ts/src/{bitget,gate,hyperliquid,okx,bybit,binance}.ts`及其pro/abstract）审计本库适配器的结论。只采用有明确价值、且有官方文档或ccxt代码双重证据的改动；不为与ccxt对齐而搬运功能。

## 已修复

| 交易所 | 问题 | 处理 |
| --- | --- | --- |
| bitget | 对冲模式`side`发成交方向，平仓单打到反方向仓位 | 下单发仓位方向，解析时还原成交方向并置ReduceOnly |
| bitget | 时间戳错误(40004/40005/40008)被映射为密钥错误等错误码差异 | 对齐ccxt/官方；时间戳类→CodeExpired |
| bitget | WatchOHLCVs拒绝3m | 实测服务端支持，移除限制 |
| gate | 现货`account`字段被根包凭证账户名吞掉，从未发出 | 透传键改为`acctType`，签名阶段改回`account` |
| gate | 不支持统一账户；`enable_decimal`合约被拒；K线limit静默变100；错误label缺失 | 按账户探测`/account/detail`；支持小数张数；按上限截断；补label |
| gate | 现货订单分页卡在100条；统一账户现货余额推送 | 通用`pageList`分页；统一账户WS余额推送触发重新拉取 |
| hyperliquid | 价格为0的限价单被当市价IOC发出 | 仅市价类订单走市价；其余缺价返回CodeParamRequired |
| hyperliquid | triggered状态被报成已成交；FetchOrders重复；用户签名动作带vaultAddress；统一账户余额为0 | 状态映射为open；按oid保留最新；去掉vault；读取userAbstraction |
| okx | 现货市价按币数量买入实际按计价币；币→张浮点丢1张；UnWatch永远失败；6h以上K线按UTC+8；衍生品K线量为张数；仅until的K线；资金费率历史用预测值 | 见`exchanges/okx/audit_fix_test.go`回归测试 |
| okx | 币本位名义价值/成交额/下单换算；衍生品ticker量；当前杠杆只查cross；按计价币的现货单；WS成交去重 | 币本位数量保持张数，名义价值=张数×面值；其余按文档修正 |
| okx | CalcMaintMargin速算扣除 | 档位费率作用于整仓、Cum=0（依据为OKX公布公式，无官方明文，见遗留项） |
| okx/bybit | 错误码映射缺口（50102→CodeExpired；Bybit 170033/110051-53/10018/170222/170007等） | 对齐官方文档与ccxt |
| bybit | 维持保证金比率小100倍、速算扣除错；最大杠杆向上取整；私有持仓/钱包WS用部分列表覆盖缓存；WS K线周期不稳定 | 使用接口mmDeduction；向下取整；按键合并；固定标准写法 |
| bybit | 币本位WS成交额；orderLinkId超36字符；现货条件单不在FetchOpenOrders；订单状态/TIF缺映射；WS登录时钟 | 见`bybit`回归测试 |
| binance | USD-M追踪止损激活价参数名；EditOrder未取整；GetLeverage永远首档；WS持仓与REST不一致；逐仓余额无逗号；收益历史发未设置参数；现货成交额为0 | 见`exchanges/binance/audit_fix_test.go` |
| binance | 币本位K线Quote；对冲模式reduceOnly；SetLeverage错误变量；合约Free；算法单状态；WS订单簿竞态 | 见`exchanges/binance/audit_fix2_test.go`；Free优先用availableBalance |
| utils | Ed25519/RSA不支持标准PKCS#8，Ed25519会panic；binance靠密钥长度猜类型 | 统一PEM解析，新增`DetectPemKeyType`，binance改用之 |
| onchain | EIP-712对缺失/错误类型字段静默按空值哈希 | 改为返回错误，增加整数范围检查 |

## 有意不采纳的ccxt设计
- 订单簿crc32校验（需保留原始价格字符串，要改`OdBookSide`核心结构）。
- Hyperliquid HIP-3 builder dex、builder费用、twap、`sendAsset`等；Gate交割合约/期权/批量下单；Bitget追踪委托、UTA v3、杠杆账户。
- OKX 51400~51402/51503映射为"订单不存在"（本库有意区分为不可撤销）；现货条件单`tdMode=cash`（官方文档允许，仅ccxt注释称被拒，未证实）。
- Bybit逐仓由tradeMode推断（现有测试明确要求不用；ccxt称已弃用）；经典账户余额回退（文档无依据）。

## 遗留项
1. **OKX维持保证金**：现按整仓费率计算，若OKX实际按档位分段累进则会少算，需对照官方公式确认。
2. **Binance fapi v2**（account/positionRisk/balance）官方已标记弃用（2024-07公告，无下线日期），尚未迁移v3。
3. **FetchMyTrades**（bitget/gate/hyperliquid）的参数与返回格式依据文档记忆编写，仅有stub测试，未用真实账户验证；Bitget对冲模式成交`side`语义、89天窗口、2000条上限待核实。
4. 私有接口（下单/撤单/改单/余额）在新增的bitget/gate/hyperliquid上仅验证了签名向量、stub与公网只读冒烟，未做真实下单验证；上线前请用各自模拟盘/测试网小额验证。
5. OKX手续费符号保持OKX原始负号（其他适配器为正数），按决定暂不统一。
6. 币本位合约在bitget等新适配器上无法在线验证（实时市场列表为空）。
7. Hyperliquid已知缺口：HIP-3、isolated margin调整、scheduleCancel、spotSend/sendAsset、ticker无买卖一档。
8. 全量`go test ./...`中依赖`local.json`/联网的测试（根包、bex、binance、okx的`TestApi_*`等）和`utils.TestGetSystemProxy`在无配置环境下失败，属原有情况。
