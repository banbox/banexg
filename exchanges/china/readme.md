# china

国内期货/期权的合约规则库（离线，无需凭证，不联网）：品种代码解析、合约乘数、保证金与杠杆、手续费、交易时段。

- 支持：`LoadMarkets`（没有合约列表，只加载 `banexg.ParamSymbols` 指定的合约）、`MapMarket`、`CalculateFee`
  （`params["offset"]="close_today"` 按平今费率计）、杠杆档位。
- 不支持：行情、账户、下单、数据流（实盘行情与交易见 `tqsdk`）。无模拟环境。
- 规则数据内置于 `markets.yml`，需按交易所和期货公司公告人工维护，可能滞后，费率与保证金以期货公司为准；
  未与实时数据核对。
- 非期权期货市场提供 `Underlying`（品种代码）、`MarginRate`、`Futures.DeliveryMonth`（YYYYMM，主连/指数为空）。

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
