# china

国内期货/期权的合约规则库（离线，无需凭证，不联网）：品种代码解析、合约乘数、保证金与杠杆、手续费、交易时段。

- 支持：`LoadMarkets`（没有合约列表，只加载 `banexg.ParamSymbols` 指定的合约）、`MapMarket`、`CalculateFee`
  （`params["offset"]="close_today"` 按平今费率计）、杠杆档位。
- 不支持：行情、账户、下单、数据流（实盘行情与交易见 `tqsdk`）。无模拟环境。
- 规则数据内置于 `markets.yml`，需按交易所和期货公司公告人工维护，可能滞后，费率与保证金以期货公司为准；
  未与实时数据核对。
- 非期权期货市场提供 `Underlying`（与 `Product` 相同）、`MarginRate`、`Futures.DeliveryMonth`（YYYYMM，主连/指数为空）。
- 中性规则字段：`Product`（交易所写法的品种代码：上期所/能源中心/大商所/广期所小写，郑商所/中金所大写；`Underlying` 与之相同）、
  `FeeSpec`（`markets.yml` 手续费：`wan` 为按成交额 `notional`，`lot` 为按手 `contract`；单列了平今费率才有 `CloseToday`；
  `Source=venue`，币种 CNY）、`MarginSpec.InitLong/InitShort`（= `MarginRate`）、`Rules`（涨跌停幅度来自 `limit_chg_pct`，
  T+0、可做空、平今模式、交割方式来自 `banexg.ExchangeRules`）。期权只有 `FeeSpec`。
- `ExgReal` 是 ISO 10383 MIC（`XSGE`、`XINE`、`XDCE`、`XZCE`、`CCFX`、`GFEX`；`markets.yml` 里仍写交易所代码）。`Quote`/`Settle` 为 `CNY`，`CalculateFee` 的 `Fee.Currency` 随之为 `CNY`。
- `CalculateFee` 的 `close_today`：品种未单列平今费率时按平仓费率计。

以下为规则数据来源。

## 手续费
[金信期货手续费](https://www.jinxinqh.com/article/3667)  
[东方财富期货手续费公告](https://www.eastmoneyfutures.com/pages/service/sxf.html)  
[东航期货手续费](https://www.cesfutures.com/page/gsgg/#/index/jyssxf/qh)  

## 保证金
[方正中期期货保证金公告](https://www.founderfu.com/qihuojiaoyiguize/259.html)  
[东航期货保证金](https://www.cesfutures.com/page/gsgg/#/index/jcbzj)  
[创元期货保证金](https://www.cyqh.com.cn/trading-tips/19373.html)  


## 涨跌停&最小变动
[东方财富期货品种规则](https://www.eastmoneyfutures.com/pages/service/jygz.html)  
[金信期货品种最小变动](https://www.jinxinqh.com/article/68)  

## 异常交易监控
[金信期货各交易所异常交易监控标准和处理程序](https://www.jinxinqh.com/article/5108)  

## 日/夜盘交易时间
[金信期货日夜盘交易时间表](https://www.jinxinqh.com/article/205)  
[方正中期期货交易时段汇总](https://www.founderfu.com/qihuojiaoyiguize/368.html)  

## 具体品种详细信息
[申银万国期货品种](https://www.sywgqh.com.cn/Pc/Invest_School/Future_School)
