package contact

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mitre/gocat/output"
)

type WebSocket struct {
	name             string
	upstreamDestAddr string
	userAgent        string

	dialer *websocket.Dialer
	conn   *websocket.Conn
	mu     sync.Mutex
}

const (
	API_BEACON_WS = "/ws"
)

func (w *WebSocket) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.conn == nil {
		return nil
	}

	err := w.conn.Close()
	w.conn = nil

	return err
}

func init() {
	CommunicationChannels["WS"] = &WebSocket{name: "WS"}
}

func (w *WebSocket) GetName() string {
	return "websocket"
}

func (w *WebSocket) SetUpstreamDestAddr(rawaddr string) {
	addr, err := httpToWS(rawaddr)
	if err != nil {
		output.VerbosePrint(
			"[!] Proxy URL must include scheme and host",
		)
	}
	w.upstreamDestAddr = addr
}

func (w *WebSocket) SupportsContinuous() bool {
	return true
}

func (w *WebSocket) C2RequirementsMet(profile map[string]interface{}, config map[string]string) (bool, map[string]string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 20 * time.Second

	headers := http.Header{}
	if userAgent := config["httpUserAgent"]; userAgent != "" {
		headers.Set("User-Agent", userAgent)
	}

	dialer.TLSClientConfig = &tls.Config{
		InsecureSkipVerify: true,
	}

	if proxyStr := config["httpProxyGateway"]; proxyStr != "" {
		proxyURL, err := url.Parse(proxyStr)
		if err != nil {
			output.VerbosePrint(fmt.Sprintf(
				"[!] Invalid proxy URL: %s", err,
			))
			return false, nil
		}
		if proxyURL.Scheme == "" || proxyURL.Host == "" {
			output.VerbosePrint(
				"[!] Proxy URL must include scheme and host",
			)
			return false, nil
		}

		dialer.Proxy = http.ProxyURL(proxyURL)
	}
	address := fmt.Sprintf("%s%s", w.upstreamDestAddr, API_BEACON_WS)
	conn, resp, err := dialer.Dial(address, headers)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(resp.Body)
			output.VerbosePrint(fmt.Sprintf(
				"[!] WebSocket failed (%s): %s | HTTP %d | Body: %s",
				address, err, resp.StatusCode, string(body),
			))
		} else {
			output.VerbosePrint(fmt.Sprintf(
				"[!] WebSocket failed (%s): %s", address, err,
			))
		}
		return false, nil
	}

	w.conn = conn
	return true, nil
}

func (w *WebSocket) GetBeaconBytes(profile map[string]interface{}) []byte {
	data, err := json.Marshal(profile)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Cannot request beacon. Error with profile marshal: %s", err.Error()))
		return nil
	} else {
		address := fmt.Sprintf("%s%s", w.upstreamDestAddr, API_BEACON_WS)
		return w.write(address, data)
	}
}

func (w *WebSocket) SendExecutionResults(profile map[string]interface{}, result map[string]interface{}) {
	address := fmt.Sprintf("%s%s", w.upstreamDestAddr, API_BEACON_WS)
	profileCopy := make(map[string]interface{})
	for k, v := range profile {
		profileCopy[k] = v
	}
	results := make([]map[string]interface{}, 1)
	results[0] = result
	profileCopy["results"] = results
	data, err := json.Marshal(profileCopy)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Cannot send results. Error with profile marshal: %s", err.Error()))
	} else {
		w.write(address, data)
	}
}

func (w *WebSocket) GetPayloadBytes(profile map[string]interface{}, payload string) ([]byte, string) {
	return nil, ""
}

func (w *WebSocket) UploadFileBytes(profile map[string]interface{}, uploadName string, data []byte) error {
	return nil
}

func (w *WebSocket) write(address string, data []byte) []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	encodedData := []byte(base64.StdEncoding.EncodeToString(data))
	var err error

	if err := w.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil
	}

	err = w.conn.WriteMessage(websocket.TextMessage, encodedData)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to send WebSocket message: %s", err.Error()))
		w.conn.Close()
		w.conn = nil
		return nil
	}
	_, response, err := w.conn.ReadMessage()
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to read WebSocket response: %s", err.Error()))
		w.conn.Close()
		w.conn = nil
		return nil
	}
	decodedData := make([]byte, base64.StdEncoding.DecodedLen(len(response)))
	n, err := base64.StdEncoding.Decode(decodedData, response)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to decode base64 response: %s", err.Error()))
		return nil
	}
	decodedData = decodedData[:n]
	return decodedData
}

func httpToWS(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}

	return u.String(), nil
}
