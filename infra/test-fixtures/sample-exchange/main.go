// sample-exchange is a reference contestant submission: a real in-memory FIFO
// price-time-priority matching engine behind the HTTP contestant contract.
// It exists so the platform can be exercised end-to-end against a submission
// that actually matches correctly (scoring well vs the reference engine), not
// just one that acks and fakes fills.
package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

var (
	startTime   = time.Now()
	totalOrders atomic.Int64
	totalFills  atomic.Int64
	book        = NewOrderBook()
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("POST /order", handleOrder)
	mux.HandleFunc("GET /metrics", handleMetrics)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port
	log.Info("sample-exchange (FIFO matching engine) listening", "addr", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Error("server error", "err", err)
		os.Exit(1)
	}
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// orderRequest is the POST /order body. The bot fleet sends `order_type`; we
// also accept `type` as an alias so either wire shape works.
type orderRequest struct {
	OrderID   string   `json:"order_id"`
	OrderType string   `json:"order_type"`
	Type      string   `json:"type"`
	Side      string   `json:"side"`
	Price     *float64 `json:"price"` // null for market / cancel
	Quantity  float64  `json:"quantity"`
}

type orderResponse struct {
	OrderID     string `json:"order_id"`
	Status      string `json:"status"`
	TimestampNs int64  `json:"timestamp_ns"`
	Fills       []Fill `json:"fills"`
}

func handleOrder(w http.ResponseWriter, r *http.Request) {
	var req orderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.OrderID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "order_id is required"})
		return
	}

	orderType := strings.ToLower(req.OrderType)
	if orderType == "" {
		orderType = strings.ToLower(req.Type)
	}
	side := strings.ToLower(req.Side)

	price := 0.0
	hasPrice := req.Price != nil
	if hasPrice {
		price = *req.Price
	}

	fills := book.Submit(orderType, side, req.OrderID, price, hasPrice, req.Quantity)

	totalOrders.Add(1)
	totalFills.Add(int64(len(fills)))

	writeJSON(w, http.StatusOK, orderResponse{
		OrderID:     req.OrderID,
		Status:      "acked",
		TimestampNs: time.Now().UnixNano(),
		Fills:       fills,
	})
}

func handleMetrics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"total_orders": totalOrders.Load(),
		"total_fills":  totalFills.Load(),
		"uptime_ms":    time.Since(startTime).Milliseconds(),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}
