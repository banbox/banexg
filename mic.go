package banexg

import (
	"strings"
	"time"

	"github.com/banbox/banexg/utils"
)

// MicInfo describes an exchange known by its ISO 10383 MIC: the symbol suffix of this library (AAPL.US, 0700.HK) and
// the IANA zone of its trading hours. One suffix can cover several MICs (US: XNYS, XNAS, ARCX ...).
// Sessions is the regular session only (Market.Sessions: minutes from 00:00 in TimeZone, the lunch break splits it,
// the closing auction is part of it); pre-market, after-hours and overnight trading are not. Nil when not verified.
type MicInfo struct {
	MIC      string
	Suffix   string
	TimeZone string
	Sessions []SessionSpec
	loc      *time.Location
}

// Every MIC was checked against the ISO 10383 register (status ACTIVE, country and city) and the zone against the IANA zone.tab of its
// country. Only exchanges used by the adapters are listed.
var micList = []struct{ MIC, Suffix, TimeZone string }{
	{"XNAS", "US", "America/New_York"}, {"XNYS", "US", "America/New_York"}, {"ARCX", "US", "America/New_York"},
	{"XASE", "US", "America/New_York"}, {"BATS", "US", "America/New_York"}, {"OTCM", "US", "America/New_York"},
	{"XTSE", "CA", "America/Toronto"}, {"XTSX", "CV", "America/Toronto"}, {"NEOE", "NE", "America/Toronto"},
	{"XMEX", "MX", "America/Mexico_City"}, {"BVMF", "SA", "America/Sao_Paulo"},
	{"XBUE", "AR", "America/Argentina/Buenos_Aires"}, {"XLON", "GB", "Europe/London"},
	{"XETR", "DE", "Europe/Berlin"}, {"XFRA", "FF", "Europe/Berlin"}, {"XPAR", "FR", "Europe/Paris"},
	{"XAMS", "NL", "Europe/Amsterdam"}, {"XBRU", "BR", "Europe/Brussels"}, {"XLIS", "PT", "Europe/Lisbon"},
	{"XMAD", "ES", "Europe/Madrid"}, {"XMIL", "IT", "Europe/Rome"}, {"XSWX", "CH", "Europe/Zurich"},
	{"XSTO", "SE", "Europe/Stockholm"}, {"XHEL", "FI", "Europe/Helsinki"}, {"XCSE", "DK", "Europe/Copenhagen"},
	{"XOSL", "NO", "Europe/Oslo"}, {"XWBO", "AT", "Europe/Vienna"}, {"XWAR", "PL", "Europe/Warsaw"},
	{"XPRA", "CZ", "Europe/Prague"}, {"XLUX", "LU", "Europe/Luxembourg"}, {"XDUB", "IE", "Europe/Dublin"},
	{"XTAE", "IL", "Asia/Jerusalem"}, {"XJSE", "ZA", "Africa/Johannesburg"},
	{"XHKG", "HK", "Asia/Hong_Kong"}, {"XSHG", "SH", "Asia/Shanghai"}, {"XSHE", "SZ", "Asia/Shanghai"},
	{"BJSE", "BJ", "Asia/Shanghai"},
	{"XTKS", "JP", "Asia/Tokyo"}, {"XKRX", "KS", "Asia/Seoul"}, {"XKOS", "KQ", "Asia/Seoul"},
	{"XTAI", "TW", "Asia/Taipei"}, {"ROCO", "TWO", "Asia/Taipei"}, {"XSES", "SG", "Asia/Singapore"},
	{"XKLS", "MY", "Asia/Kuala_Lumpur"}, {"XBKK", "TH", "Asia/Bangkok"}, {"XIDX", "ID", "Asia/Jakarta"},
	{"XNSE", "NS", "Asia/Kolkata"}, {"XBOM", "BO", "Asia/Kolkata"},
	{"XASX", "AU", "Australia/Sydney"}, {"XNZE", "NZ", "Pacific/Auckland"},
}

var (
	micByCode   = make(map[string]*MicInfo, len(micList))
	micBySuffix = make(map[string][]*MicInfo)
)

func hm(h, m int) int { return h*60 + m }

// regular is the SessionRegular specs of [start, end) minute pairs.
func regular(r ...[2]int) []SessionSpec {
	res := make([]SessionSpec, len(r))
	for i, p := range r {
		res[i] = SessionSpec{Kind: SessionRegular, Start: p[0], End: p[1]}
	}
	return res
}

// Regular sessions, from the exchange sites: Nasdaq/NYSE (09:30-16:00), HKEX securities market (09:30-12:00 and
// 13:00-16:00; the closing auction runs on after 16:00), SSE/SZSE/BSE (09:30-11:30 and 13:00-15:00, the last three
// minutes are the closing call auction), SGX (09:00-12:00 and 13:00-17:00), KRX (09:00-15:30: continuous trading until
// 15:20, then the closing auction), NSE/BSE India (09:15-15:30). Not verified (empty): OTCM and every other exchange.
var micDays = []struct {
	sess []SessionSpec
	mics string
}{
	{regular([2]int{USOpenMin, USCloseMin}), "XNAS XNYS ARCX XASE BATS"},
	{regular([2]int{hm(9, 30), hm(12, 0)}, [2]int{hm(13, 0), hm(16, 0)}), "XHKG"},
	{regular([2]int{hm(9, 30), hm(11, 30)}, [2]int{hm(13, 0), hm(15, 0)}), "XSHG XSHE BJSE"},
	{regular([2]int{hm(9, 0), hm(12, 0)}, [2]int{hm(13, 0), hm(17, 0)}), "XSES"},
	{regular([2]int{hm(9, 0), hm(15, 30)}), "XKRX XKOS"},
	{regular([2]int{hm(9, 15), hm(15, 30)}), "XNSE XBOM"},
}

func init() {
	for _, r := range micList {
		m := &MicInfo{MIC: r.MIC, Suffix: r.Suffix, TimeZone: r.TimeZone}
		m.loc, _ = time.LoadLocation(r.TimeZone)
		micByCode[m.MIC] = m
		micBySuffix[m.Suffix] = append(micBySuffix[m.Suffix], m)
	}
	for _, g := range micDays {
		for _, mic := range strings.Fields(g.mics) {
			micByCode[mic].Sessions = g.sess
		}
	}
}

// Loc returns the time zone of the exchange (UTC if the zone data is missing).
func (m *MicInfo) Loc() *time.Location {
	if m.loc == nil {
		return time.UTC
	}
	return m.loc
}

// SetMic fills ExgReal, and TimeZone and Sessions (regular session) when the MIC is in the table. It returns the
// table entry, nil for an unknown MIC.
func SetMic(m *Market, mic string) *MicInfo {
	m.ExgReal = mic
	info := MicOf(mic)
	if info != nil {
		m.TimeZone, m.Sessions = info.TimeZone, info.Sessions
	}
	return info
}

// MicOf returns the exchange of a MIC, nil when it is not listed.
func MicOf(mic string) *MicInfo { return micByCode[mic] }

// MicsOfSuffix returns the exchanges sharing a symbol suffix (case sensitive); nil when unknown.
func MicsOfSuffix(suffix string) []*MicInfo { return micBySuffix[suffix] }

// StdHKCode is the code of a Hong Kong stock in standard symbols: 4 digits (00700 -> 0700), 5 significant ones kept.
func StdHKCode(code string) string { return utils.PadZero(strings.TrimLeft(code, "0"), 4) }

// ExchangeMIC returns the ISO 10383 MIC of an exchange named by its MIC or by a code adapters use for it (SHFE ->
// XSGE, CME -> XCME): the single spelling callers should key exchanges by. A code that is not known but has the
// form of a MIC (four upper-case letters or digits) is returned as it is; anything else gives "".
func ExchangeMIC(code string) string {
	if code == "" {
		return ""
	}
	if _, ok := micByCode[code]; ok {
		return code
	}
	if x := FutureExchangeOf(code); x.MIC != "" {
		return x.MIC
	}
	if len(code) != 4 {
		return ""
	}
	for _, c := range code {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return code
}

// ListingMIC is the ISO 10383 MIC of the exchange the instrument is listed on: Market.ExgReal normalised by
// ExchangeMIC. "" when it has no listing exchange (OTC forex and CFDs, crypto, vendor-calculated indexes).
func (m *Market) ListingMIC() string { return ExchangeMIC(m.ExgReal) }

// CalendarMIC is the MIC of the exchange whose holiday calendar the instrument follows: Market.Calendar when the
// adapter set it, else the listing exchange. "" = unknown.
func (m *Market) CalendarMIC() string {
	if m.Calendar != "" {
		return m.Calendar
	}
	return m.ListingMIC()
}
