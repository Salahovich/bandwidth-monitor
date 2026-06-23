package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/msalah/bandwidth-monitor/store"
)

// Direction maps the router's raw tx/rx counters to user-facing download/upload.
// Empirical observation on this Huawei HG8145V5: tx counter grows much faster
// than rx during a streaming session, so "tx" reflects the user's downloads.
// We expose this as a setting so it can be flipped per-firmware.
type Direction struct {
	DownloadFrom string // "tx" or "rx"
}

type Server struct {
	store     *store.Store
	direction Direction
	startedAt time.Time
}

func NewServer(st *store.Store, dir Direction) *Server {
	if dir.DownloadFrom != "tx" {
		dir.DownloadFrom = "rx"
	}
	return &Server{store: st, direction: dir, startedAt: time.Now()}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.health)
	mux.HandleFunc("/api/current", s.current)
	mux.HandleFunc("/api/usage", s.usage)
	mux.HandleFunc("/api/series", s.series)
	return cors(mux)
}

func cors(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"now":           time.Now().Unix(),
		"started_at":    s.startedAt.Unix(),
		"download_from": s.direction.DownloadFrom,
	})
}

// downloadUpload maps raw rx/tx to user-facing download/upload.
// Default is rx=download (standard WAN convention). Override via config.
func (s *Server) downloadUpload(rx, tx uint64) (download, upload uint64) {
	if s.direction.DownloadFrom == "tx" {
		return tx, rx
	}
	return rx, tx
}

func (s *Server) current(w http.ResponseWriter, _ *http.Request) {
	latest, err := s.store.Latest()
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("no samples yet: %w", err))
		return
	}
	dl, ul := s.downloadUpload(latest.RxCounter, latest.TxCounter)
	out := map[string]any{
		"ts":              latest.TS.Unix(),
		"conn_domain":     latest.ConnDomain,
		"rx_counter":      latest.RxCounter,
		"tx_counter":      latest.TxCounter,
		"download_total":  dl, // cumulative on-router (will wrap; rarely useful)
		"upload_total":    ul,
	}

	// Compute instantaneous rate from the last two samples within the last 2 minutes.
	if recent, err := s.store.Series(time.Now().Add(-2*time.Minute), time.Now(), 60); err == nil && len(recent) > 0 {
		var rxRate, txRate float64
		for _, b := range recent {
			rxRate += float64(b.RxBytes)
			txRate += float64(b.TxBytes)
		}
		// recent covers up to 2 minutes
		seconds := 120.0
		dlBps, ulBps := s.downloadUpload(uint64(rxRate/seconds), uint64(txRate/seconds))
		out["download_bps"] = dlBps
		out["upload_bps"] = ulBps
	}

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseRange(r.URL.Query())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	u, err := s.store.UsageBetween(from, to)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	dl, ul := s.downloadUpload(u.RxBytes, u.TxBytes)
	writeJSON(w, http.StatusOK, map[string]any{
		"from":           u.From.Unix(),
		"to":             u.To.Unix(),
		"rx_bytes":       u.RxBytes,
		"tx_bytes":       u.TxBytes,
		"download_bytes": dl,
		"upload_bytes":   ul,
	})
}

func (s *Server) series(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseRange(r.URL.Query())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	bucket := 3600
	switch r.URL.Query().Get("bucket") {
	case "", "hour":
		bucket = 3600
	case "day":
		bucket = 86400
	case "minute":
		bucket = 60
	default:
		if v, err := strconv.Atoi(r.URL.Query().Get("bucket")); err == nil && v > 0 {
			bucket = v
		}
	}
	buckets, err := s.store.Series(from, to, bucket)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]map[string]any, 0, len(buckets))
	for _, b := range buckets {
		dl, ul := s.downloadUpload(b.RxBytes, b.TxBytes)
		out = append(out, map[string]any{
			"ts":             b.BucketStart.Unix(),
			"rx_bytes":       b.RxBytes,
			"tx_bytes":       b.TxBytes,
			"download_bytes": dl,
			"upload_bytes":   ul,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from":           from.Unix(),
		"to":             to.Unix(),
		"bucket_seconds": bucket,
		"buckets":        out,
	})
}

// parseRange accepts either:
//   - range=today|week|month|all
//   - from=<unix or RFC3339>&to=<unix or RFC3339>
func parseRange(q map[string][]string) (time.Time, time.Time, error) {
	get := func(k string) string {
		if v, ok := q[k]; ok && len(v) > 0 {
			return v[0]
		}
		return ""
	}
	now := time.Now()
	switch get("range") {
	case "today":
		y, m, d := now.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location()), now, nil
	case "week":
		return now.AddDate(0, 0, -7), now, nil
	case "month":
		y, m, _ := now.Date()
		return time.Date(y, m, 1, 0, 0, 0, 0, now.Location()), now, nil
	case "30days":
		return now.AddDate(0, 0, -30), now, nil
	case "all":
		return time.Unix(0, 0), now, nil
	case "", "custom":
		// fall through to from/to
	}
	fromStr, toStr := get("from"), get("to")
	if fromStr == "" || toStr == "" {
		return time.Time{}, time.Time{}, errors.New("range=today|week|month|30days|all, or from=&to= required")
	}
	from, err := parseTime(fromStr)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("from: %w", err)
	}
	to, err := parseTime(toStr)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("to: %w", err)
	}
	return from, to, nil
}

func parseTime(s string) (time.Time, error) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(n, 0), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("expected unix seconds or RFC3339, got %q", s)
}
