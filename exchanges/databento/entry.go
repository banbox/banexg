package databento

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func api(method, path string) *banexg.Entry {
	// every endpoint needs the key; the POSTs only read (Safe: not trading requests)
	return &banexg.Entry{Path: path, Host: HostRest, Method: method, Cost: 1, Auth: true, Safe: true}
}

var feedParam = banexg.ParamDoc{Key: banexg.ParamFeed, Doc: "dataset code of this call"}

func New(options map[string]interface{}) (*Databento, *errs.Error) {
	opts := utils.SafeParams(options)
	if _, ok := opts[banexg.OptMarketType]; !ok {
		opts[banexg.OptMarketType] = banexg.MarketLinear
	}
	if _, ok := opts[banexg.OptCareMarkets]; !ok {
		opts[banexg.OptCareMarkets] = []string{banexg.MarketLinear}
	}
	dataset := utils.GetMapVal(opts, banexg.OptFeed, DefDataset)
	products := utils.GetMapVal(opts, banexg.OptProducts, []string(nil))
	for i, p := range products {
		products[i] = strings.ToUpper(strings.TrimSpace(p))
	}
	exg := &Databento{
		defDataset: dataset,
		products:   products,
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "databento",
				Name:      "Databento",
				Countries: []string{"US"},
			},
			// a catalog of other products or datasets must not replace the shared cache of this one
			MarketsKey: dataset + ":" + strings.Join(products, ","),
			// metadata requests are limited to 20 a second, time series requests to 100 a second
			RateLimit: 50,
			Options:   opts,
			Hosts: &banexg.ExgHosts{
				Prod: map[string]string{HostRest: "https://hist.databento.com/" + apiVersion},
				Www:  "https://databento.com",
				Doc:  []string{"https://databento.com/docs/api-reference-historical"},
			},
			Apis: map[string]*banexg.Entry{
				MethodGetRange:     api("POST", "timeseries.get_range"),
				MethodDatasetRange: api("GET", "metadata.get_dataset_range"),
				MethodGetCost:      api("POST", "metadata.get_cost"),
				MethodResolve:      api("POST", "symbology.resolve"),
			},
			TimeFrames: timeFrames,
			Has:        map[string]map[string]int{"": {banexg.ApiFetchOHLCV: banexg.HasOk}},
			CredKeys:   map[string]bool{"ApiKey": true},
			Spec: banexg.VenueSpec{
				Options: []banexg.ParamDoc{
					{Key: banexg.OptProducts, Doc: "product codes (ES, NQ) LoadMarkets loads; required"},
					{Key: banexg.OptFeed, Doc: "default dataset code, " + DefDataset},
				},
				Params: map[string][]banexg.ParamDoc{
					banexg.ApiFetchOHLCV: {feedParam},
					"FetchContracts":     {feedParam},
					"FetchMainContract": {feedParam,
						{Key: ParamRule, Doc: "continuous roll rule: v volume (default), n open interest, c calendar"}},
					"FetchSettlements":  {feedParam},
					"FetchDatasetRange": {feedParam},
					"EstimateCost":      {feedParam},
				},
			},
		},
	}
	exg.Auth = auth
	exg.FetchMarkets = exg.fetchMarkets
	exg.MapApiError = mapApiError
	exg.Self = exg
	if err := exg.Init(); err != nil {
		return nil, err
	}
	return exg, nil
}

var (
	_ banexg.OHLCVFetcher         = (*Databento)(nil)
	_ banexg.ContractChainFetcher = (*Databento)(nil)
	_ banexg.SettlementFetcher    = (*Databento)(nil)
)

var (
	_ banexg.Venue = (*Databento)(nil)
)

var _ banexg.DataSource = (*Databento)(nil)
