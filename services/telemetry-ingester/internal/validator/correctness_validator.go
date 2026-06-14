// Package validator implements the correctness validator: it replays a
// submission's captured order log through the reference engine and diffs the
// reference fills against the fills the contestant's engine actually produced.
package validator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os/exec"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/trading-bench/telemetry-ingester/internal/store"
)

const (
	// priceScale converts the order log's fractional prices/quantities into the
	// reference engine's integer-tick domain (its instructions take u64). Six
	// decimal places is well below the 0.001% price-match tolerance, so the
	// round-trip (scale → engine → unscale) introduces no false mismatches.
	// This is the coordination point with the bot-worker order-log writer
	// (Task 4): whatever fractional precision it emits must survive this scale.
	priceScale = 1_000_000.0

	// priceTolerance is the fractional band within which a reference fill price
	// and a contestant fill price are considered equal (0.001%).
	priceTolerance = 0.00001

	// qtyEpsilon absorbs float representation noise for the "exact" quantity match.
	qtyEpsilon = 1e-6

	// partialCredit is awarded when the run cannot be validated (no order log,
	// or the contestant never exposed a /fills endpoint).
	partialCredit = 0.5
)

// loggedOrder is one entry of the Redis "orderlog:{submission_id}" list,
// written by the bot fleet (Task 4) in send order. Prices and quantities are
// fractional, matching bot-worker's wire Order.
type loggedOrder struct {
	OrderID  string   `json:"order_id"`
	Type     string   `json:"type"` // "limit" | "market" | "cancel"
	Side     string   `json:"side"` // "buy" | "sell"
	Price    *float64 `json:"price"`
	Quantity float64  `json:"quantity"`
	SentAtNs uint64   `json:"sent_at_ns"`
}

// fill is the common fill shape for both reference (engine, integer ticks,
// unscaled on read) and contestant (collected by bots, fractional) fills.
type fill struct {
	MakerOrderID string  `json:"maker_order_id"`
	TakerOrderID string  `json:"taker_order_id"`
	Price        float64 `json:"price"`
	Quantity     float64 `json:"quantity"`
}

// refFill is the reference engine's wire fill (integer ticks).
type refFill struct {
	MakerOrderID string `json:"maker_order_id"`
	TakerOrderID string `json:"taker_order_id"`
	Price        uint64 `json:"price"`
	Quantity     uint64 `json:"quantity"`
}

// Result is persisted to Redis "correctness:{submission_id}".
type Result struct {
	CorrectnessRatio   float64 `json:"correctness_ratio"`
	ReferenceFillCount int     `json:"reference_fill_count"`
	MatchedFills       int     `json:"matched_fills"`
	PhantomFills       int     `json:"phantom_fills"`
	ValidatedAt        string  `json:"validated_at"`
}

// Validator runs correctness checks for a submission.
type Validator struct {
	rdb            *redis.Client
	db             *store.Timescale
	referenceEngin string // path to the reference-engine binary
}

// New builds a Validator. referenceEngineBin is the path to the reference
// engine binary (driven over stdin/stdout).
func New(redisAddr, referenceEngineBin string, db *store.Timescale) *Validator {
	return &Validator{
		rdb:            redis.NewClient(&redis.Options{Addr: redisAddr}),
		db:             db,
		referenceEngin: referenceEngineBin,
	}
}

// Validate runs the full pipeline for one submission and returns the result.
// It always attempts to persist the result (Redis + run_metadata) before
// returning, even on the partial-credit paths.
func (v *Validator) Validate(ctx context.Context, submissionID string) (Result, error) {
	orders, err := v.readOrderLog(ctx, submissionID)
	if err != nil {
		return Result{}, fmt.Errorf("read order log: %w", err)
	}

	// No order log → nothing to replay, cannot validate.
	if len(orders) == 0 {
		return v.persist(ctx, submissionID, Result{
			CorrectnessRatio: partialCredit,
			ValidatedAt:      now(),
		})
	}

	refFills, err := v.runReferenceEngine(ctx, orders)
	if err != nil {
		return Result{}, fmt.Errorf("run reference engine: %w", err)
	}

	// A missing fills key means the contestant never exposed /fills — we can't
	// validate, so award partial credit (an empty *list* is a real zero-fill
	// result and is validated normally below).
	exists, err := v.rdb.Exists(ctx, fillsKey(submissionID)).Result()
	if err != nil {
		return Result{}, fmt.Errorf("check fills key: %w", err)
	}
	if exists == 0 {
		return v.persist(ctx, submissionID, Result{
			CorrectnessRatio:   partialCredit,
			ReferenceFillCount: len(refFills),
			ValidatedAt:        now(),
		})
	}

	contestantFills, err := v.readFills(ctx, submissionID)
	if err != nil {
		return Result{}, fmt.Errorf("read contestant fills: %w", err)
	}

	matched, phantom := compare(refFills, contestantFills)
	ratio := ratio(len(refFills), len(contestantFills), matched, phantom)

	return v.persist(ctx, submissionID, Result{
		CorrectnessRatio:   ratio,
		ReferenceFillCount: len(refFills),
		MatchedFills:       matched,
		PhantomFills:       phantom,
		ValidatedAt:        now(),
	})
}

// ── comparison ─────────────────────────────────────────────────────────────

// compare counts, for each reference fill, whether a not-yet-consumed
// contestant fill matches it (maker id, taker id, price within tolerance,
// exact quantity). phantom = contestant fills left unmatched.
//
// Contestant fills are bucketed by their exact-match key (maker_order_id,
// taker_order_id) so each reference fill only scans candidates that already
// agree on both IDs — typically zero or one. This makes the pass O(n+m); the
// naive nested scan is O(reference × contestant), which is pathological at
// scale precisely when few fills match (the inner loop never breaks early).
func compare(reference, contestant []fill) (matched, phantom int) {
	type idKey struct{ maker, taker string }
	buckets := make(map[idKey][]int, len(contestant))
	for i, cf := range contestant {
		k := idKey{cf.MakerOrderID, cf.TakerOrderID}
		buckets[k] = append(buckets[k], i)
	}

	consumed := make([]bool, len(contestant))
	for _, rf := range reference {
		for _, i := range buckets[idKey{rf.MakerOrderID, rf.TakerOrderID}] {
			if consumed[i] {
				continue
			}
			// IDs already match via the bucket key; fillsMatch re-checks them
			// plus price/quantity — the single source of truth for a match.
			if fillsMatch(rf, contestant[i]) {
				consumed[i] = true
				matched++
				break
			}
		}
	}
	for _, c := range consumed {
		if !c {
			phantom++
		}
	}
	return matched, phantom
}

func fillsMatch(a, b fill) bool {
	if a.MakerOrderID != b.MakerOrderID || a.TakerOrderID != b.TakerOrderID {
		return false
	}
	if math.Abs(a.Quantity-b.Quantity) > qtyEpsilon {
		return false
	}
	return priceWithinTolerance(a.Price, b.Price)
}

// priceWithinTolerance reports whether two prices agree within priceTolerance
// (relative). A zero reference price requires an exact match.
func priceWithinTolerance(ref, got float64) bool {
	if ref == 0 {
		return got == 0
	}
	return math.Abs(ref-got)/math.Abs(ref) <= priceTolerance
}

// ratio derives the correctness ratio, clamped to [0, 1].
//
//	matched/total, minus phantom/total for spurious contestant fills.
//
// With no reference fills, a contestant that also produced none is perfect;
// any fills it produced are all phantom (ratio 0).
func ratio(total, contestantCount, matched, phantom int) float64 {
	if total == 0 {
		if contestantCount == 0 {
			return 1.0
		}
		return 0.0
	}
	r := float64(matched)/float64(total) - float64(phantom)/float64(total)
	return math.Max(0.0, math.Min(1.0, r))
}

// ── reference engine ─────────────────────────────────────────────────────────

// runReferenceEngine feeds the order sequence to the reference engine over
// stdin (newline-delimited tagged JSON) and collects the fills from stdout.
func (v *Validator) runReferenceEngine(ctx context.Context, orders []loggedOrder) ([]fill, error) {
	var in bytes.Buffer
	for _, o := range orders {
		line, ok := instructionJSON(o)
		if !ok {
			continue // skip malformed/unknown instructions rather than abort
		}
		in.Write(line)
		in.WriteByte('\n')
	}

	cmd := exec.CommandContext(ctx, v.referenceEngin)
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}

	// The engine prints one JSON array per input line; flatten them.
	var fills []fill
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var batch []refFill
		if err := json.Unmarshal([]byte(line), &batch); err != nil {
			return nil, fmt.Errorf("parse reference output %q: %w", line, err)
		}
		for _, rf := range batch {
			fills = append(fills, fill{
				MakerOrderID: rf.MakerOrderID,
				TakerOrderID: rf.TakerOrderID,
				Price:        float64(rf.Price) / priceScale,
				Quantity:     float64(rf.Quantity) / priceScale,
			})
		}
	}
	return fills, nil
}

// instructionJSON renders one order as a reference-engine instruction line.
// Prices/quantities are scaled into the engine's integer-tick domain. Returns
// false for orders that cannot be represented (e.g. a limit with no price).
func instructionJSON(o loggedOrder) ([]byte, bool) {
	switch o.Type {
	case "limit":
		if o.Price == nil {
			return nil, false
		}
		return mustJSON(map[string]any{
			"type":     "limit",
			"order_id": o.OrderID,
			"side":     o.Side,
			"price":    scaleToTicks(*o.Price),
			"quantity": scaleToTicks(o.Quantity),
		}), true
	case "market":
		return mustJSON(map[string]any{
			"type":     "market",
			"order_id": o.OrderID,
			"side":     o.Side,
			"quantity": scaleToTicks(o.Quantity),
		}), true
	case "cancel":
		return mustJSON(map[string]any{
			"type":     "cancel",
			"order_id": o.OrderID,
		}), true
	default:
		return nil, false
	}
}

func scaleToTicks(v float64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(math.Round(v * priceScale))
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // map[string]any of scalars never fails to marshal
	}
	return b
}

// ── persistence ───────────────────────────────────────────────────────────

func (v *Validator) persist(ctx context.Context, submissionID string, r Result) (Result, error) {
	slog.Info("correctness validation complete",
		"submission_id", submissionID,
		"correctness_ratio", r.CorrectnessRatio,
		"reference_fills", r.ReferenceFillCount,
		"matched", r.MatchedFills,
		"phantom", r.PhantomFills,
	)

	payload, err := json.Marshal(r)
	if err != nil {
		return r, fmt.Errorf("marshal result: %w", err)
	}
	if err := v.rdb.Set(ctx, correctnessKey(submissionID), payload, 0).Err(); err != nil {
		return r, fmt.Errorf("write correctness key: %w", err)
	}
	if err := v.db.UpdateCorrectness(ctx, submissionID, r.CorrectnessRatio); err != nil {
		return r, fmt.Errorf("update run_metadata: %w", err)
	}
	return r, nil
}

// ── redis reads ──────────────────────────────────────────────────────────────

func (v *Validator) readOrderLog(ctx context.Context, submissionID string) ([]loggedOrder, error) {
	raw, err := v.rdb.LRange(ctx, orderLogKey(submissionID), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	orders := make([]loggedOrder, 0, len(raw))
	for _, item := range raw {
		var o loggedOrder
		if err := json.Unmarshal([]byte(item), &o); err != nil {
			return nil, fmt.Errorf("parse order log entry: %w", err)
		}
		orders = append(orders, o)
	}
	return orders, nil
}

func (v *Validator) readFills(ctx context.Context, submissionID string) ([]fill, error) {
	raw, err := v.rdb.LRange(ctx, fillsKey(submissionID), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	fills := make([]fill, 0, len(raw))
	for _, item := range raw {
		var f fill
		if err := json.Unmarshal([]byte(item), &f); err != nil {
			return nil, fmt.Errorf("parse contestant fill: %w", err)
		}
		fills = append(fills, f)
	}
	return fills, nil
}

// Close releases the Redis connection pool.
func (v *Validator) Close() error { return v.rdb.Close() }

// ── helpers ───────────────────────────────────────────────────────────────────

func orderLogKey(id string) string    { return "orderlog:" + id }
func fillsKey(id string) string       { return "fills:" + id }
func correctnessKey(id string) string { return "correctness:" + id }
func now() string                     { return time.Now().UTC().Format(time.RFC3339) }
