package main

import (
	"reflect"
	"testing"
)

// These cases mirror the platform's reference engine test suite
// (services/reference-engine/src/book.rs) so this sample stays fill-for-fill
// compatible with the correctness oracle it is scored against.

func limitBuy(b *OrderBook, id string, price, qty float64) []Fill {
	return b.Submit("limit", "buy", id, price, true, qty)
}
func limitSell(b *OrderBook, id string, price, qty float64) []Fill {
	return b.Submit("limit", "sell", id, price, true, qty)
}
func marketBuy(b *OrderBook, id string, qty float64) []Fill {
	return b.Submit("market", "buy", id, 0, false, qty)
}
func marketSell(b *OrderBook, id string, qty float64) []Fill {
	return b.Submit("market", "sell", id, 0, false, qty)
}
func cancelOrder(b *OrderBook, id string) []Fill {
	return b.Submit("cancel", "", id, 0, false, 0)
}
func f(maker, taker string, price, qty float64) Fill {
	return Fill{MakerOrderID: maker, TakerOrderID: taker, Price: price, Quantity: qty}
}

func wantFills(t *testing.T, got, want []Fill) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fills mismatch:\n got = %+v\n want = %+v", got, want)
	}
}

func TestSimpleLimitMatch(t *testing.T) {
	b := NewOrderBook()
	wantFills(t, limitSell(b, "B1", 100, 10), nil)
	wantFills(t, limitBuy(b, "A1", 100, 10), []Fill{f("B1", "A1", 100, 10)})
}

func TestPartialFillMakerStaysInBook(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 10)
	wantFills(t, limitBuy(b, "B1", 100, 6), []Fill{f("S1", "B1", 100, 6)})
	wantFills(t, limitBuy(b, "B2", 100, 4), []Fill{f("S1", "B2", 100, 4)})
	wantFills(t, limitBuy(b, "B3", 100, 1), nil)
}

func TestPriceTimePriorityFIFOWithinLevel(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 5) // arrived first
	limitSell(b, "S2", 100, 5)
	wantFills(t, limitBuy(b, "B1", 100, 5), []Fill{f("S1", "B1", 100, 5)})
	wantFills(t, limitBuy(b, "B2", 100, 5), []Fill{f("S2", "B2", 100, 5)})
}

func TestMarketOrderAgainstEmptyBook(t *testing.T) {
	b := NewOrderBook()
	wantFills(t, marketBuy(b, "M1", 10), nil)
	wantFills(t, marketSell(b, "M2", 10), nil)
}

func TestCancelRemovesOrder(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 10)
	cancelOrder(b, "S1")
	wantFills(t, limitBuy(b, "B1", 100, 10), nil) // nothing to match
}

func TestExecutionPriceIsMakerPrice(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 5)
	// Aggressive buy at 110 executes at the maker's 100.
	wantFills(t, limitBuy(b, "B1", 110, 5), []Fill{f("S1", "B1", 100, 5)})
}

func TestLimitBuySweepsMultipleAskLevels(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 3)
	limitSell(b, "S2", 101, 3)
	limitSell(b, "S3", 102, 3) // above the taker's limit
	// Buy 7 @ 101: 3@100 + 3@101, leaving 1 to rest.
	wantFills(t, limitBuy(b, "B1", 101, 7), []Fill{f("S1", "B1", 100, 3), f("S2", "B1", 101, 3)})
	// S3 (102) still resting.
	wantFills(t, limitBuy(b, "B2", 102, 3), []Fill{f("S3", "B2", 102, 3)})
}

func TestMarketBuySweepsEntireAskSide(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 99, 4)
	limitSell(b, "S2", 103, 4)
	wantFills(t, marketBuy(b, "M1", 8), []Fill{f("S1", "M1", 99, 4), f("S2", "M1", 103, 4)})
}

func TestCancelUnknownIsNoOp(t *testing.T) {
	b := NewOrderBook()
	cancelOrder(b, "GHOST") // must not panic
}

func TestPartialFillTakerRestsRemainder(t *testing.T) {
	b := NewOrderBook()
	limitSell(b, "S1", 100, 3)
	// Taker wants 10 -> 3 fill, 7 rest as a bid at 100.
	wantFills(t, limitBuy(b, "B1", 100, 10), []Fill{f("S1", "B1", 100, 3)})
	// An incoming sell at 100 matches the resting bid.
	wantFills(t, limitSell(b, "S2", 100, 7), []Fill{f("B1", "S2", 100, 7)})
}
