package ustreasury

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// USTreasury is a read-only data source: Treasury securities (FiscalData), daily
// yield curves (home.treasury.gov) and FRED time series.
type USTreasury struct {
	*banexg.Exchange
}

func New(options map[string]interface{}) (*USTreasury, *errs.Error) {
	exg := &USTreasury{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "ustreasury",
				Name:      "US Treasury",
				Countries: []string{"US"},
			},
			RateLimit: 200,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{
					HostFiscal:   "https://api.fiscaldata.treasury.gov/services/api/fiscal_service/v1",
					HostTreasury: "https://home.treasury.gov/resource-center/data-chart-center/interest-rates",
					HostFred:     "https://api.stlouisfed.org/fred",
				},
				Www: "https://fiscaldata.treasury.gov",
				Doc: []string{
					"https://fiscaldata.treasury.gov/api-documentation/",
					"https://home.treasury.gov/resource-center/data-chart-center/interest-rates",
					"https://fred.stlouisfed.org/docs/api/fred/",
				},
			},
			Apis: map[string]*banexg.Entry{
				MethodAuctions:     {Path: "accounting/od/auctions_query", Host: HostFiscal, Method: "GET", Cost: 1},
				MethodTreasuryRate: {Path: "daily-treasury-rates.csv/{year}/all", Host: HostTreasury, Method: "GET", Cost: 1},
				MethodFredObs:      {Path: "series/observations", Host: HostFred, Method: "GET", Cost: 1, Auth: true},
			},
			TimeFrames: map[string]string{"1d": "1d"},
			Has:        map[string]map[string]int{"": {banexg.ApiFetchOHLCV: banexg.HasOk}},
			CredKeys:   map[string]bool{"ApiKey": true}, // only the FRED series (FetchOHLCV) need it
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{banexg.ApiFetchOHLCV: {
				{Key: "units", Doc: "FRED transformation; frequency, aggregation_method, realtime_start ... pass through too"},
			}}},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.MapApiError = mapApiError
	exg.Self = exg
	err := exg.Init()
	return exg, err
}

var (
	_ banexg.BondInfoFetcher   = (*USTreasury)(nil)
	_ banexg.YieldCurveFetcher = (*USTreasury)(nil)
)

var (
	_ banexg.Venue        = (*USTreasury)(nil)
	_ banexg.OHLCVFetcher = (*USTreasury)(nil)
)

var _ banexg.DataSource = (*USTreasury)(nil)
