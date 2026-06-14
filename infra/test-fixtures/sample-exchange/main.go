package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

var (
	startTime   = time.Now()
	totalOrders atomic.Int64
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
	log.Info("sample-exchange listening", "addr", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Error("server error", "err", err)
		os.Exit(1)
	}
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"status": "ok"})
}

func handleOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type     string  `json:"type"`
		Side     string  `json:"side"`
		Price    float64 `json:"price"`
		Quantity float64 `json:"quantity"`
		OrderID  string  `json:"order_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid JSON body"}`)) //nolint:errcheck
		return
	}
	if req.OrderID == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"error":"order_id is required"}`)) //nolint:errcheck
		return
	}
	totalOrders.Add(1)
	// Return a fake fill so the correctness validator has fills to compare.
	// Not a real match — just exercises the order log → fills → validator path.
	writeJSON(w, map[string]any{
		"order_id":     req.OrderID,
		"status":       "acked",
		"timestamp_ns": time.Now().UnixNano(),
		"fills": []map[string]any{
			{
				"maker_order_id": "fake-maker",
				"taker_order_id": req.OrderID,
				"price":          100.0,
				"quantity":       1.0,
			},
		},
	})
}

func handleMetrics(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"total_orders": totalOrders.Load(),
		"uptime_ms":    time.Since(startTime).Milliseconds(),
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}
