package eodhd

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func New(options map[string]interface{}) (*EODHD, *errs.Error) {
	apis := make(map[string]*banexg.Entry, len(apiPaths))
	for name, path := range apiPaths {
		cost := 1.0
		if c, ok := apiCosts[name]; ok {
			cost = c
		}
		apis[name] = &banexg.Entry{Path: path, Host: HostMain, Method: "GET", Cost: cost, Auth: true}
	}
	exg := &EODHD{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:   "eodhd",
				Name: "EODHD",
			},
			// 1000 requests a minute on paid plans
			RateLimit: 60,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostMain: "https://eodhd.com/api"},
				Www:  "https://eodhd.com",
				Doc:  []string{"https://eodhd.com/financial-apis/"},
			},
			Apis:       apis,
			TimeFrames: timeFrames,
			CredKeys:   map[string]bool{"ApiKey": true},
			Spec: banexg.VenueSpec{Options: []banexg.ParamDoc{
				{Key: banexg.OptExchanges, Doc: "EODHD exchange codes (US, SHG, LSE ...) LoadMarkets loads, default US; not MICs"},
				{Key: OptDelisted, Doc: "bool: also load delisted tickers, marked inactive"},
			}},
		},
	}
	// a catalog of chosen exchanges, or one that also lists delisted symbols, must not replace another's shared cache
	if exgs := utils.GetMapVal(options, banexg.OptExchanges, []string(nil)); len(exgs) > 0 {
		exg.MarketsKey = strings.Join(exgs, ",")
	}
	if utils.GetMapVal(options, OptDelisted, false) {
		exg.MarketsKey += "|delisted"
	}
	exg.Auth, exg.Split = auth, jsonQuery
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.MapApiError = mapApiError
	exg.Self = exg
	if err := exg.Init(); err != nil {
		return nil, err
	}
	if len(exg.CareMarkets) == 0 {
		exg.CareMarkets = []string{banexg.MarketSpot}
	}
	return exg, nil
}

var (
	_ banexg.OHLCVFetcher         = (*EODHD)(nil)
	_ banexg.TickerFetcher        = (*EODHD)(nil)
	_ banexg.CalendarProvider     = (*EODHD)(nil)
	_ banexg.CalendarSpanProvider = (*EODHD)(nil)
	_ banexg.CorpActionFetcher    = (*EODHD)(nil)
	_ banexg.AdjFactorFetcher     = (*EODHD)(nil)
	_ banexg.FundamentalsFetcher  = (*EODHD)(nil)
)

var (
	_ banexg.Venue = (*EODHD)(nil)
)

var _ banexg.DataSource = (*EODHD)(nil)
