package tushare

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Tushare is a read-only data source for China A-share markets (Tushare Pro HTTP API).
type Tushare struct {
	*banexg.Exchange
	sectors utils.Cache[[]*banexg.GroupInfo] // index_classify by scheme (src), see sectorsOf
}

func New(options map[string]interface{}) (*Tushare, *errs.Error) {
	apis := make(map[string]*banexg.Entry, len(allMethods))
	for _, name := range allMethods {
		apis[name] = &banexg.Entry{Host: HostMain, Method: "POST", Cost: 1, More: map[string]interface{}{"api": name}}
	}
	exg := &Tushare{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "tushare",
				Name:      "Tushare",
				Countries: []string{"CN"},
			},
			// 200 requests per minute for 2000 points, the lowest level that serves most interfaces
			RateLimit: 300,
			Options:   options,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostMain: "http://api.tushare.pro"},
				Www:  "https://tushare.pro",
				Doc:  []string{"https://tushare.pro/document/2"},
			},
			Apis:       apis,
			TimeFrames: timeFrames,
			CredKeys:   map[string]bool{"ApiKey": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{{Key: banexg.OptAssets, Doc: "asset classes to list: stock, etf, index"}},
				Params: map[string][]banexg.ParamDoc{
					"FetchFinReports": {{Key: paramReportType, Doc: "Tushare report_type, default 1 (consolidated)"}},
					"FetchGroups": {
						{Key: paramScheme, Doc: "sector classification (index_classify src) for kind sector, default SW2021"},
						{Key: paramLevel, Doc: "only sectors of this level for kind sector: L1, L2 or L3"},
					},
				},
			},
		},
	}
	exg.Sign = makeSign(exg)
	exg.FetchMarkets = makeFetchMarkets(exg)
	exg.MapBodyError = mapBodyError
	exg.Self = exg
	err := exg.Init()
	if err != nil {
		return nil, err
	}
	exg.MarketsKey = strings.Join(utils.GetMapVal(exg.Options, banexg.OptAssets, defAssets), ",") // the catalog of the chosen asset classes
	if len(exg.CareMarkets) == 0 {
		exg.CareMarkets = []string{banexg.MarketSpot}
	}
	return exg, nil
}

var (
	_ banexg.OHLCVFetcher        = (*Tushare)(nil)
	_ banexg.TickerFetcher       = (*Tushare)(nil)
	_ banexg.CalendarProvider    = (*Tushare)(nil)
	_ banexg.CorpActionFetcher   = (*Tushare)(nil)
	_ banexg.AdjFactorFetcher    = (*Tushare)(nil)
	_ banexg.FundamentalsFetcher = (*Tushare)(nil)
	_ banexg.ConstituentFetcher  = (*Tushare)(nil)
)

var (
	_ banexg.Venue = (*Tushare)(nil)
)

var _ banexg.DataSource = (*Tushare)(nil)
