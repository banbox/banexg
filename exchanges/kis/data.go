package kis

import "github.com/banbox/banexg"

// Host keys. REST and the websocket gateway differ per environment (production / VTS paper trading, Env "test").
const (
	HostRest = "rest"
	HostWs   = "ws"
	// HostMaster is the base URL of the KRX master files (kospi_code.mst.zip, kosdaq_code.mst.zip).
	HostMaster = "master"
)

// Option and param keys specific to KIS.
const (
	// banexg.OptSymbols seeds LoadMarkets with these standard symbols (005930.KS, 247540.KQ) and skips the master file download.
	// OptHtsID is the HTS id that keys the order notice stream, an option or a key of an account's credentials.
	OptHtsID = "HtsId"
	// OptExchange is the default trading venue of quotes and orders: KRX (default), NXT (Nextrade) or SOR (integrated).
	OptExchange = "Exchange"

	// ParamExchange overrides the trading venue of one call (KRX / NXT / SOR).
	ParamExchange = "exchange"
	// ParamOrdDvsn is the raw KIS order division code (ORD_DVSN), e.g. "03" best limit, "05" pre-market after hours.
	ParamOrdDvsn = "ordDvsn"
	// ParamSellType is the KIS SLL_TYPE of sell orders (01 normal, 02 arbitrary, 05 lending); default 01.
	ParamSellType = "sellType"
)

// Methods (keys of Apis).
const (
	MethodToken        = "token"
	MethodApproval     = "approval"
	MethodPrice        = "price"
	MethodAskingPrice  = "askingPrice"
	MethodDailyChart   = "dailyChart"
	MethodMinuteChart  = "minuteChart"
	MethodHoliday      = "holiday"
	MethodBalance      = "balance"
	MethodOrder        = "order"
	MethodOrderRvseCnl = "orderRvseCnl"
	MethodDailyCcld    = "dailyCcld"
)

// TR ids. The leading T/J/C of an id turns into V on the paper trading environment.
const (
	trPrice       = "FHKST01010100"
	trAskingPrice = "FHKST01010200"
	trDailyChart  = "FHKST03010100"
	trMinuteChart = "FHKST03010230"
	trHoliday     = "CTCA0903R"
	trBalance     = "TTTC8434R"
	trSell        = "TTTC0011U"
	trBuy         = "TTTC0012U"
	trRvseCnl     = "TTTC0013U"
	trCcldInner   = "TTTC0081R" // orders of the last 3 months
	trCcldBefore  = "CTSC9215R" // older orders
)

// Websocket TR ids: trade prices, order book, order notices (production / paper trading).
const (
	wsNotice     = "H0STCNI0"
	wsNoticeTest = "H0STCNI9"
	wsMaxSubs    = 41 // registrations per app key
)

const (
	krwCode    = "KRW"
	suffixKS   = ".KS"
	suffixKQ   = ".KQ"
	boardKOSPI = "KOSPI"
	boardKOSDQ = "KOSDAQ"
	exgKRX     = "KRX"
	exgNXT     = "NXT"
	exgSOR     = "SOR"
)

// venue describes how a trading venue is addressed by REST (market division, order exchange id) and by websocket TRs.
type venue struct{ div, orderID, wsTrade, wsBook string }

var venues = map[string]venue{
	exgKRX: {"J", "KRX", "H0STCNT0", "H0STASP0"},
	exgNXT: {"NX", "NXT", "H0NXCNT0", "H0NXASP0"},
	exgSOR: {"UN", "SOR", "H0UNCNT0", "H0UNASP0"},
}

// KIS order division codes (ORD_DVSN).
const (
	dvsnLimit     = "00"
	dvsnMarket    = "01"
	dvsnIocLimit  = "11"
	dvsnFokLimit  = "12"
	dvsnIocMarket = "13"
	dvsnFokMarket = "14"
)

var (
	// ordDvsnNoPrice lists the divisions that carry no price (ORD_UNPR is sent as 0).
	ordDvsnNoPrice = map[string]bool{"01": true, "03": true, "04": true, "05": true, "06": true, "13": true, "14": true, "15": true, "16": true}

	// ordDvsnType maps ORD_DVSN to banexg order types and time in force.
	ordDvsnType = map[string]string{
		"00": banexg.OdTypeLimit, "01": banexg.OdTypeMarket, "02": banexg.OdTypeLimit, "03": banexg.OdTypeLimit,
		"04": banexg.OdTypeLimit, "05": banexg.OdTypeMarket, "06": banexg.OdTypeMarket, "07": banexg.OdTypeLimit,
		"11": banexg.OdTypeLimit, "12": banexg.OdTypeLimit, "13": banexg.OdTypeMarket, "14": banexg.OdTypeMarket,
		"15": banexg.OdTypeLimit, "16": banexg.OdTypeLimit,
	}
	ordDvsnTif = map[string]string{
		"11": banexg.TimeInForceIOC, "13": banexg.TimeInForceIOC, "15": banexg.TimeInForceIOC,
		"12": banexg.TimeInForceFOK, "14": banexg.TimeInForceFOK, "16": banexg.TimeInForceFOK,
	}
)
