package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-icap/icap"
)

// Bodies are spooled to a dedicated volume, never into the notification queue.
// The backend gets only metadata. Capture limits never limit forwarded traffic.
var captureQueue = make(chan map[string]interface{}, 256)
var captureLost atomic.Uint64
var captureFailed = map[string]*atomic.Int64{
	"network": new(atomic.Int64), "rejected": new(atomic.Int64),
	"server_error": new(atomic.Int64), "no_credential": new(atomic.Int64),
	"rate_limited": new(atomic.Int64),
}
var capturePending = struct {
	sync.Mutex
	entries map[string]captureLink
}{entries: make(map[string]captureLink)}

type captureLink struct {
	id string
	at time.Time
}

func captureEnabled() bool { return os.Getenv("HTTP_CAPTURE_ENABLED") != "0" }
func captureDirectory() string {
	if p := os.Getenv("HTTP_CAPTURE_DIR"); p != "" {
		return p
	}
	return "/var/lib/spm-capture"
}
func captureLimit() int64 {
	if n, e := strconv.ParseInt(os.Getenv("HTTP_CAPTURE_MAX_BODY_BYTES"), 10, 64); e == nil && n > 0 {
		return n
	}
	return 64 << 20
}
func newCaptureID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func captureWorker() {
	for e := range captureQueue {
		deliverBackend("/api/internal/http-capture", e, captureFailed)
	}
}
func queueCapture(id, phase, client string, part map[string]interface{}) {
	if id == "" {
		return
	}
	e := map[string]interface{}{"id": id, "phase": phase, "client_ip": client, "part": part}
	select {
	case captureQueue <- e:
	default:
		captureLost.Add(1)
		log.Print("HTTP capture metadata queue full")
	}
}
func captureID(req *icap.Request) (string, bool) {
	// Squid shares the REQMOD capture ID with RESPMOD through the master
	// transaction metadata, so both phases appear in one exchange.
	if req.Method == "RESPMOD" {
		shared := req.Header.Get("X-SPM-Capture-ID")
		if len(shared) == 32 {
			if _, err := hex.DecodeString(shared); err == nil {
				return shared, true
			}
		}
	}
	key := req.Header.Get("X-SPM-Transaction")
	if key == "" {
		return newCaptureID(), false
	}
	host, _, _ := net.SplitHostPort(req.RemoteAddr)
	key = host + "\x00" + key
	capturePending.Lock()
	defer capturePending.Unlock()
	now := time.Now()
	if req.Method == "RESPMOD" {
		if v, ok := capturePending.entries[key]; ok {
			delete(capturePending.entries, key)
			if now.Sub(v.at) < 30*time.Minute {
				return v.id, true
			}
		}
		return newCaptureID(), false
	}
	if len(capturePending.entries) >= 10000 {
		for k, v := range capturePending.entries {
			if now.Sub(v.at) > 30*time.Minute {
				delete(capturePending.entries, k)
			}
		}
	}
	id := newCaptureID()
	if len(capturePending.entries) < 10000 {
		capturePending.entries[key] = captureLink{id, now}
	}
	return id, true
}
func captureHeaders(h http.Header, host string, length int64, transfer []string) http.Header {
	out := h.Clone()
	if out == nil {
		out = make(http.Header)
	}
	if host != "" {
		out.Set("Host", host)
	}
	if length >= 0 && out.Get("Content-Length") == "" {
		out.Set("Content-Length", strconv.FormatInt(length, 10))
	}
	if len(transfer) > 0 {
		out["Transfer-Encoding"] = append([]string(nil), transfer...)
	}
	return out
}
func captureRequestPart(r *http.Request) map[string]interface{} {
	if r == nil {
		return map[string]interface{}{}
	}
	u := ""
	if r.URL != nil {
		u = r.URL.String()
	}
	return map[string]interface{}{"method": r.Method, "url": u, "protocol": r.Proto,
		"headers": captureHeaders(r.Header, r.Host, r.ContentLength, r.TransferEncoding), "origin": "client"}
}
func captureResponsePart(r *http.Response, origin string) map[string]interface{} {
	return map[string]interface{}{"status": r.StatusCode, "protocol": r.Proto,
		"headers": captureHeaders(r.Header, "", r.ContentLength, r.TransferEncoding), "origin": origin}
}

// Spool a bounded prefix, then replay it followed by the unread tail. Reading
// through go-icap's Body negotiates 100 Continue when a preview has more data.
func captureSpool(id, phase string, body *io.ReadCloser) (map[string]interface{}, func()) {
	meta := map[string]interface{}{"state": "empty", "bytes": int64(0), "complete": true}
	noop := func() {}
	if *body == nil || *body == http.NoBody {
		return meta, noop
	}
	dir := captureDirectory()
	if e := os.MkdirAll(dir, 0700); e != nil {
		meta["state"] = "storage_error"
		meta["complete"] = false
		return meta, noop
	}
	name := id + "-" + phase + ".body"
	f, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0640)
	if e != nil {
		meta["state"] = "storage_error"
		meta["complete"] = false
		return meta, noop
	}
	original := *body
	var unwritten []byte
	var n int64
	buf := make([]byte, 32*1024)
	limit := captureLimit()
	for n < limit {
		size := int64(len(buf))
		if size > limit-n {
			size = limit - n
		}
		count, re := original.Read(buf[:size])
		if count > 0 {
			wrote, we := f.Write(buf[:count])
			n += int64(wrote)
			if we != nil || wrote != count {
				unwritten = append([]byte(nil), buf[wrote:count]...)
				meta["state"] = "storage_error"
				meta["complete"] = false
				break
			}
		}
		if re != nil {
			if re != io.EOF {
				meta["state"] = "read_error"
				meta["complete"] = false
			}
			break
		}
	}
	if _, se := f.Seek(0, io.SeekStart); se != nil {
		f.Close()
		panic("capture replay seek failed")
	}
	meta["bytes"] = n
	meta["file"] = name
	if n > 0 && meta["state"] == "empty" {
		meta["state"] = "stored"
	}
	if n == limit {
		meta["complete"] = false
		meta["truncated"] = true
	}
	replay := &captureReplay{Reader: io.MultiReader(io.LimitReader(f, n), bytes.NewReader(unwritten), original), file: f, original: original}
	*body = replay
	return meta, func() { replay.Close() }
}

type captureWriter struct {
	icap.ResponseWriter
	id, client string
	request    *icap.Request
	generated  map[string]interface{}
	file       *os.File
	bytes      int64
	failed     bool
}

func (c *captureWriter) WriteHeader(code int, msg interface{}, hasBody bool) {
	if r, ok := msg.(*http.Response); ok && (c.request.Method == "REQMOD" || r != c.request.Response) {
		c.generated = captureResponsePart(r, "waf")
		if hasBody {
			name := c.id + "-final.body"
			f, e := os.OpenFile(filepath.Join(captureDirectory(), name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
			if e == nil {
				c.file = f
				c.generated["body"] = map[string]interface{}{"file": name}
			} else {
				c.failed = true
			}
		}
	}
	c.ResponseWriter.WriteHeader(code, msg, hasBody)
}
func (c *captureWriter) Write(b []byte) (int, error) {
	n, e := c.ResponseWriter.Write(b)
	if c.file != nil && !c.failed {
		remaining := captureLimit() - c.bytes
		k := int64(n)
		if k > remaining {
			k = remaining
		}
		if k > 0 {
			m, se := c.file.Write(b[:k])
			c.bytes += int64(m)
			if se != nil {
				c.failed = true
			}
		}
	}
	return n, e
}
func (c *captureWriter) finish() {
	if c.generated == nil {
		return
	}
	body := map[string]interface{}{"state": "empty", "bytes": c.bytes, "complete": true}
	if c.file != nil {
		name := filepath.Base(c.file.Name())
		if e := c.file.Close(); e != nil {
			c.failed = true
		}
		body["file"] = name
		body["state"] = "stored"
		if c.bytes >= captureLimit() {
			body["complete"] = false
			body["truncated"] = true
		}
	}
	if c.failed {
		body["state"] = "storage_error"
		body["complete"] = false
	}
	c.generated["body"] = body
	queueCapture(c.id, "final", c.client, c.generated)
}

func serveCaptured(w icap.ResponseWriter, r *icap.Request, handler func(icap.ResponseWriter, *icap.Request)) {
	if !captureEnabled() {
		handler(w, r)
		return
	}
	id, linked := captureID(r)
	if id == "" {
		handler(w, r)
		return
	}
	client := clientIPFrom(r)
	phase := "request"
	var part map[string]interface{}
	var body *io.ReadCloser
	if r.Method == "REQMOD" && r.Request != nil {
		part = captureRequestPart(r.Request)
		body = &r.Request.Body
	} else if r.Method == "RESPMOD" && r.Response != nil {
		phase = "response"
		part = captureResponsePart(r.Response, "upstream")
		body = &r.Response.Body
		if r.Request != nil {
			part["method"] = r.Request.Method
			if r.Request.URL != nil {
				part["url"] = r.Request.URL.String()
			}
		}
	} else {
		handler(w, r)
		return
	}
	meta, closeReplay := captureSpool(id, phase, body)
	defer closeReplay()
	if b, ok := meta["bytes"].(int64); ok {
		length := int64(-1)
		if phase == "request" {
			length = r.Request.ContentLength
		} else {
			length = r.Response.ContentLength
		}
		if length == b && meta["state"] != "read_error" && meta["state"] != "storage_error" {
			meta["complete"] = true
			meta["truncated"] = false
		}
	}
	part["body"] = meta
	part["linked"] = linked
	queueCapture(id, phase, client, part)
	// Squid records this ICAP-only header in the access log.
	w.Header().Set("X-SPM-Capture-ID", id)
	cw := &captureWriter{ResponseWriter: w, id: id, client: client, request: r}
	defer cw.finish()
	handler(cw, r)
}
func writeCaptureMetrics(w http.ResponseWriter) {
	fmt.Fprintf(w, "# TYPE waf_http_capture_dropped_total counter\nwaf_http_capture_dropped_total %d\n", captureLost.Load())
	for reason, n := range captureFailed {
		fmt.Fprintf(w, "waf_http_capture_delivery_failed_total{reason=%q} %d\n", reason, n.Load())
	}
}

type captureReplay struct {
	io.Reader
	file     *os.File
	original io.ReadCloser
	once     sync.Once
}

func (r *captureReplay) Close() error {
	var err error
	r.once.Do(func() { err = r.file.Close(); r.original.Close() })
	return err
}
