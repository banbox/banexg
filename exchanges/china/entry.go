package china

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func New(Options map[string]interface{}) (*China, *errs.Error) {
	exg := &China{
		Exchange: &banexg.Exchange{
			ExgInfo: &banexg.ExgInfo{
				ID:        "china",
				Name:      "China",
				Countries: []string{"CN"},
				FixedLvg:  true,
			},
			RateLimit: 50,
			Options:   Options,
			Hosts:     &banexg.ExgHosts{},
			Fees: &banexg.ExgFee{
				Linear: &banexg.TradeFee{
					FeeSide:    "quote",
					TierBased:  false,
					Percentage: true,
					Taker:      0.0002,
					Maker:      0.0002,
				},
			},
			Spec: banexg.VenueSpec{Params: map[string][]banexg.ParamDoc{
				"CalculateFee": {{Key: banexg.ParamOffset, Doc: "close_today charges the close-today rate"}},
				"LoadMarkets":  {{Key: banexg.ParamSymbols, Doc: "contracts to load: there is no listing, only the product rules"}},
			}},
		},
	}
	exg.Self = exg
	err := exg.Init()
	if err != nil {
		return nil, err
	}
	exg.CalcFee = makeCalcFee(exg)
	return exg, nil
}

var (
	_ banexg.Venue                    = (*China)(nil)
	_ banexg.SymbolScopedMarketLoader = (*China)(nil)
)

var _ banexg.LeverageBrackets = (*China)(nil)
