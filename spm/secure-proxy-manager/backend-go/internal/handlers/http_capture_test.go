package handlers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appMW "github.com/fabriziosalmi/secure-proxy-manager/backend-go/internal/middleware"
	"github.com/go-chi/chi/v5"
)

func TestHTTPCaptureAuthenticatedRoundTrip(t *testing.T) {
	db, svc, cfg, cleanup := setupTestDB(t)
	defer cleanup()
	dir := t.TempDir()
	t.Setenv("HTTP_CAPTURE_DIR", dir)
	cfg.AlertToken = "capture-service-test-token"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	router := chi.NewRouter()
	if e := RegisterHTTPCapture(ctx, router, db, cfg, appMW.Auth(svc)); e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("a", 32)
	var compressed bytes.Buffer
	z := gzip.NewWriter(&compressed)
	z.Write([]byte("{\"hello\":\"world\"}"))
	z.Close()
	file := id + "-response.body"
	if e := os.WriteFile(filepath.Join(dir, file), compressed.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	event := map[string]any{"id": id, "phase": "response", "client_ip": "192.0.2.1", "part": capturedPart{
		Method: "GET", URL: "http://example.test/a?token=value", Status: 200, Origin: "upstream",
		Headers: http.Header{"Content-Encoding": {"gzip"}, "Set-Cookie": {"a=1", "b=2"}},
		Body:    capturedBody{State: "stored", File: file, Bytes: int64(compressed.Len()), Complete: true},
	}}
	payload, _ := json.Marshal(event)
	call := func(method, path, credential string, body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, body)
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/internal/http-capture", "", bytes.NewReader(payload)); w.Code != 401 {
		t.Fatal("unauthenticated ingest", w.Code)
	}
	if w := call("POST", "/api/internal/http-capture", cfg.AlertToken, bytes.NewReader(payload)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/http-captures", cfg.AlertToken, nil); w.Code != 401 {
		t.Fatal("service token reached admin route", w.Code)
	}
	token, e := svc.IssueJWT("admin")
	if e != nil {
		t.Fatal(e)
	}
	if w := call("GET", "/api/http-captures?q=token%3Dvalue", token, nil); w.Code != 200 || !strings.Contains(w.Body.String(), id) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/http-captures/"+id, token, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "\"a=1\",\"b=2\"") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/http-captures/"+id+"/body/response?preview=1", token, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "world") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/http-captures/"+id+"/body/response", token, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), compressed.Bytes()) {
		t.Fatal("download changed gzip bytes", w.Code)
	}
	event["part"] = capturedPart{Body: capturedBody{File: "../../proxy_manager.db"}}
	bad, _ := json.Marshal(event)
	if w := call("POST", "/api/internal/http-capture", cfg.AlertToken, bytes.NewReader(bad)); w.Code != 400 {
		t.Fatal("path escape accepted", w.Code)
	}
}
func TestHTTPCaptureRetention(t *testing.T) {
	db, _, _, cleanup := setupTestDB(t)
	defer cleanup()
	dir := t.TempDir()
	t.Setenv("HTTP_CAPTURE_DIR", dir)
	// Use Register to create the schema, then cancel the background worker.
	ctx, cancel := context.WithCancel(context.Background())
	_, _, cfg, cleanup2 := setupTestDB(t)
	defer cleanup2()
	if e := RegisterHTTPCapture(ctx, chi.NewRouter(), db, cfg, func(h http.Handler) http.Handler { return h }); e != nil {
		t.Fatal(e)
	}
	cancel()
	h := &captureHandlers{db: db, dir: dir, quota: 1 << 20, days: 7}
	old := strings.Repeat("b", 32)
	recent := strings.Repeat("c", 32)
	for id, ts := range map[string]time.Time{old: time.Now().Add(-8 * 24 * time.Hour), recent: time.Now()} {
		stamp := ts.UTC().Format(time.RFC3339Nano)
		if _, e := db.Exec("INSERT INTO http_captures(id,timestamp,updated_at) VALUES(?,?,?)", id, stamp, stamp); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, id+"-request.body"), []byte("test"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	h.cleanup()
	if _, e := os.Stat(filepath.Join(dir, old+"-request.body")); !os.IsNotExist(e) {
		t.Fatal("expired body retained", e)
	}
	if _, e := os.Stat(filepath.Join(dir, recent+"-request.body")); e != nil {
		t.Fatal("live body removed", e)
	}
}
