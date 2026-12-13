package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-icap/icap"
)

func TestCaptureReplayPreservesBinaryAndLimit(t *testing.T) {
	for _, limit := range []string{"1024", "200000"} {
		t.Run(limit, func(t *testing.T) {
			t.Setenv("HTTP_CAPTURE_DIR", t.TempDir())
			t.Setenv("HTTP_CAPTURE_MAX_BODY_BYTES", limit)
			input := bytes.Repeat([]byte{0, 1, 255, 10, 13, 65}, 20000)
			body := io.NopCloser(bytes.NewReader(input))
			meta, done := captureSpool(newCaptureID(), "request", &body)
			defer done()
			got, e := io.ReadAll(body)
			if e != nil || !bytes.Equal(got, input) {
				t.Fatal("capture changed forwarded body", e)
			}
			saved, e := os.ReadFile(filepath.Join(captureDirectory(), meta["file"].(string)))
			if e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(saved, input[:len(saved)]) {
				t.Fatal("stored body is not original prefix")
			}
			if limit == "1024" && (len(saved) != 1024 || meta["complete"] != false) {
				t.Fatal("missing truncation", meta)
			}
			if limit == "200000" && (!bytes.Equal(saved, input) || meta["complete"] != true) {
				t.Fatal("missing full body", meta)
			}
		})
	}
}
func TestCaptureStorageFailurePreservesTraffic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "not-directory")
	if e := os.WriteFile(p, []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("HTTP_CAPTURE_DIR", p)
	body := io.NopCloser(strings.NewReader("still forwarded"))
	meta, done := captureSpool(newCaptureID(), "request", &body)
	defer done()
	b, _ := io.ReadAll(body)
	if string(b) != "still forwarded" || meta["state"] != "storage_error" {
		t.Fatal(meta, string(b))
	}
}
func TestCaptureReadsBeyondICAPPreview(t *testing.T) {
	t.Setenv("HTTP_CAPTURE_DIR", t.TempDir())
	original := strings.Repeat("preview-plus-tail", 10000)
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	result := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			result <- e
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		req, e := icap.ReadRequest(rw)
		if e != nil {
			result <- e
			return
		}
		meta, done := captureSpool(newCaptureID(), "request", &req.Request.Body)
		defer done()
		got, e := io.ReadAll(req.Request.Body)
		if e != nil || string(got) != original || meta["complete"] != true {
			result <- fmt.Errorf("preview lost tail: %v %v bytes=%d", e, meta, len(got))
			return
		}
		result <- nil
	}()
	conn, e := net.Dial("tcp", listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	hdr := fmt.Sprintf("POST http://example.test/echo HTTP/1.1\r\nHost: example.test\r\nContent-Length: %d\r\n\r\n", len(original))
	fmt.Fprintf(conn, "REQMOD icap://waf/waf ICAP/1.0\r\nHost: waf\r\nPreview: 4\r\nEncapsulated: req-hdr=0, req-body=%d\r\n\r\n%s4\r\n%s\r\n0\r\n\r\n", len(hdr), hdr, original[:4])
	reader := bufio.NewReader(conn)
	line, e := reader.ReadString('\n')
	if e != nil || !strings.Contains(line, "100 Continue") {
		t.Fatal("continuation missing", line, e)
	}
	reader.ReadString('\n')
	fmt.Fprintf(conn, "%x\r\n%s\r\n0\r\n\r\n", len(original)-4, original[4:])
	if e := <-result; e != nil {
		t.Fatal(e)
	}
}
func TestCaptureCorrelationDoesNotUseURL(t *testing.T) {
	a := &icap.Request{Method: "REQMOD", RemoteAddr: "192.0.2.1:1234", Header: textproto.MIMEHeader{"X-Spm-Transaction": {"101"}}}
	b := &icap.Request{Method: "REQMOD", RemoteAddr: "192.0.2.1:1235", Header: textproto.MIMEHeader{"X-Spm-Transaction": {"102"}}}
	first, _ := captureID(a)
	second, _ := captureID(b)
	a.Method = "RESPMOD"
	b.Method = "RESPMOD"
	gotB, okB := captureID(b)
	gotA, okA := captureID(a)
	if first == second || gotA != first || gotB != second || !okA || !okB {
		t.Fatal("transactions mixed")
	}
}
func TestCaptureCorrelationUsesSquidSharedID(t *testing.T) {
	id := newCaptureID()
	req := &icap.Request{Method: "RESPMOD", Header: textproto.MIMEHeader{"X-Spm-Capture-Id": {id}}}
	if got, linked := captureID(req); got != id || !linked {
		t.Fatalf("shared ID not linked: %q, %t", got, linked)
	}
	req.Header.Set("X-SPM-Capture-ID", "not-a-capture-id")
	if got, linked := captureID(req); got == "not-a-capture-id" || linked {
		t.Fatalf("invalid shared ID accepted: %q, %t", got, linked)
	}
}

func TestCaptureIncludesGeneratedBlockResponse(t *testing.T) {
	t.Setenv("HTTP_CAPTURE_DIR", t.TempDir())
	for len(captureQueue) > 0 {
		<-captureQueue
	}
	req := &icap.Request{Method: "REQMOD", Request: httptest.NewRequest("POST", "http://example.test/p?q=hello", strings.NewReader("request-data"))}
	req.Request.Header.Add("X-Repeat", "one")
	req.Request.Header.Add("X-Repeat", "two")
	w := &mockResponseWriter{}
	serveCaptured(w, req, func(w icap.ResponseWriter, r *icap.Request) {
		w.WriteHeader(200, &http.Response{StatusCode: 403, Header: http.Header{"Content-Type": {"text/plain"}}}, true)
		w.Write([]byte("blocked-body"))
	})
	event := <-captureQueue
	final := <-captureQueue
	if w.Header().Get("X-SPM-Capture-ID") != event["id"] {
		t.Fatal("ICAP response missing the access-log capture ID")
	}
	if event["id"] != final["id"] || final["phase"] != "final" {
		t.Fatal(event, final)
	}
	p := event["part"].(map[string]interface{})
	if p["url"] != "http://example.test/p?q=hello" || len(p["headers"].(http.Header).Values("X-Repeat")) != 2 {
		t.Fatal(p)
	}
	b, e := os.ReadFile(filepath.Join(captureDirectory(), final["part"].(map[string]interface{})["body"].(map[string]interface{})["file"].(string)))
	if e != nil || string(b) != "blocked-body" {
		t.Fatal(e, string(b))
	}
}

func TestCaptureGeneratedWAFBlockHasActualBody(t *testing.T) {
	t.Setenv("HTTP_CAPTURE_DIR", t.TempDir())
	for len(captureQueue) > 0 {
		<-captureQueue
	}
	req := &icap.Request{Method: "REQMOD", Request: httptest.NewRequest("GET", "http://example.test/blocked", nil)}
	w := &mockResponseWriter{}
	serveCaptured(w, req, func(w icap.ResponseWriter, _ *icap.Request) { sendBlockResponse(w, "TEST_BLOCK", 10, "test-event") })
	if !strings.Contains(w.body.String(), "Request blocked by WAF") {
		t.Fatal("block response declared a body but did not write it")
	}
	<-captureQueue
	event := <-captureQueue
	part := event["part"].(map[string]interface{})
	body := part["body"].(map[string]interface{})
	saved, e := os.ReadFile(filepath.Join(captureDirectory(), body["file"].(string)))
	if e != nil || !bytes.Equal(saved, w.body.Bytes()) {
		t.Fatal("captured block page differs from sent body", e)
	}
}
