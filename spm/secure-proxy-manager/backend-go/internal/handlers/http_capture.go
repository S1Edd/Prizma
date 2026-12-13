package handlers

import (
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fabriziosalmi/secure-proxy-manager/backend-go/internal/config"
	"github.com/fabriziosalmi/secure-proxy-manager/backend-go/internal/database"
	appMW "github.com/fabriziosalmi/secure-proxy-manager/backend-go/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
)

var captureIDPattern = regexp.MustCompile("^[0-9a-f]{32}$")

type capturedBody struct {
	State     string `json:"state"`
	File      string `json:"file,omitempty"`
	Bytes     int64  `json:"bytes"`
	Complete  bool   `json:"complete"`
	Truncated bool   `json:"truncated,omitempty"`
}
type capturedPart struct {
	Method   string       `json:"method,omitempty"`
	URL      string       `json:"url,omitempty"`
	Protocol string       `json:"protocol,omitempty"`
	Status   int          `json:"status,omitempty"`
	Headers  http.Header  `json:"headers"`
	Origin   string       `json:"origin"`
	Linked   bool         `json:"linked"`
	Body     capturedBody `json:"body"`
}
type captureHandlers struct {
	db    *sql.DB
	dir   string
	mu    sync.Mutex
	quota int64
	days  int
}

func captureEnvInt(key string, def int64) int64 {
	if n, e := strconv.ParseInt(os.Getenv(key), 10, 64); e == nil && n > 0 {
		return n
	}
	return def
}
func RegisterHTTPCapture(ctx context.Context, r chi.Router, db *sql.DB, cfg *config.Config, authMW func(http.Handler) http.Handler) error {
	dir := os.Getenv("HTTP_CAPTURE_DIR")
	if dir == "" {
		dir = "/var/lib/spm-capture"
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}

	_, e := db.Exec(`CREATE TABLE IF NOT EXISTS http_captures (
 id TEXT PRIMARY KEY, timestamp TEXT NOT NULL, updated_at TEXT NOT NULL,
 client_ip TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
 status INTEGER NOT NULL DEFAULT 0, request TEXT, response TEXT, final TEXT);
 CREATE INDEX IF NOT EXISTS idx_http_captures_time ON http_captures(timestamp DESC);`)
	if e != nil {
		return e
	}
	h := &captureHandlers{db: db, dir: dir, quota: captureEnvInt("HTTP_CAPTURE_QUOTA_BYTES", 1<<30), days: int(captureEnvInt("HTTP_CAPTURE_RETENTION_DAYS", 7))}
	h.register(r, cfg, authMW)
	go func() {
		h.cleanup()
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				h.cleanup()
			}
		}
	}()
	return nil
}
func (h *captureHandlers) register(r chi.Router, cfg *config.Config, authMW func(http.Handler) http.Handler) {
	r.With(appMW.ServiceAuth(cfg.AlertToken, authMW)).Post("/api/internal/http-capture", h.receive)
	r.With(authMW).Get("/api/http-captures", h.list)
	r.With(authMW).Get("/api/http-captures/{id}", h.detail)
	r.With(authMW).Get("/api/http-captures/{id}/body/{phase}", h.body)
}

func validCapturePhase(s string) bool { return s == "request" || s == "response" || s == "final" }
func (h *captureHandlers) receive(w http.ResponseWriter, r *http.Request) {
	var event struct {
		ID       string       `json:"id"`
		Phase    string       `json:"phase"`
		ClientIP string       `json:"client_ip"`
		Part     capturedPart `json:"part"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&event); e != nil {
		writeError(w, 400, "invalid capture metadata")
		return
	}
	if !captureIDPattern.MatchString(event.ID) || !validCapturePhase(event.Phase) || len(event.ClientIP) > 128 || len(event.Part.URL) > 65536 {
		writeError(w, 400, "invalid capture identifier or phase")
		return
	}
	if event.Part.Body.File != "" {
		if event.Part.Body.File != event.ID+"-"+event.Phase+".body" {
			writeError(w, 400, "invalid body reference")
			return
		}
		f, e := os.Open(filepath.Join(h.dir, event.Part.Body.File))
		if e != nil {
			writeError(w, 400, "capture body unavailable")
			return
		}
		st, e := f.Stat()
		f.Close()
		if e != nil || !st.Mode().IsRegular() || st.Size() != event.Part.Body.Bytes {
			writeError(w, 400, "capture body size mismatch")
			return
		}
	}
	b, e := json.Marshal(event.Part)
	if e != nil {
		writeError(w, 400, "invalid capture part")
		return
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	// Phase is one of three constants above; every value remains a SQL parameter.
	column := map[string]database.SQLText{"request": "request", "response": "response", "final": "final"}[event.Phase]
	h.mu.Lock()
	_, e = h.db.Exec(string("INSERT INTO http_captures(id,timestamp,updated_at,client_ip,method,url,status,"+column+") VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET updated_at=excluded.updated_at, "+column+"=excluded."+column+", method=CASE WHEN excluded.method<>'' THEN excluded.method ELSE http_captures.method END, url=CASE WHEN excluded.url<>'' THEN excluded.url ELSE http_captures.url END, status=CASE WHEN excluded.status>0 THEN excluded.status ELSE http_captures.status END"),
		event.ID, now, now, event.ClientIP, event.Part.Method, event.Part.URL, event.Part.Status, string(b))
	h.mu.Unlock()
	if e != nil {
		writeError(w, 500, "capture could not be stored")
		return
	}
	writeOK(w, map[string]string{"id": event.ID})
}
func (h *captureHandlers) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if s := q.Get("limit"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n < 1 || n > 200 {
			writeError(w, 400, "limit must be 1..200")
			return
		}
		limit = n
	}
	where := []database.SQLText{"1=1"}
	args := []any{}
	for _, field := range []database.SQLText{"method", "client_ip"} {
		if s := q.Get(string(field)); s != "" {
			where = append(where, field+"=?")
			args = append(args, s)
		}
	}
	if s := q.Get("q"); s != "" {
		if len(s) > 256 {
			writeError(w, 400, "search too long")
			return
		}
		where = append(where, "instr(lower(url),lower(?))>0")
		args = append(args, s)
	}
	if s := q.Get("status"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n < 100 || n > 599 {
			writeError(w, 400, "invalid HTTP status")
			return
		}
		where = append(where, "status=?")
		args = append(args, n)
	}
	for _, f := range []struct {
		key string
		op  database.SQLText
	}{{"from", ">="}, {"to", "<="}, {"before", "<"}} {
		if s := q.Get(f.key); s != "" {
			t, e := time.Parse(time.RFC3339Nano, s)
			if e != nil {
				writeError(w, 400, "invalid timestamp")
				return
			}
			where = append(where, "timestamp"+f.op+"?")
			args = append(args, t.UTC().Format("2006-01-02T15:04:05.000000000Z"))
		}
	}
	args = append(args, limit)
	rows, e := h.db.QueryContext(r.Context(), string("SELECT id,timestamp,client_ip,method,url,status,request IS NOT NULL,response IS NOT NULL,final IS NOT NULL FROM http_captures WHERE "+database.JoinSQL(where, " AND ")+" ORDER BY timestamp DESC LIMIT ?"), args...)
	if e != nil {
		writeError(w, 500, "capture list unavailable")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, ts, ip, method, url string
		var status int
		var req, resp, final bool
		if e = rows.Scan(&id, &ts, &ip, &method, &url, &status, &req, &resp, &final); e != nil {
			writeError(w, 500, "capture list unavailable")
			return
		}
		out = append(out, map[string]any{"id": id, "timestamp": ts, "client_ip": ip, "method": method, "url": url, "status": status, "has_request": req, "has_response": resp, "has_final": final})
	}
	if rows.Err() != nil {
		writeError(w, 500, "capture list unavailable")
		return
	}
	writeOK(w, map[string]any{"items": out, "limit": limit, "retention_days": h.days, "quota_bytes": h.quota})
}
func (h *captureHandlers) load(r *http.Request) (map[string]any, error) {
	id := chi.URLParam(r, "id")
	if !captureIDPattern.MatchString(id) {
		return nil, sql.ErrNoRows
	}
	var ts, ip, method, url string
	var status int
	var req, resp, final sql.NullString
	e := h.db.QueryRowContext(r.Context(), "SELECT timestamp,client_ip,method,url,status,request,response,final FROM http_captures WHERE id=?", id).Scan(&ts, &ip, &method, &url, &status, &req, &resp, &final)
	if e != nil {
		return nil, e
	}
	out := map[string]any{"id": id, "timestamp": ts, "client_ip": ip, "method": method, "url": url, "status": status}
	for name, v := range map[string]sql.NullString{"request": req, "response": resp, "final": final} {
		if v.Valid {
			var p capturedPart
			if e = json.Unmarshal([]byte(v.String), &p); e != nil {
				return nil, e
			}
			out[name] = p
		}
	}
	return out, nil
}
func (h *captureHandlers) detail(w http.ResponseWriter, r *http.Request) {
	out, e := h.load(r)
	if e == sql.ErrNoRows {
		writeError(w, 404, "capture not found")
		return
	}
	if e != nil {
		writeError(w, 500, "capture unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, out)
}
func (h *captureHandlers) body(w http.ResponseWriter, r *http.Request) {
	phase := chi.URLParam(r, "phase")
	if !validCapturePhase(phase) {
		writeError(w, 404, "phase not found")
		return
	}
	out, e := h.load(r)
	if e != nil {
		writeError(w, 404, "capture not found")
		return
	}
	part, ok := out[phase].(capturedPart)
	if !ok || part.Body.File == "" {
		writeError(w, 404, "body not captured")
		return
	}
	f, e := os.Open(filepath.Join(h.dir, part.Body.File))
	if e != nil {
		writeError(w, 404, "body expired or unavailable")
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("preview") != "1" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", part.Body.File))
		http.ServeContent(w, r, part.Body.File, time.Time{}, f)
		return
	}
	var source io.Reader = f
	var closeDecoded io.Closer
	encoding := strings.ToLower(strings.TrimSpace(part.Headers.Get("Content-Encoding")))
	decodeError := ""
	switch encoding {
	case "gzip":
		z, err := gzip.NewReader(f)
		if err != nil {
			decodeError = err.Error()
		} else {
			source = z
			closeDecoded = z
		}
	case "deflate":
		z, err := zlib.NewReader(f)
		if err != nil {
			f.Seek(0, io.SeekStart)
			raw := flate.NewReader(f)
			source = raw
			closeDecoded = raw
		} else {
			source = z
			closeDecoded = z
		}
	case "", "identity":
	default:
		decodeError = "unsupported content encoding: " + encoding
	}
	if closeDecoded != nil {
		defer closeDecoded.Close()
	}
	if decodeError != "" {
		f.Seek(0, io.SeekStart)
		source = f
	}
	const previewLimit = 256 << 10
	b, readErr := io.ReadAll(io.LimitReader(source, previewLimit+1))
	truncated := len(b) > previewLimit
	if truncated {
		b = b[:previewLimit]
	}
	if readErr != nil {
		decodeError = readErr.Error()
	}
	text := utf8.Valid(b) && !strings.ContainsRune(string(b), 0) && (encoding == "" || encoding == "identity" || decodeError == "")
	data := map[string]any{"bytes": len(b), "stored_bytes": part.Body.Bytes, "complete": part.Body.Complete, "preview_truncated": truncated, "content_encoding": encoding, "decode_error": decodeError}
	if text {
		data["format"] = "text"
		data["text"] = string(b)
	} else {
		data["format"] = "hex"
		data["text"] = hex.Dump(b)
	}
	writeOK(w, data)
}

// Retention also removes old orphaned spool files after a grace period, so
// a backend outage or dropped queue item cannot leak disk forever.
func (h *captureHandlers) cleanup() {
	h.mu.Lock()
	defer h.mu.Unlock()
	entries, e := os.ReadDir(h.dir)
	if e != nil {
		return
	}
	var total int64
	now := time.Now()
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".body") {
			continue
		}
		st, e := entry.Info()
		if e != nil || !st.Mode().IsRegular() {
			continue
		}
		name := entry.Name()
		id := strings.Split(name, "-")[0]
		var count int
		e = h.db.QueryRow("SELECT count(*) FROM http_captures WHERE id=?", id).Scan(&count)
		if e != nil {
			return
		}
		if count == 0 && now.Sub(st.ModTime()) > time.Hour {
			if os.Remove(filepath.Join(h.dir, name)) == nil {
				continue
			}
		}
		total += st.Size()
	}
	rows, e := h.db.Query("SELECT id,timestamp FROM http_captures ORDER BY timestamp ASC")
	if e != nil {
		return
	}
	type old struct{ id, ts string }
	var all []old
	for rows.Next() {
		var v old
		if rows.Scan(&v.id, &v.ts) == nil {
			all = append(all, v)
		}
	}
	rows.Close()
	cutoff := now.Add(-time.Duration(h.days) * 24 * time.Hour)
	for i, v := range all {
		ts, _ := time.Parse(time.RFC3339Nano, v.ts)
		if ts.After(cutoff) && total <= h.quota && len(all)-i <= 10000 {
			break
		}
		// Never remove a live transaction's files while its handler replays them.
		if now.Sub(ts) < time.Minute {
			continue
		}
		if _, e = h.db.Exec("DELETE FROM http_captures WHERE id=?", v.id); e != nil {
			log.Warn().Err(e).Msg("HTTP capture retention failed")
			return
		}
		for _, phase := range []string{"request", "response", "final"} {
			p := filepath.Join(h.dir, v.id+"-"+phase+".body")
			if st, e := os.Stat(p); e == nil {
				if os.Remove(p) == nil {
					total -= st.Size()
				}
			}
		}
	}
}
