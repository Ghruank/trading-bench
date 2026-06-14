package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/trading-bench/upload-api/internal/broker"
	"github.com/trading-bench/upload-api/internal/config"
	"github.com/trading-bench/upload-api/internal/store"
)

// Archive magic-byte signatures.
// We detect by content, not by file extension or Content-Type, so a renamed
// or mis-labelled archive is still identified correctly.
var (
	magicZIP  = []byte{0x50, 0x4B, 0x03, 0x04} // PK\x03\x04
	magicGZIP = []byte{0x1F, 0x8B}              // RFC 1952 §2.3.1
)

var validLanguages = map[string]bool{
	"cpp":    true,
	"rust":   true,
	"go":     true,
	"binary": true, // pre-compiled executable; sandbox-runner skips the build step
}

// Handler holds shared dependencies for all HTTP handlers.
type Handler struct {
	cfg   *config.Config
	pub   *broker.Publisher
	store *store.RedisStore
	log   *slog.Logger
}

func NewHandler(cfg *config.Config, pub *broker.Publisher, st *store.RedisStore, log *slog.Logger) *Handler {
	return &Handler{cfg: cfg, pub: pub, store: st, log: log}
}

// ── Wire responses ────────────────────────────────────────────────────────────

type submitResponse struct {
	SubmissionID string `json:"submission_id"`
	Status       string `json:"status"`
}

type errResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, errResponse{Error: msg})
}

// ── POST /api/v1/submit ───────────────────────────────────────────────────────

func (h *Handler) Submit(w http.ResponseWriter, r *http.Request) {
	// Cap the request body before ParseMultipartForm so an oversized upload is
	// rejected at the network layer before we buffer anything.
	r.Body = http.MaxBytesReader(w, r.Body, h.cfg.MaxFileSizeBytes+1<<20 /* form-field overhead */)

	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("upload exceeds %d MB limit", h.cfg.MaxFileSizeMB))
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart/form-data body")
		return
	}

	// ── Validate form fields ──────────────────────────────────────────────────

	language := r.FormValue("language")
	contestantID := r.FormValue("contestant_id")

	if !validLanguages[language] {
		writeError(w, http.StatusUnprocessableEntity, `language must be one of: cpp, rust, go, binary`)
		return
	}
	if contestantID == "" {
		writeError(w, http.StatusUnprocessableEntity, "contestant_id is required")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file field is required")
		return
	}
	defer file.Close()

	// ── Detect archive type from magic bytes ──────────────────────────────────
	// Read a small prefix — enough for any magic signature — then seek back
	// so the full file is available for writing to disk.

	peek := make([]byte, 512)
	n, err := file.Read(peek)
	if err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "failed to read file header")
		return
	}
	peek = peek[:n]

	ext, err := detectArchive(peek)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	if _, err = file.Seek(0, io.SeekStart); err != nil {
		h.log.Error("seek failed", "err", err)
		writeError(w, http.StatusInternalServerError, "failed to process archive")
		return
	}

	// ── Persist to disk ───────────────────────────────────────────────────────

	submissionID := uuid.New().String()
	dir := filepath.Join(h.cfg.SubmissionsDir, submissionID)

	if err = os.MkdirAll(dir, 0o755); err != nil {
		h.log.Error("mkdir failed", "err", err, "dir", dir)
		writeError(w, http.StatusInternalServerError, "failed to create submission directory")
		return
	}
	cleanup := func() { _ = os.RemoveAll(dir) }

	archivePath := filepath.Join(dir, "source"+ext)
	dst, err := os.Create(archivePath)
	if err != nil {
		cleanup()
		h.log.Error("create archive file failed", "err", err, "path", archivePath)
		writeError(w, http.StatusInternalServerError, "failed to create archive file")
		return
	}

	written, err := io.Copy(dst, file)
	dst.Close() // close before checking error so the FD is always released
	if err != nil {
		cleanup()
		h.log.Error("write archive failed", "err", err)
		writeError(w, http.StatusInternalServerError, "failed to write archive")
		return
	}
	if written == 0 {
		cleanup()
		writeError(w, http.StatusUnprocessableEntity, "archive is empty")
		return
	}

	// ── Publish event ─────────────────────────────────────────────────────────

	event := broker.SubmissionEvent{
		SubmissionID: submissionID,
		ContestantID: contestantID,
		Language:     language,
		ArchivePath:  archivePath,
		SubmittedAt:  time.Now().UTC(),
	}
	if err = h.pub.Publish(r.Context(), event); err != nil {
		cleanup()
		h.log.Error("publish failed", "err", err, "submission_id", submissionID)
		writeError(w, http.StatusInternalServerError, "failed to queue submission")
		return
	}

	// ── Record initial status ─────────────────────────────────────────────────
	// Non-fatal: the event is already durably in Redpanda. If Redis is
	// momentarily unavailable the downstream services will still process the
	// submission; the status endpoint will return 404 until Redis catches up.

	if err = h.store.SetStatus(r.Context(), store.Status{
		SubmissionID: submissionID,
		Status:       "queued",
		Message:      "",
	}); err != nil {
		h.log.Warn("redis SetStatus failed — status endpoint may lag",
			"err", err, "submission_id", submissionID)
	}

	h.log.Info("submission queued",
		"submission_id", submissionID,
		"contestant_id", contestantID,
		"language", language,
		"bytes", written,
	)

	writeJSON(w, http.StatusAccepted, submitResponse{
		SubmissionID: submissionID,
		Status:       "queued",
	})
}

// ── GET /api/v1/submit/{submission_id}/status ─────────────────────────────────

func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	submissionID := r.PathValue("submission_id")
	if submissionID == "" {
		writeError(w, http.StatusBadRequest, "missing submission_id")
		return
	}

	s, err := h.store.GetStatus(r.Context(), submissionID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("submission %q not found", submissionID))
		return
	}
	if err != nil {
		h.log.Error("GetStatus failed", "err", err, "submission_id", submissionID)
		writeError(w, http.StatusInternalServerError, "failed to retrieve status")
		return
	}

	writeJSON(w, http.StatusOK, s)
}

// ── GET /healthz ──────────────────────────────────────────────────────────────

func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// detectArchive returns ".zip" or ".tar.gz" based on magic bytes.
// Returns an error if the content does not match a supported format,
// ensuring the file type check cannot be bypassed by renaming.
func detectArchive(peek []byte) (string, error) {
	if len(peek) >= 4 && bytes.Equal(peek[:4], magicZIP) {
		return ".zip", nil
	}
	if len(peek) >= 2 && bytes.Equal(peek[:2], magicGZIP) {
		return ".tar.gz", nil
	}
	return "", errors.New(
		"unsupported archive: file must be a ZIP (\\x50\\x4b\\x03\\x04) " +
			"or a gzip-compressed tar archive (\\x1f\\x8b)",
	)
}
