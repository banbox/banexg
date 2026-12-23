package banexg

import (
	"math"
	"sort"
	"strconv"
	"sync"

	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

type OrderBook struct {
	Symbol    string `json:"symbol"`
	TimeStamp int64  `json:"timestamp"`
	// LocalStamp reports that TimeStamp is the SDK's receive time on the host clock because the venue's answer
	// carries no timestamp; otherwise TimeStamp is the venue's own clock reading.
	LocalStamp bool                `json:"local_stamp,omitempty"`
	Asks       *OdBookSide         `json:"asks"`
	Bids       *OdBookSide         `json:"bids"`
	Nonce      int64               `json:"nonce"` // latest update id
	Limit      int                 `json:"limit"`
	Cache      []map[string]string // only binance buffers diff events here until the snapshot arrives
}

/*
OdBookSide
One side of the order book. Lock guards Price/Size: the pushed book is the one object the background goroutine keeps
updating, so writers go through Update/Set/SetSide/SetQuote (they lock) and readers through Level/AvgPrice/SumVolTo
or while holding Lock.
订单簿一侧。Lock保护Price/Size：推送给调用方的是后台协程持续更新的同一个对象，写入走Update/Set/SetSide/SetQuote（带锁），
读取走Level/AvgPrice/SumVolTo或先持有Lock。
*/
type OdBookSide struct {
	IsBuy bool      `json:"is_buy"`
	Price []float64 `json:"price"` // bid: desc   ask: asc
	Size  []float64 `json:"size"`  // 0 with a price: quantity unknown (best bid/ask quote, see OrderBook.SetQuote)
	Depth int       `json:"depth"`
	Lock  sync.Mutex
}

func (b *OrderBook) SetSide(text string, isBuy, replace bool) {
	var arr = make([][2]string, 0)
	err := utils.UnmarshalString(text, &arr, utils.JsonNumDefault)
	if err != nil {
		log.Error("unmarshal od book side fail", zap.Error(err))
		return
	}
	side := b.Asks
	if isBuy {
		side = b.Bids
	}
	if replace {
		var prices = make([]float64, len(arr))
		var sizes = make([]float64, len(arr))
		for i, row := range arr {
			prices[i], _ = strconv.ParseFloat(row[0], 64)
			sizes[i], _ = strconv.ParseFloat(row[1], 64)
		}
		side.Lock.Lock()
		side.Price = prices
		side.Size = sizes
		side.Lock.Unlock()
	} else {
		var valArr = make([][2]float64, len(arr))
		for i, row := range arr {
			val1, _ := strconv.ParseFloat(row[0], 64)
			val2, _ := strconv.ParseFloat(row[1], 64)
			valArr[i][0] = val1
			valArr[i][1] = val2
		}
		side.Update(valArr)
	}
}

// NewOrderBook builds a book from raw [price, size] rows; each side keeps room for at least depth levels.
func NewOrderBook(symbol string, ts, nonce int64, asks, bids [][2]float64, depth, limit int) *OrderBook {
	return &OrderBook{
		Symbol: symbol, TimeStamp: ts, Nonce: nonce, Limit: limit,
		Asks: NewOdBookSide(false, max(len(asks), depth), asks),
		Bids: NewOdBookSide(true, max(len(bids), depth), bids),
	}
}

// Trim keeps the best limit levels of each side, for venues that only serve fixed depth sizes. limit <= 0 keeps all.
func (o *OrderBook) Trim(limit int) {
	if o == nil || limit <= 0 {
		return
	}
	o.Limit = limit
	for _, side := range []*OdBookSide{o.Asks, o.Bids} {
		side.Lock.Lock()
		if len(side.Price) > limit {
			side.Price, side.Size = side.Price[:limit], side.Size[:limit]
		}
		side.Lock.Unlock()
	}
}

func NewOdBookSide(isBuy bool, depth int, deltas [][2]float64) *OdBookSide {
	obs := &OdBookSide{
		IsBuy: isBuy,
		Depth: depth,
		Price: make([]float64, 0, len(deltas)),
		Size:  make([]float64, 0, len(deltas)),
	}
	obs.Update(deltas)
	return obs
}

func (obs *OdBookSide) Update(deltas [][2]float64) {
	obs.Lock.Lock()
	obs.apply(deltas)
	obs.Lock.Unlock()
}

// apply is Update for a caller that holds Lock.
func (obs *OdBookSide) apply(deltas [][2]float64) {
	for _, delta := range deltas {
		obs.Set(delta[0], delta[1])
	}
	for len(obs.Price) > obs.Depth {
		obs.Size = obs.Size[:obs.Depth]
		obs.Price = obs.Price[:obs.Depth]
	}
}

// Apply applies level deltas to both sides and moves the stamp in one step, so a Snapshot never sees half of an
// update. A ts or nonce <= 0 keeps the current value. The writer of a pushed book must use Apply (or Update/SetQuote),
// never assign TimeStamp/Nonce directly.
func (b *OrderBook) Apply(asks, bids [][2]float64, ts, nonce int64) {
	b.Asks.Lock.Lock()
	b.Bids.Lock.Lock()
	b.Asks.apply(asks)
	b.Bids.apply(bids)
	if ts > 0 {
		b.TimeStamp = ts
	}
	if nonce > 0 {
		b.Nonce = nonce
	}
	b.Bids.Lock.Unlock()
	b.Asks.Lock.Unlock()
}

// BookSnapshot is a consistent copy of the top levels of an order book with its timestamp and update id.
type BookSnapshot struct {
	TimeStamp, Nonce int64
	Asks, Bids       [][2]float64 // [price, size], best first
}

// Snapshot returns the top n levels of each side (n <= 0: all) together with TimeStamp and Nonce, read under the
// side locks. It is the way to read the timestamp and update id of a pushed book, which keeps being updated.
func (b *OrderBook) Snapshot(n int) BookSnapshot {
	b.Asks.Lock.Lock()
	b.Bids.Lock.Lock()
	defer b.Asks.Lock.Unlock()
	defer b.Bids.Lock.Unlock()
	return BookSnapshot{TimeStamp: b.TimeStamp, Nonce: b.Nonce, Asks: b.Asks.top(n), Bids: b.Bids.top(n)}
}

func (obs *OdBookSide) top(n int) [][2]float64 {
	if n <= 0 || n > len(obs.Price) {
		n = len(obs.Price)
	}
	rows := make([][2]float64, n)
	for i := range rows {
		rows[i] = [2]float64{obs.Price[i], obs.Size[i]}
	}
	return rows
}

func (obs *OdBookSide) Set(price, size float64) {
	oldLen := len(obs.Price)
	prices := obs.Price
	var index int
	if obs.IsBuy {
		// desc order
		index = sort.Search(oldLen, func(i int) bool {
			return prices[i] <= price
		})
	} else {
		// asc order
		index = sort.Search(oldLen, func(i int) bool {
			return prices[i] >= price
		})
	}
	if size > 0 {
		if index < oldLen && prices[index] == price {
			obs.Size[index] = size
		} else {
			obs.Price = append(prices, 0)
			copy(obs.Price[index+1:], prices[index:])
			obs.Price[index] = price

			obs.Size = append(obs.Size, 0)
			copy(obs.Size[index+1:], obs.Size[index:])
			obs.Size[index] = size
		}
	} else if index < oldLen && prices[index] == price {
		obs.Price = append(prices[:index], prices[index+1:]...)
		obs.Size = append(obs.Size[:index], obs.Size[index+1:]...)
	}
}

/*
SumVolTo return (total volume to price, filled rate)
Levels of unknown size (Size 0, see SetQuote) add no volume and stop the accumulation: the filled rate then only
covers the levels before them.
*/
func (obs *OdBookSide) SumVolTo(price float64) (float64, float64) {
	dirt := float64(1)
	if obs.IsBuy {
		dirt = float64(-1)
	}
	obs.Lock.Lock()
	defer obs.Lock.Unlock()
	if len(obs.Price) == 0 {
		return 0, 1
	}
	volSum := float64(0)
	firstPrice := obs.Price[0]
	lastPrice := firstPrice
	for i, p := range obs.Price {
		if (p-price)*dirt >= 0 {
			return volSum, 1
		}
		if obs.Size[i] <= 0 {
			break
		}
		lastPrice = p
		volSum += obs.Size[i]
	}
	return volSum, math.Abs(lastPrice-firstPrice) / math.Abs(price-firstPrice)
}

/*
Level
return price&size for given level (i is started from 0)
*/
func (obs *OdBookSide) Level(i int) (float64, float64) {
	var price, amount = float64(0), float64(0)
	obs.Lock.Lock()
	if len(obs.Price) > i {
		price = obs.Price[i]
	}
	if len(obs.Size) > i {
		amount = obs.Size[i]
	}
	obs.Lock.Unlock()
	return price, amount
}

/*
AvgPrice
return average price, filled rate, change rate of first & last
Levels of unknown size (Size 0, see SetQuote) are skipped; a side without any known size returns 0, 0, 0.
*/
func (obs *OdBookSide) AvgPrice(volume float64) (float64, float64, float64) {
	obs.Lock.Lock()
	defer obs.Lock.Unlock()
	volSum, price0, lastPrice, cost := float64(0), float64(0), float64(0), float64(0)
	for i, price := range obs.Price {
		size := obs.Size[i]
		if size <= 0 {
			continue
		}
		if volSum == 0 {
			price0 = price
		}
		volSum += size
		lastPrice = price
		cost += size * price
		if volSum >= volume {
			break
		}
	}
	if volSum == 0 {
		return 0, 0, 0
	}
	if volSum < volume {
		lastPrice = price0 + (lastPrice-price0)*volume/volSum
		chgRate := math.Abs(lastPrice-price0) / price0
		return price0*0.3 + lastPrice*0.7, volSum / volume, chgRate
	}
	chgRate := math.Abs(lastPrice-price0) / price0
	return cost / volSum, 1, chgRate
}

func (b *OrderBook) AvgPrice(side string, depth float64) (float64, float64, float64) {
	book := b.Asks
	if side == OdSideBuy {
		book = b.Bids
	}
	return book.AvgPrice(depth)
}

/*
SumVolTo
get sum volume between current price and target price
second return val is rate filled
*/
func (b *OrderBook) SumVolTo(side string, price float64) (float64, float64) {
	book := b.Asks
	if side == OdSideBuy {
		book = b.Bids
	}
	return book.SumVolTo(price)
}

// NewQuoteBook returns a one level book of a best bid/ask quote, see SetQuote.
func NewQuoteBook(symbol string, bid, bidSize, ask, askSize float64, ts int64) *OrderBook {
	b := &OrderBook{Symbol: symbol, Limit: 1,
		Bids: &OdBookSide{IsBuy: true, Depth: 1, Price: make([]float64, 0, 1), Size: make([]float64, 0, 1)},
		Asks: &OdBookSide{Depth: 1, Price: make([]float64, 0, 1), Size: make([]float64, 0, 1)}}
	b.SetQuote(bid, bidSize, ask, askSize, ts)
	return b
}

/*
SetQuote replaces the book by the best bid and ask without allocating. A price <= 0 leaves that side empty.
A size <= 0 means the quantity is unknown (FX/CFD quotes carry none): the level stays with Size 0, which
AvgPrice/SumVolTo do not count as volume and Level returns as (price, 0). NewOdBookSide/Set/Update drop size 0
levels, so use SetQuote for such quotes. Safe against concurrent readers of the locked methods.
*/
func (b *OrderBook) SetQuote(bid, bidSize, ask, askSize float64, ts int64) {
	b.Asks.Lock.Lock()
	b.Bids.Lock.Lock()
	b.TimeStamp, b.Nonce = ts, ts
	b.Bids.setTop(bid, bidSize)
	b.Asks.setTop(ask, askSize)
	b.Bids.Lock.Unlock()
	b.Asks.Lock.Unlock()
}

func (obs *OdBookSide) setTop(price, size float64) {
	obs.Price, obs.Size = obs.Price[:0], obs.Size[:0]
	if price > 0 {
		obs.Price, obs.Size = append(obs.Price, price), append(obs.Size, max(size, 0))
	}
}

// QuoteBook updates the book of symbol in e.OrderBooks by a best bid/ask quote (see OrderBook.SetQuote) and
// returns it: the same object for every push of the symbol, as the order book convention requires.
func (e *Exchange) QuoteBook(symbol string, bid, bidSize, ask, askSize float64, ts int64) *OrderBook {
	e.OdBookLock.Lock()
	book := e.OrderBooks[symbol]
	if book == nil {
		book = NewQuoteBook(symbol, bid, bidSize, ask, askSize, ts)
		e.OrderBooks[symbol] = book
		e.OdBookLock.Unlock()
		return book
	}
	e.OdBookLock.Unlock()
	book.SetQuote(bid, bidSize, ask, askSize, ts)
	return book
}

func (b *OrderBook) Reset() {
	b.Asks.Lock.Lock()
	b.Bids.Lock.Lock()
	b.Nonce = 0
	b.Bids.Size = nil
	b.Bids.Price = nil
	b.Asks.Size = nil
	b.Asks.Price = nil
	b.Cache = nil
	b.Bids.Lock.Unlock()
	b.Asks.Lock.Unlock()
}

func (b *OrderBook) Update(book *OrderBook) {
	b.Asks.Lock.Lock()
	b.Bids.Lock.Lock()
	b.TimeStamp = book.TimeStamp
	b.Nonce = book.Nonce
	b.Cache = nil
	b.Asks.Price = book.Asks.Price
	b.Asks.Size = book.Asks.Size
	b.Bids.Price = book.Bids.Price
	b.Bids.Size = book.Bids.Size
	b.Bids.Lock.Unlock()
	b.Asks.Lock.Unlock()
}
