package kis

import (
	"encoding/json"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// Kis is the Korea Investment & Securities Open API adapter (KOSPI / KOSDAQ stocks and ETFs).
type Kis struct {
	*banexg.Exchange

	tokens   utils.Cache[tokenInfo] // account -> access token
	approval utils.Cache[string]    // account -> websocket approval key

	wsLock   sync.Mutex
	wsKeys   map[string]wsCipher // TR id -> AES key of encrypted pushes
	orgNos   sync.Map            // order number -> KRX_FWDG_ORD_ORGNO needed to revise / cancel it
	fills    map[string]float64  // order number -> cumulative filled quantity seen on the notice stream
	fillLock sync.Mutex
}

type tokenInfo struct {
	token  string
	expire int64 // unix ms
}

type wsCipher struct{ key, iv string }

// envelope is the common body of KIS REST responses. Gateway failures carry error_code/error_description instead.
type envelope struct {
	RtCd      string          `json:"rt_cd"`
	MsgCd     string          `json:"msg_cd"`
	Msg1      string          `json:"msg1"`
	ErrCode   string          `json:"error_code"`
	ErrDesc   string          `json:"error_description"`
	Output    json.RawMessage `json:"output"`
	Output1   json.RawMessage `json:"output1"`
	Output2   json.RawMessage `json:"output2"`
	CtxFK100  string          `json:"ctx_area_fk100"`
	CtxNK100  string          `json:"ctx_area_nk100"`
	CtxFK     string          `json:"ctx_area_fk"`
	CtxNK     string          `json:"ctx_area_nk"`
	AccessTok string          `json:"access_token"`
	ExpiresIn utils.Num       `json:"expires_in"`
	Approval  string          `json:"approval_key"`
}

type priceOut struct {
	Last     utils.Num `json:"stck_prpr"`
	Open     utils.Num `json:"stck_oprc"`
	High     utils.Num `json:"stck_hgpr"`
	Low      utils.Num `json:"stck_lwpr"`
	Upper    utils.Num `json:"stck_mxpr"`
	Lower    utils.Num `json:"stck_llam"`
	BasePx   utils.Num `json:"stck_sdpr"`
	Change   utils.Num `json:"prdy_vrss"`
	Sign     string    `json:"prdy_vrss_sign"`
	Pct      utils.Num `json:"prdy_ctrt"`
	Volume   utils.Num `json:"acml_vol"`
	Amount   utils.Num `json:"acml_tr_pbmn"`
	Vwap     utils.Num `json:"wghn_avrg_stck_prc"`
	TempStop string    `json:"temp_stop_yn"`
}

type dayBar struct {
	Date   string    `json:"stck_bsop_date"`
	Close  utils.Num `json:"stck_clpr"`
	Open   utils.Num `json:"stck_oprc"`
	High   utils.Num `json:"stck_hgpr"`
	Low    utils.Num `json:"stck_lwpr"`
	Volume utils.Num `json:"acml_vol"`
	Amount utils.Num `json:"acml_tr_pbmn"`
}

type minBar struct {
	Date   string    `json:"stck_bsop_date"`
	Hour   string    `json:"stck_cntg_hour"`
	Close  utils.Num `json:"stck_prpr"`
	Open   utils.Num `json:"stck_oprc"`
	High   utils.Num `json:"stck_hgpr"`
	Low    utils.Num `json:"stck_lwpr"`
	Volume utils.Num `json:"cntg_vol"`
	Amount utils.Num `json:"acml_tr_pbmn"`
}

type holidayRow struct {
	Date string `json:"bass_dt"`
	Open string `json:"opnd_yn"`
}

type holding struct {
	Code      string    `json:"pdno"`
	Name      string    `json:"prdt_name"`
	Qty       utils.Num `json:"hldg_qty"`
	AvgPrice  utils.Num `json:"pchs_avg_pric"`
	Price     utils.Num `json:"prpr"`
	EvluAmt   utils.Num `json:"evlu_amt"`
	PnlAmt    utils.Num `json:"evlu_pfls_amt"`
	PnlRate   utils.Num `json:"evlu_pfls_rt"`
	Orderable utils.Num `json:"ord_psbl_qty"`
}

type accountSum struct {
	Cash     utils.Num `json:"dnca_tot_amt"`
	CashD2   utils.Num `json:"prvs_rcdl_excc_amt"`
	StockAmt utils.Num `json:"scts_evlu_amt"`
	TotalAmt utils.Num `json:"tot_evlu_amt"`
}

type orderAck struct {
	OrgNo string `json:"KRX_FWDG_ORD_ORGNO"`
	OdNo  string `json:"ODNO"`
	Time  string `json:"ORD_TMD"`
}

type orderRow struct {
	Date    string    `json:"ord_dt"`
	OrgNo   string    `json:"ord_gno_brno"`
	OdNo    string    `json:"odno"`
	OrgOdNo string    `json:"orgn_odno"`
	Side    string    `json:"sll_buy_dvsn_cd"`
	Code    string    `json:"pdno"`
	Qty     utils.Num `json:"ord_qty"`
	Price   utils.Num `json:"ord_unpr"`
	Time    string    `json:"ord_tmd"`
	Filled  utils.Num `json:"tot_ccld_qty"`
	Avg     utils.Num `json:"avg_prvs"`
	Cancel  string    `json:"cncl_yn"`
	Amount  utils.Num `json:"tot_ccld_amt"`
	Dvsn    string    `json:"ord_dvsn_cd"`
	Remain  utils.Num `json:"rmn_qty"`
	Reject  utils.Num `json:"rjct_qty"`
	Costs   utils.Num `json:"prsm_tlex_smtl"`
	Exg     string    `json:"excg_id_dvsn_cd"`
}
