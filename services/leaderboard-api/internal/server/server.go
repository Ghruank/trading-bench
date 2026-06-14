// Package server wires the REST + WebSocket HTTP surface.
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/trading-bench/leaderboard-api/internal/config"
	"github.com/trading-bench/leaderboard-api/internal/hub"
	"github.com/trading-bench/leaderboard-api/internal/model"
	"github.com/trading-bench/leaderboard-api/internal/service"
)

// Server holds the handler dependencies.
type Server struct {
	cfg      *config.Config
	svc      *service.Service
	hub      *hub.Hub
	upgrader websocket.Upgrader
}

// New builds a Server.
func New(cfg *config.Config, svc *service.Service, h *hub.Hub) *Server {
	return &Server{
		cfg: cfg,
		svc: svc,
		hub: h,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				if cfg.CORSOrigin == "*" {
					return true
				}
				origin := r.Header.Get("Origin")
				// Allow the configured browser origin, plus non-browser clients
				// (no Origin header).
				return origin == "" || origin == cfg.CORSOrigin
			},
		},
	}
}

// Handler returns the routed, CORS-wrapped HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/leaderboard", s.handleLeaderboard)
	mux.HandleFunc("GET /ws/leaderboard", s.handleWS)
	mux.HandleFunc("GET /api/v1/submission/{id}", s.handleSubmission)
	mux.HandleFunc("GET /health", s.handleHealth)
	return s.cors(mux)
}

// ── handlers ──────────────────────────────────────────────────────────────────

func (s *Server) handleLeaderboard(w http.ResponseWriter, r *http.Request) {
	entries, err := s.svc.Snapshot(r.Context())
	if err != nil {
		slog.Error("snapshot failed", "err", err)
		writeError(w, http.StatusInternalServerError, "failed to build leaderboard")
		return
	}
	// Bare array per the REST contract (the WS wraps it in a typed frame).
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Debug("ws upgrade failed", "err", err)
		return // Upgrade already wrote the error response
	}

	frame, err := s.svc.SnapshotFrame(r.Context())
	if err != nil {
		slog.Error("ws initial snapshot failed", "err", err)
		// Still serve the client an empty-but-valid frame.
		frame, _ = json.Marshal(model.LeaderboardFrame{Type: "leaderboard", Data: []model.LeaderboardEntry{}})
	}
	s.hub.Add(conn, frame) // blocks for the connection's lifetime
}

func (s *Server) handleSubmission(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing submission id")
		return
	}
	detail, found, err := s.svc.Detail(r.Context(), id)
	if err != nil {
		slog.Error("detail failed", "err", err, "submission_id", id)
		writeError(w, http.StatusInternalServerError, "failed to load submission")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "submission not found")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ── middleware / helpers ──────────────────────────────────────────────────────

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", s.cfg.CORSOrigin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
