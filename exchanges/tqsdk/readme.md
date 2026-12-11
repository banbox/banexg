# tqsdk

天勤 TqSdk（信易科技）：国内期货/期权行情与交易。合约规则、费用沿用 `china`；交易时段优先用接口给出的每合约时段（Asia/Shanghai，夜盘可跨零点），没给才用内置规则。

```go
exg, err := bex.New("tqsdk", map[string]interface{}{
    "ApiKey": "信易账户", "ApiSecret": "密码",   // 行情和交易必需
    "Env": "test",                               // 快期模拟账户
})
```

## 凭证与选项

信易账户在快期官网注册。

| 选项 | 含义 |
|---|---|
| ApiKey / ApiSecret | 信易（shinnytech）账户与密码，换取 JWT，行情和交易都需要 |
| UID / Password | 期货公司资金账号与密码（仅实盘） |
| `broker_id`（账户凭证键或选项） | 期货公司名，如 `H海通期货`；`快期模拟` 或 `Env=test` 为模拟账户，无需期货账号 |
| `client_app_id` / `client_system_info`（账户凭证键） | 看穿式监管信息，需由官方闭源 `tqsdk_ctpse` 预先生成，本包不生成 |
| `WithExpired` | bool：`LoadMarkets` 保留过期合约 |

`Env=test` 只切换到模拟账户，服务器地址与实盘相同。

## 能力

- 行情：`LoadMarkets`（含期权）、ticker、盘口（最多 5 档）、K线（周期 ≤1d 或整日，单次最多 10000 根）、盘口与K线推送。
- 主力/指数：`KQ.m@SHFE.rb`、`KQ.i@SHFE.rb` 作为 `rb888`、`rb000` 市场，`Info.underlying_symbol` 为当前主力合约；支持合约链查询。
- 日历：`FetchCalendar`，来自公开节假日文件。`market` 为合约 symbol（带时段）或交易所代码/MIC（`SHFE`、`XSGE` 等，只返回日期）；其他值报错。
  起止按北京时间日期闭区间；夜盘列在它结算所属的交易日下（周五夜盘列在周一），节假日前一晚不开夜盘、不列出。
  只回答节假日文件覆盖的自然年（`FetchCalendarSpan` 返回该范围），超出部分被截掉而不是按普通工作日返回。
- 交易：下单、撤单、查单（仅当日）、资金、持仓（多空分开，今昨仓在 `Info.today/yesterday`）、成交/资金/持仓推送。
- 订单类型：仅 `limit`、`market`（CFFEX、SHFE、INE 及大商所期权不接受市价单）。`timeInForce`：DAY/GTC=当日有效、IOC、FOK（郑商所期货不支持 FOK）。`params["orderPriceType"]`=BEST|FIVELEVEL 仅 CFFEX（旧键 `priceType` 会报错）。
- 下单未在时限内确认返回 `CodeExecutionUnknown`，用 `FetchOrder` 核实。
- 数量单位为手。
- 开平：`params["offset"]` 取 `open`（默认）/`close`/`close_today`（仅 SHFE/INE）/`close_yesterday`，`reduceOnly` 等同 close（旧键 `closeToday` 会报错）。SHFE/INE 的 close 按持仓自动选昨仓或今仓，两者混合时拒绝并提示拆单。

## 未实现

- 结算价序列（未发现稳定公开接口）；历史成交、历史订单（网关仅保留当日）。
- 条件单、止盈止损、改单（需撤单重下）。

## 合规与限额（以下均未核实，需自行向期货公司和交易所确认）

- 程序化交易报告：2025-10 起交易所/监管对程序化交易有报告和备案要求，具体适用范围、高频判定阈值 未核实。
- 看穿式监管：实盘接入需要 AppID 与终端信息，使用第三方客户端的授权与备案 未核实。
- 免费版/专业版：行情与交易权限由 token 的 grants（`futr`、`tq_dl` 等）决定；免费版是否限制多合约订阅、历史 K 线深度或实盘账户数（自动绑定最多 3 个）以官方说明为准 未核实。
- 许可：参考实现 tqsdk-python 为 Apache-2.0；tqsdk-go 为 GPLv3，仅作协议参考，未复制代码。

## 验证情况

仅用内置假服务器做过离线测试，没有账户的联网验证记录。`BANEXG_LIVE=1 TQ_USER=.. TQ_PASS=.. go test ./exchanges/tqsdk -run Live -v` 做联网冒烟。

## 市场与账户字段
`Underlying`（期货与 `Product` 相同，期权为标的合约的天勤代码）、`Futures.DeliveryMonth`、`MarginRate`（来自 `china` 规则；接口给的每手保证金金额在 `Info`）、`Limits.Market.Max`。
中性规则字段：`Product`（交易所写法的品种代码，如 `rb`、`SR`）、`Rules`（T+0、可做空、有涨跌停及幅度、平今模式 `CloseMode`、交割方式，
来自 `china` 规则与交易所公开规则）、`FeeSpec`（`china` 手续费表：按金额或按手、平今费率）、`MarginSpec`（多空保证金率来自 `china`；
`InitLongAmt/InitShortAmt` 为合约列表给出的每手保证金金额，是列表生成时的快照）。合约列表里的每手手续费金额（`Info.commission`，列表生成当日的快照，没有平今区分）只在 `china` 规则没有该品种的手续费表时才作为 `FeeSpec`（`FeeBasisContract`、`FeeSourceVenue`）；该字段是否等于交易所标准未经联网核实。
`ExgReal` 为 MIC（`XSGE` 等），`Quote`/`Settle` 为 `CNY`。
余额提供 Equity / Margin / MarginFree，持仓提供 `Frozen`。
