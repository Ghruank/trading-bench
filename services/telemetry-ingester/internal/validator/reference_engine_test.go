package validator

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// referenceEngineBinPath is the release binary built by
// `cargo build --release --manifest-path services/reference-engine/Cargo.toml`.
const referenceEngineBinPath = "../../../reference-engine/target/release/reference-engine"

// TestRunReferenceEngine drives the real reference-engine binary if it has been
// built, verifying the full round-trip: scaled tagged-JSON in, unscaled fills
// out. Skips when the binary is absent so `go test ./...` stays hermetic.
func TestRunReferenceEngine(t *testing.T) {
	bin, err := filepath.Abs(referenceEngineBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skipf("reference-engine binary not built (%s); run cargo build --release", bin)
	}

	v := &Validator{referenceEngin: bin}
	price := 100.0
	orders := []loggedOrder{
		{OrderID: "A1", Type: "limit", Side: "sell", Price: &price, Quantity: 10},
		{OrderID: "A2", Type: "limit", Side: "buy", Price: &price, Quantity: 10},
	}

	fills, err := v.runReferenceEngine(context.Background(), orders)
	if err != nil {
		t.Fatalf("runReferenceEngine: %v", err)
	}
	if len(fills) != 1 {
		t.Fatalf("got %d fills, want 1: %+v", len(fills), fills)
	}
	got := fills[0]
	want := fill{MakerOrderID: "A1", TakerOrderID: "A2", Price: 100.0, Quantity: 10.0}
	if got != want {
		t.Errorf("fill = %+v, want %+v (prices/qty must be unscaled back to source units)", got, want)
	}
}
