package main

import (
	"sync"
	"time"
)

// Order is a resting order in the book (and the shape the engine matches on).
type Order struct {
	OrderID   string
	Side      string // "buy" or "sell"
	Price     float64
	Quantity  float64
	Timestamp time.Time
}

// Fill is emitted for each maker/taker match. The JSON tags are the contestant
// contract the bot fleet captures for correctness scoring. Fills always execute
// at the resting (maker) order's price — the same rule as the reference engine.
type Fill struct {
	MakerOrderID string  `json:"maker_order_id"`
	TakerOrderID string  `json:"taker_order_id"`
	Price        float64 `json:"price"`
	Quantity     float64 `json:"quantity"`
}

// qtyEps treats a residual quantity at/below this as fully filled (float noise).
const qtyEps = 1e-9

// OrderBook is a single-symbol in-memory FIFO price-time-priority matching
// engine.
type OrderBook struct {
	mu     sync.RWMutex
	bids   []Order          // sorted desc by price, then asc by time (arrival)
	asks   []Order          // sorted asc by price, then asc by time (arrival)
	orders map[string]Order // resting orders, for O(1) cancel lookup
}

// NewOrderBook returns an empty book.
func NewOrderBook() *OrderBook {
	return &OrderBook{orders: make(map[string]Order)}
}

// Submit routes an order to the matching logic and returns the fills it
// generated (never nil). hasPrice is false for market/cancel orders, whose
// price field is null on the wire.
func (ob *OrderBook) Submit(orderType, side, id string, price float64, hasPrice bool, qty float64) []Fill {
	ob.mu.Lock()
	defer ob.mu.Unlock()

	switch orderType {
	case "limit":
		if !hasPrice {
			return []Fill{} // a limit with no price is meaningless; ignore
		}
		return ob.limit(id, side, price, qty)
	case "market":
		return ob.market(id, side, qty)
	case "cancel":
		ob.cancel(id)
		return []Fill{}
	default:
		return []Fill{}
	}
}

// limit crosses the opposing side at FIFO price-time priority, then rests any
// remaining quantity.
func (ob *OrderBook) limit(id, side string, price, qty float64) []Fill {
	fills := []Fill{}
	remaining := qty

	if side == "buy" {
		// Cross asks while the best ask is at or below our limit price.
		for remaining > qtyEps && len(ob.asks) > 0 && ob.asks[0].Price <= price {
			remaining, fills = ob.takeFront(&ob.asks, id, remaining, fills)
		}
		if remaining > qtyEps {
			ob.insertBid(Order{OrderID: id, Side: "buy", Price: price, Quantity: remaining, Timestamp: time.Now()})
		}
	} else {
		// Cross bids while the best bid is at or above our limit price.
		for remaining > qtyEps && len(ob.bids) > 0 && ob.bids[0].Price >= price {
			remaining, fills = ob.takeFront(&ob.bids, id, remaining, fills)
		}
		if remaining > qtyEps {
			ob.insertAsk(Order{OrderID: id, Side: "sell", Price: price, Quantity: remaining, Timestamp: time.Now()})
		}
	}
	return fills
}

// market matches against the best available price until filled or the book is
// exhausted. Market orders never rest; unfilled quantity is discarded.
func (ob *OrderBook) market(id, side string, qty float64) []Fill {
	fills := []Fill{}
	remaining := qty

	if side == "buy" {
		for remaining > qtyEps && len(ob.asks) > 0 {
			remaining, fills = ob.takeFront(&ob.asks, id, remaining, fills)
		}
	} else {
		for remaining > qtyEps && len(ob.bids) > 0 {
			remaining, fills = ob.takeFront(&ob.bids, id, remaining, fills)
		}
	}
	return fills
}

// takeFront matches `remaining` against the front (best) resting order of the
// given side, emits the fill at the maker's price, and shrinks or pops the maker.
func (ob *OrderBook) takeFront(level *[]Order, takerID string, remaining float64, fills []Fill) (float64, []Fill) {
	maker := &(*level)[0]
	f := min(remaining, maker.Quantity)

	fills = append(fills, Fill{
		MakerOrderID: maker.OrderID,
		TakerOrderID: takerID,
		Price:        maker.Price,
		Quantity:     f,
	})

	maker.Quantity -= f
	remaining -= f

	if maker.Quantity <= qtyEps {
		delete(ob.orders, maker.OrderID)
		*level = (*level)[1:]
	} else {
		ob.orders[maker.OrderID] = *maker // keep the cancel-lookup copy in sync
	}
	return remaining, fills
}

// cancel removes a resting order by ID in O(1) lookup. Unknown or already-filled
// IDs are a no-op.
func (ob *OrderBook) cancel(id string) {
	o, ok := ob.orders[id]
	if !ok {
		return
	}
	delete(ob.orders, id)
	if o.Side == "buy" {
		ob.bids = removeByID(ob.bids, id)
	} else {
		ob.asks = removeByID(ob.asks, id)
	}
}

// insertBid keeps bids sorted desc by price; an equal-price order is placed
// behind existing same-price orders so arrival (time) order is preserved (FIFO).
func (ob *OrderBook) insertBid(o Order) {
	i := 0
	for i < len(ob.bids) && ob.bids[i].Price >= o.Price {
		i++
	}
	ob.bids = insertAt(ob.bids, i, o)
	ob.orders[o.OrderID] = o
}

// insertAsk keeps asks sorted asc by price; equal-price orders preserve arrival
// order.
func (ob *OrderBook) insertAsk(o Order) {
	i := 0
	for i < len(ob.asks) && ob.asks[i].Price <= o.Price {
		i++
	}
	ob.asks = insertAt(ob.asks, i, o)
	ob.orders[o.OrderID] = o
}

func insertAt(s []Order, i int, o Order) []Order {
	s = append(s, Order{})
	copy(s[i+1:], s[i:])
	s[i] = o
	return s
}

func removeByID(s []Order, id string) []Order {
	for i := range s {
		if s[i].OrderID == id {
			return append(s[:i], s[i+1:]...)
		}
	}
	return s
}
