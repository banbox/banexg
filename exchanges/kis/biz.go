package kis

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"golang.org/x/text/encoding/korean"
)

const defMasterURL = "https://new.real.download.dws.co.kr/common/master/"

// Fixed width layout of the tail of a master file row: the byte offsets of the group code (2 bytes at 0), base price,
// trading unit and the halt, liquidation trading (halt+1) and administrative issue flags, from the official
// kis_kospi_code_mst.py / kis_kosdaq_code_mst.py.
type masterLayout struct {
	file, board          string
	tail                 int
	basePx, lot, halt, a int
}

var masters = []masterLayout{
	{"kospi_code.mst", boardKOSPI, 227, 41, 50, 60, 62},
	{"kosdaq_code.mst", boardKOSDQ, 221, 36, 45, 55, 57},
}

func (e *Kis) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	e.MapBodyError = mapBodyError
	return nil
}

func makeFetchMarkets(e *Kis) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if seeds := utils.GetMapVal(e.Options, banexg.OptSymbols, []string{}); len(seeds) > 0 {
			for _, sym := range seeds {
				code, board, ok := splitSymbol(sym)
				if !ok {
					return nil, errs.NewMsg(errs.CodeParamInvalid, "kis symbol must end with .KS or .KQ: %s", sym)
				}
				m := buildMarket(code, "", board, "", "ST", 1, 0, "")
				result[m.Symbol] = m
			}
			return result, nil
		}
		base := e.GetHost(HostMaster)
		for _, lay := range masters {
			data, err := e.download(strings.TrimRight(base, "/") + "/" + strings.TrimSuffix(lay.file, ".mst") + ".mst.zip")
			if err != nil {
				return nil, err
			}
			items, err := parseMaster(data, lay)
			if err != nil {
				return nil, err
			}
			for _, m := range items {
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

func (e *Kis) download(url string) ([]byte, *errs.Error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, errs.New(errs.CodeInvalidRequest, err)
	}
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return nil, errs.New(errs.CodeNetFail, err)
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		return nil, errs.NewMsg(errs.CodeNetFail, "download %s: HTTP %d", url, rsp.StatusCode)
	}
	data, err := io.ReadAll(rsp.Body)
	if err != nil {
		return nil, errs.New(errs.CodeNetFail, err)
	}
	return data, nil
}

// parseMaster reads the markets of a zipped KRX master file (EUC-KR text, one fixed width row per issue).
func parseMaster(data []byte, lay masterLayout) ([]*banexg.Market, *errs.Error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(zr.File) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "%s is not a zip archive: %v", lay.file, err)
	}
	f, err := zr.File[0].Open()
	if err != nil {
		return nil, errs.New(errs.CodeInvalidResponse, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, errs.New(errs.CodeInvalidResponse, err)
	}
	dec := korean.EUCKR.NewDecoder()
	var res []*banexg.Market
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		head := len(line) - lay.tail
		if head < 21 {
			continue
		}
		tail := line[head:]
		code := strings.TrimSpace(string(line[:9]))
		name, _ := dec.Bytes(bytes.TrimSpace(line[21:head]))
		lot := utils.StrToFloat(strings.TrimSpace(string(tail[lay.lot : lay.lot+5])))
		status := ""
		switch {
		case tail[lay.halt] == 'Y':
			status = banexg.StatusSuspended
		case tail[lay.halt+1] == 'Y':
			status = banexg.StatusDelisting
		case tail[lay.a] == 'Y':
			status = banexg.StatusRisk
		}
		isin := strings.TrimSpace(string(line[9:21])) // the standard code of a row is its ISIN (KR... for domestic issues)
		res = append(res, buildMarket(code, isin, lay.board, string(name), string(tail[:2]), lot,
			utils.StrToFloat(strings.TrimSpace(string(tail[lay.basePx:lay.basePx+9]))), status))
	}
	return res, nil
}

// buildMarket builds the market of a KOSPI / KOSDAQ issue. Orders are in shares with a lot of lot shares (1 on
// the KRX today); the price tick depends on the price level (Market.Ticks, applied by PrecPrice).
func buildMarket(code, isin, board, name, group string, lot, basePx float64, status string) *banexg.Market {
	if lot <= 0 {
		lot = 1
	}
	asset := banexg.AssetStock
	if group == "EF" || group == "EN" {
		asset = banexg.AssetETF
	}
	m := &banexg.Market{
		ID: code, Symbol: stdSymbol(code, board), Base: code, Quote: krwCode, Settle: krwCode, BaseID: code,
		QuoteID: krwCode, SettleID: krwCode, Type: banexg.MarketSpot, Asset: asset, Spot: true,
		Active: status != banexg.StatusSuspended, Status: status, FeeSide: "quote",
		Names: banexg.NamesOf(banexg.LangKo, name),
		Info:  banexg.InfoOf(map[string]interface{}{"name": name, "board": board, "group": group, "basePrice": basePx}),
		Precision: &banexg.Precision{
			Price: 1, ModePrice: banexg.PrecModeTickSize, Amount: 1, ModeAmount: banexg.PrecModeTickSize, // shares; the trading unit of the master file is Stock.LotSize
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: lot},
			Market: banexg.LimitRange{},
		},
	}
	banexg.SetMic(m, "XKRX")
	if board == boardKOSDQ { // the KOSDAQ market is the segment XKOS of the Korea Exchange and keeps its calendar
		m.ExgReal, m.Calendar = "XKOS", "XKRX"
	}
	m.Sessions = krxSessions // with the auctions, as in the calendar, not the MIC table's single regular session
	m.Ticks = ticksOf(board, asset == banexg.AssetETF)
	m.Stock = &banexg.StockSpec{LotSize: lot, ISIN: isin}
	m.Rules = &banexg.TradeRules{PriceLimit: banexg.TriYes} // KIS quotes the day's upper and lower limit of every issue (Ticker.UpperLimit/LowerLimit)
	return m
}
