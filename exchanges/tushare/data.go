package tushare

import "github.com/banbox/banexg"

// Host keys.
const HostMain = "main"

// Tushare Pro interface names; they are also the keys of Apis.
const (
	MethodStockBasic  = "stock_basic"
	MethodFundBasic   = "fund_basic"
	MethodIndexBasic  = "index_basic"
	MethodDaily       = "daily"
	MethodWeekly      = "weekly"
	MethodMonthly     = "monthly"
	MethodStkMins     = "stk_mins"
	MethodFundDaily   = "fund_daily"
	MethodIndexDaily  = "index_daily"
	MethodAdjFactor   = "adj_factor"
	MethodFundAdj     = "fund_adj"
	MethodDividend    = "dividend"
	MethodTradeCal    = "trade_cal"
	MethodIncome      = "income"
	MethodBalance     = "balancesheet"
	MethodCashflow    = "cashflow"
	MethodDailyBasic  = "daily_basic"
	MethodStkLimit    = "stk_limit"
	MethodSuspend     = "suspend_d"
	MethodIndexWeight = "index_weight"
	MethodIndexClass  = "index_classify"
	MethodIndexMember = "index_member_all"
	MethodNameChange  = "namechange"
	paramFields       = "fields"
	paramReportType   = "report_type"
	paramScheme       = "scheme"
	paramLevel        = "level"
	schemeSW2021      = "SW2021"
	defLimit          = 100
	currency          = "CNY"
	periodAnnual      = "annual"
	periodQuarter     = "quarter"
	periodTTM         = "ttm"
	periodDaily       = "daily"
	valuationFinHour  = 17 // daily_basic is published between 15:00 and 17:00
	lotSize           = 100.0
	starMinShares     = 200.0
	stockTick         = 0.01
	etfTick           = 0.001
	reportTypeDefault = "1" // consolidated statements
)

var allMethods = []string{
	MethodStockBasic, MethodFundBasic, MethodIndexBasic, MethodDaily, MethodWeekly, MethodMonthly, MethodStkMins,
	MethodFundDaily, MethodIndexDaily, MethodAdjFactor, MethodFundAdj, MethodDividend, MethodTradeCal,
	MethodIncome, MethodBalance, MethodCashflow, MethodDailyBasic, MethodStkLimit, MethodSuspend,
	MethodIndexWeight, MethodIndexClass, MethodIndexMember, MethodNameChange,
}

// Market suffix of a ts_code to the ISO 10383 MIC; other suffixes (CSI, SI) are index vendors without a MIC.
var micBySuffix = map[string]string{"SH": "XSHG", "SZ": "XSHE", "BJ": "BJSE"}

// Daily-or-longer interfaces by asset class and timeframe.
var barApis = map[string]map[string]string{
	banexg.AssetStock: {"1d": MethodDaily, "1w": MethodWeekly, "1M": MethodMonthly},
	banexg.AssetETF:   {"1d": MethodFundDaily},
	banexg.AssetIndex: {"1d": MethodIndexDaily},
}

// timeFrames: the freq values of stk_mins (intraday, stocks only, separate permission) and the daily-or-longer bars.
var timeFrames = map[string]string{"1m": "1min", "5m": "5min", "15m": "15min", "30m": "30min", "1h": "60min", "60m": "60min",
	"1d": MethodDaily, "1w": MethodWeekly, "1M": MethodMonthly}

// Adjustment factor interfaces by asset class.
var adjApis = map[string]string{banexg.AssetStock: MethodAdjFactor, banexg.AssetETF: MethodFundAdj}

// Rows per page below which a response is known to be complete. Documented limits are 6000 (daily, weekly),
// 4500 (monthly), 8000 (stk_mins), 2000 (fund_adj, dividend); smaller values only cost an extra request.
var pageCaps = map[string]int{
	MethodDaily: 5000, MethodWeekly: 5000, MethodMonthly: 4000, MethodStkMins: 7000,
	MethodFundDaily: 5000, MethodIndexDaily: 5000, MethodDailyBasic: 5000,
}

const defPageCap = 2000

const (
	barFields       = "ts_code,trade_date,open,high,low,close,vol,amount"
	tickFields      = barFields + ",pre_close,change,pct_chg"
	limitFields     = "ts_code,trade_date,up_limit,down_limit"
	limitHistFields = limitFields + ",pre_close"
	suspendFields   = "ts_code,trade_date,suspend_type"
	minFields       = "ts_code,trade_time,open,high,low,close,vol,amount"
	adjFields       = "ts_code,trade_date,adj_factor"
	divFields       = "ts_code,end_date,ann_date,div_proc,stk_div,stk_bo_rate,stk_co_rate,cash_div,cash_div_tax,record_date,ex_date,pay_date,imp_ann_date"
	basicField      = "ts_code,trade_date,close,turnover_rate,turnover_rate_f,volume_ratio,pe,pe_ttm,pb,ps,ps_ttm,dv_ratio,dv_ttm," +
		"total_share,float_share,free_share,total_mv,circ_mv,limit_status"
	stockFields = "ts_code,symbol,name,enname,area,industry,market,exchange,curr_type,list_status,list_date,delist_date,is_hs"
	fundFields  = "ts_code,name,management,fund_type,found_date,list_date,delist_date,status,type,market,benchmark,invest_type"
	indexFields = "ts_code,name,fullname,market,publisher,category,base_date,base_point,list_date,exp_date"

	weightFields   = "index_code,con_code,trade_date,weight"
	classifyFields = "index_code,industry_name,level,industry_code,is_pub,parent_code,src"
	memberFields   = "l1_code,l2_code,l3_code,ts_code,name,in_date,out_date,is_new"
	nameFields     = "ts_code,name,start_date,end_date,ann_date,change_reason"
)
