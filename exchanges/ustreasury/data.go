package ustreasury

// Host keys.
const (
	HostFiscal   = "fiscal"   // FiscalData API
	HostTreasury = "treasury" // home.treasury.gov daily rates feed
	HostFred     = "fred"     // St. Louis Fed FRED API
)

// API method names (keys of Apis).
const (
	MethodAuctions     = "auctions"
	MethodTreasuryRate = "treasuryRate"
	MethodFredObs      = "fredObservations"
)

// Yield curve names accepted by FetchYieldCurves.
const (
	CurvePar  = "par"  // daily par yield curve (nominal)
	CurveReal = "real" // daily par real yield curve (TIPS)
)

// curveTypes maps curve names to the `type` value of the Treasury rates feed.
var curveTypes = map[string]string{
	CurvePar:  "daily_treasury_yield_curve",
	CurveReal: "daily_treasury_real_yield_curve",
}

const (
	issuer      = "US Treasury"
	currency    = "USD"
	faceValue   = 100.0
	fiscalPage  = 10000
	treasuryDay = "2006-01-02"
)

// auctionFields are the auctions_query columns kept on a Market.
const auctionFields = "cusip,security_type,security_term,int_rate,int_payment_frequency,maturity_date,issue_date," +
	"auction_date,original_issue_date,floating_rate,spread,inflation_index_security,min_bid_amt"
