package validator

import (
	"math"
	"testing"
)

func f(maker, taker string, price, qty float64) fill {
	return fill{MakerOrderID: maker, TakerOrderID: taker, Price: price, Quantity: qty}
}

func TestCompareAndRatio(t *testing.T) {
	cases := []struct {
		name        string
		ref, con    []fill
		wantMatch   int
		wantPhantom int
		wantRatio   float64
	}{
		{
			name:      "exact match",
			ref:       []fill{f("m1", "t1", 100.0, 5)},
			con:       []fill{f("m1", "t1", 100.0, 5)},
			wantMatch: 1, wantPhantom: 0, wantRatio: 1.0,
		},
		{
			name:      "price within tolerance",
			ref:       []fill{f("m1", "t1", 100.0, 5)},
			con:       []fill{f("m1", "t1", 100.0005, 5)}, // 0.0005% < 0.001%
			wantMatch: 1, wantPhantom: 0, wantRatio: 1.0,
		},
		{
			name:      "price outside tolerance",
			ref:       []fill{f("m1", "t1", 100.0, 5)},
			con:       []fill{f("m1", "t1", 100.5, 5)}, // 0.5% > 0.001%
			wantMatch: 0, wantPhantom: 1, wantRatio: 0.0,
		},
		{
			name:      "quantity must be exact",
			ref:       []fill{f("m1", "t1", 100.0, 5)},
			con:       []fill{f("m1", "t1", 100.0, 5.5)},
			wantMatch: 0, wantPhantom: 1, wantRatio: 0.0,
		},
		{
			name:      "missed fill (fewer)",
			ref:       []fill{f("m1", "t1", 100, 5), f("m2", "t2", 101, 3)},
			con:       []fill{f("m1", "t1", 100, 5)},
			wantMatch: 1, wantPhantom: 0, wantRatio: 0.5,
		},
		{
			name:      "phantom fill (more) subtracts",
			ref:       []fill{f("m1", "t1", 100, 5), f("m2", "t2", 101, 3)},
			con:       []fill{f("m1", "t1", 100, 5), f("m2", "t2", 101, 3), f("m9", "t9", 99, 1)},
			wantMatch: 2, wantPhantom: 1, wantRatio: 0.5, // (2-1)/2
		},
		{
			name:      "no reference, no contestant",
			ref:       nil,
			con:       nil,
			wantMatch: 0, wantPhantom: 0, wantRatio: 1.0,
		},
		{
			name:      "no reference, contestant has phantoms",
			ref:       nil,
			con:       []fill{f("m1", "t1", 100, 5)},
			wantMatch: 0, wantPhantom: 1, wantRatio: 0.0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			matched, phantom := compare(c.ref, c.con)
			if matched != c.wantMatch || phantom != c.wantPhantom {
				t.Errorf("compare = (matched %d, phantom %d), want (%d, %d)",
					matched, phantom, c.wantMatch, c.wantPhantom)
			}
			got := ratio(len(c.ref), len(c.con), matched, phantom)
			if math.Abs(got-c.wantRatio) > 1e-9 {
				t.Errorf("ratio = %v, want %v", got, c.wantRatio)
			}
		})
	}
}

func TestEachContestantFillConsumedOnce(t *testing.T) {
	// Two identical reference fills, one matching contestant fill: only one
	// reference fill should match; the contestant fill is not reused.
	ref := []fill{f("m1", "t1", 100, 5), f("m1", "t1", 100, 5)}
	con := []fill{f("m1", "t1", 100, 5)}
	matched, phantom := compare(ref, con)
	if matched != 1 || phantom != 0 {
		t.Fatalf("got (matched %d, phantom %d), want (1, 0)", matched, phantom)
	}
	if r := ratio(len(ref), len(con), matched, phantom); math.Abs(r-0.5) > 1e-9 {
		t.Errorf("ratio = %v, want 0.5", r)
	}
}

func TestInstructionJSON(t *testing.T) {
	price := 100.05
	limit, ok := instructionJSON(loggedOrder{OrderID: "A1", Type: "limit", Side: "buy", Price: &price, Quantity: 10})
	if !ok {
		t.Fatal("limit not ok")
	}
	if got, want := string(limit), `{"order_id":"A1","price":100050000,"quantity":10000000,"side":"buy","type":"limit"}`; got != want {
		t.Errorf("limit JSON = %s, want %s", got, want)
	}

	if _, ok := instructionJSON(loggedOrder{OrderID: "A2", Type: "limit", Side: "buy", Quantity: 10}); ok {
		t.Error("limit with nil price should be rejected")
	}

	cancel, ok := instructionJSON(loggedOrder{OrderID: "A1", Type: "cancel"})
	if !ok || string(cancel) != `{"order_id":"A1","type":"cancel"}` {
		t.Errorf("cancel JSON = %s (ok=%v)", cancel, ok)
	}

	if _, ok := instructionJSON(loggedOrder{Type: "nonsense"}); ok {
		t.Error("unknown type should be rejected")
	}
}
