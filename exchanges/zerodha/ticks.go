package zerodha

import (
	"encoding/binary"
	"fmt"
)

// Packet lengths of the binary market data frames. A frame is [int16 packet count] followed by, per packet,
// [int16 length][packet]; all integers are big endian. Frames of 1 byte are heartbeats.
const (
	lenLTP        = 8
	lenIndexQuote = 28
	lenIndexFull  = 32
	lenQuote      = 44
	lenFull       = 184
	depthPos      = 64 // 5 bid entries, then 5 ask entries, 12 bytes each: quantity, price (int32), orders (int16), 2 padding
	depthSize     = 12
)

// Segment of an instrument token (its low byte).
const (
	segNseCD  = 3  // currency derivatives: prices carry 7 decimals
	segBseCD  = 6  // 4 decimals
	segIndice = 9  // indices are not tradable
	segNco    = 12 // NSE commodity: 4 decimals
)

type level struct {
	Price  float64
	Qty    uint32
	Orders uint16
}

// tick is one decoded packet. Fields a mode does not carry stay zero.
type tick struct {
	Token                  uint32
	Mode                   string // ltp, quote, full
	Tradable               bool
	LastPrice              float64
	LastQty, Volume        uint32
	BuyQty, SellQty        uint32
	AvgPrice               float64
	Open, High, Low, Close float64
	LastTradeTime, Time    int64 // unix ms, 0 when absent
	OI, OIHigh, OILow      uint32
	Bids, Asks             [5]level // full mode only
}

// priceDivisor converts the integer prices of a segment to rupees: they are paise (2 decimals), except currency and
// NSE commodity segments.
func priceDivisor(token uint32) float64 {
	switch token & 0xff {
	case segNseCD:
		return 1e7
	case segBseCD, segNco:
		return 1e4
	}
	return 100
}

// splitPackets splits a frame into its packets; a heartbeat yields none. Truncated frames are an error (the SDKs
// slice past the end instead).
func splitPackets(raw []byte) ([][]byte, error) {
	if len(raw) < 2 {
		return nil, nil
	}
	n, pos := int(binary.BigEndian.Uint16(raw)), 2
	pkts := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		if pos+2 > len(raw) {
			return pkts, fmt.Errorf("truncated frame: packet %d of %d has no length", i+1, n)
		}
		size := int(binary.BigEndian.Uint16(raw[pos:]))
		if pos+2+size > len(raw) {
			return pkts, fmt.Errorf("truncated frame: packet %d of %d needs %d bytes, %d left", i+1, n, size, len(raw)-pos-2)
		}
		pkts = append(pkts, raw[pos+2:pos+2+size])
		pos += 2 + size
	}
	return pkts, nil
}

// parseFrame decodes every packet of a frame; packets of unknown length are skipped and reported in the error.
func parseFrame(raw []byte) ([]*tick, error) {
	pkts, err := splitPackets(raw)
	ticks := make([]*tick, 0, len(pkts))
	for _, p := range pkts {
		t, perr := parsePacket(p)
		if perr != nil {
			if err == nil {
				err = perr
			}
			continue
		}
		ticks = append(ticks, t)
	}
	return ticks, err
}

// parsePacket decodes one packet: LTP (8 bytes), index quote/full (28/32), quote (44) or full (184 bytes). Prices are
// signed (spreads can be negative), quantities unsigned.
func parsePacket(b []byte) (*tick, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("packet of %d bytes has no instrument token", len(b))
	}
	be := binary.BigEndian
	t := &tick{Token: be.Uint32(b)}
	div := priceDivisor(t.Token)
	px := func(at int) float64 { return float64(int32(be.Uint32(b[at:]))) / div }
	u32 := func(at int) uint32 { return be.Uint32(b[at:]) }
	sec := func(at int) int64 { return int64(be.Uint32(b[at:])) * 1000 }
	t.Tradable = t.Token&0xff != segIndice
	switch len(b) {
	case lenLTP:
		t.Mode, t.LastPrice = "ltp", px(4)
	case lenIndexQuote, lenIndexFull:
		t.Mode, t.LastPrice = "quote", px(4)
		t.High, t.Low, t.Open, t.Close = px(8), px(12), px(16), px(20)
		if len(b) == lenIndexFull {
			t.Mode, t.Time = "full", sec(28)
		}
	case lenQuote, lenFull:
		t.Mode, t.LastPrice, t.LastQty, t.AvgPrice = "quote", px(4), u32(8), px(12)
		t.Volume, t.BuyQty, t.SellQty = u32(16), u32(20), u32(24)
		t.Open, t.High, t.Low, t.Close = px(28), px(32), px(36), px(40)
		if len(b) == lenFull {
			t.Mode, t.LastTradeTime, t.OI, t.OIHigh, t.OILow, t.Time = "full", sec(44), u32(48), u32(52), u32(56), sec(60)
			for i := 0; i < 5; i++ {
				bid, ask := depthPos+i*depthSize, depthPos+(5+i)*depthSize
				t.Bids[i] = level{Price: px(bid + 4), Qty: u32(bid), Orders: be.Uint16(b[bid+8:])}
				t.Asks[i] = level{Price: px(ask + 4), Qty: u32(ask), Orders: be.Uint16(b[ask+8:])}
			}
		}
	default:
		return nil, fmt.Errorf("unexpected packet length %d for token %d", len(b), t.Token)
	}
	return t, nil
}
