package dydx

import (
	"encoding/json"
	"slices"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const defBookDepth = 100

// wsLevel is one book row of the Indexer: [price, size] or [price, size, offset] in updates, {price, size, offset?} in
// the snapshot. The offset (when present) orders updates of one price level.
type wsLevel struct {
	price, size float64
	offset      int64
	hasOffset   bool
}

func (l *wsLevel) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		var a []utils.Num
		if err := json.Unmarshal(b, &a); err != nil {
			return err
		}
		if len(a) < 2 {
			return errBadLevel
		}
		l.price, l.size = float64(a[0]), float64(a[1])
		if len(a) > 2 {
			l.offset, l.hasOffset = int64(a[2]), true
		}
		return nil
	}
	var o struct {
		Price  utils.Num  `json:"price"`
		Size   utils.Num  `json:"size"`
		Offset *utils.Num `json:"offset"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	l.price, l.size = float64(o.Price), float64(o.Size)
	if o.Offset != nil {
		l.offset, l.hasOffset = int64(*o.Offset), true
	}
	return nil
}

var errBadLevel = &json.UnmarshalTypeError{Value: "book level"}

type bookUpdate struct {
	Bids []wsLevel `json:"bids"`
	Asks []wsLevel `json:"asks"`
}

// bookState is the local book of one market: full holds every level the Indexer sent, pub is the trimmed book handed out.
type bookState struct {
	lock    sync.Mutex
	full    *banexg.OrderBook
	pub     *banexg.OrderBook
	offsets [2]map[float64]int64 // per side (0 bids, 1 asks) and price: offset of the last applied update
	lastMsg int64
	ready   bool
	crossed int
}

func (e *Dydx) bookOf(id string) *bookState {
	if v, ok := e.books.Load(id); ok {
		return v.(*bookState)
	}
	v, _ := e.books.LoadOrStore(id, &bookState{})
	return v.(*bookState)
}

func newFullBook(symbol string) *banexg.OrderBook {
	return &banexg.OrderBook{Symbol: symbol, Bids: banexg.NewOdBookSide(true, bookKeepDepth, nil), Asks: banexg.NewOdBookSide(false, bookKeepDepth, nil)}
}

// reset replaces the local book by a snapshot.
func (b *bookState) reset(symbol string, msgID int64) {
	b.full = newFullBook(symbol)
	b.offsets = [2]map[float64]int64{{}, {}}
	b.lastMsg, b.ready, b.crossed = msgID, true, 0
}

// apply merges rows of one side. Rows whose offset is older than the applied one of their level are skipped. After a
// row that sets a level, levels of the other side it crosses are dropped: the Indexer book can be crossed for a moment
// and the newest update is the more recent information.
func (b *bookState) apply(isBuy bool, rows []wsLevel) {
	side, opp, offs := b.full.Asks, b.full.Bids, b.offsets[1]
	if isBuy {
		side, opp, offs = b.full.Bids, b.full.Asks, b.offsets[0]
	}
	for _, r := range rows {
		if r.hasOffset {
			if old, ok := offs[r.price]; ok && old > r.offset {
				continue
			}
			offs[r.price] = r.offset
		}
		side.Lock.Lock()
		side.Set(r.price, r.size)
		side.Lock.Unlock()
		if r.size > 0 {
			b.uncross(opp, isBuy, r.price)
		}
	}
}

// uncross removes the best levels of the opposite side that cross the price just set on the other side.
func (b *bookState) uncross(opp *banexg.OdBookSide, setBid bool, price float64) {
	opp.Lock.Lock()
	defer opp.Lock.Unlock()
	n := 0
	for n < len(opp.Price) && (setBid && opp.Price[n] <= price || !setBid && opp.Price[n] >= price) {
		n++
	}
	if n == 0 {
		return
	}
	opp.Price, opp.Size = opp.Price[n:], opp.Size[n:]
	if b.crossed++; b.crossed%crossLogInterval == 1 {
		log.Debug("dydx book crossed, removed stale levels", zap.Int("n", n), zap.Float64("price", price), zap.Int("repairs", b.crossed))
	}
}

// publish copies the best depth levels into the book handed to callers (created on first use).
func (b *bookState) publish(symbol string, depth int, ts int64) *banexg.OrderBook {
	top := func(s *banexg.OdBookSide) *banexg.OdBookSide {
		s.Lock.Lock()
		n := min(depth, len(s.Price))
		out := &banexg.OdBookSide{IsBuy: s.IsBuy, Depth: depth, Price: slices.Clone(s.Price[:n]), Size: slices.Clone(s.Size[:n])}
		s.Lock.Unlock()
		return out
	}
	snap := &banexg.OrderBook{Symbol: symbol, TimeStamp: ts, Nonce: b.lastMsg, Limit: depth, Bids: top(b.full.Bids), Asks: top(b.full.Asks),
		LocalStamp: true} // the indexer sends no book time
	if b.pub == nil {
		snap.Bids.Depth, snap.Asks.Depth = depth, depth
		b.pub = snap
	} else {
		b.pub.Update(snap)
	}
	return b.pub
}

func (e *Dydx) handleWsBook(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	m := e.MarketByID(msg.ID, "")
	if m == nil {
		return nil
	}
	st := e.bookOf(msg.ID)
	st.lock.Lock()
	defer st.lock.Unlock()
	if msg.Type == "subscribed" {
		var snap bookUpdate
		if err := utils.UnmarshalTo(msg.Contents, &snap); err != nil {
			return err
		}
		st.reset(m.Symbol, msg.MessageID)
		st.apply(true, snap.Bids)
		st.apply(false, snap.Asks)
	} else {
		if !st.ready || msg.MessageID <= st.lastMsg {
			return nil // before the snapshot, or a stale/duplicated message
		}
		st.lastMsg = msg.MessageID
		err := eachContent(msg.Contents, func(raw json.RawMessage) *errs.Error {
			var upd bookUpdate
			if err := utils.UnmarshalTo(raw, &upd); err != nil {
				return err
			}
			st.apply(true, upd.Bids)
			st.apply(false, upd.Asks)
			return nil
		})
		if err != nil {
			return err
		}
	}
	limits, lock := client.LockOdBookLimits()
	depth := limits[msg.ID]
	lock.Unlock()
	if depth <= 0 {
		depth = defBookDepth
	}
	ob := st.publish(m.Symbol, depth, e.MilliSeconds())
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), ob, true)
	return nil
}
