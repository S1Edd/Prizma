package contact

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/mitre/gocat/output"
)

var (
	API_URL = "/beacon/data"
)

// API communicates through HTTP
type URL struct {
	name             string
	client           *http.Client
	upstreamDestAddr string
	userAgent        string
}

func init() {
	CommunicationChannels["URL"] = &URL{name: "URL"}
}

// GetInstructions sends a beacon and returns response.
func (u *URL) GetBeaconBytes(profile map[string]interface{}) []byte {
	data, err := json.Marshal(profile)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Cannot request beacon. Error with profile marshal: %s", err.Error()))
		return nil
	} else {
		address := fmt.Sprintf("%s%s", u.upstreamDestAddr, API_BEACON)
		return u.request(address, data)
	}
}

// Return the file bytes for the requested payload.
func (u *URL) GetPayloadBytes(profile map[string]interface{}, payload string) ([]byte, string) {
	var payloadBytes []byte
	var filename string
	platform := profile["platform"]
	if platform != nil {
		address := fmt.Sprintf("%s/file/download", u.upstreamDestAddr)
		req, err := http.NewRequest("POST", address, nil)
		if err != nil {
			output.VerbosePrint(fmt.Sprintf("[-] Failed to create HTTP request: %s", err.Error()))
			return nil, ""
		}
		req.Header.Set("file", payload)
		req.Header.Set("platform", platform.(string))
		req.Header.Set("paw", profile["paw"].(string))
		req.Header.Set("User-Agent", u.userAgent)
		resp, err := u.client.Do(req)
		if err != nil {
			output.VerbosePrint(fmt.Sprintf("[-] Error sending payload request: %s", err.Error()))
			return nil, ""
		}
		defer resp.Body.Close()
		if resp.StatusCode == ok {
			buf, err := io.ReadAll(resp.Body)
			if err != nil {
				output.VerbosePrint(fmt.Sprintf("[-] Error reading HTTP response: %s", err.Error()))
				return nil, ""
			}
			payloadBytes = buf
			if name_header, ok := resp.Header["Filename"]; ok {
				filename = filepath.Join(name_header[0])
			} else {
				output.VerbosePrint("[-] HTTP response missing Filename header.")
			}
		}
	}
	return payloadBytes, filename
}

// C2RequirementsMet determines if sandcat can use the selected comm channel
func (u *URL) C2RequirementsMet(profile map[string]interface{}, c2Config map[string]string) (bool, map[string]string) {
	output.VerbosePrint(fmt.Sprintf("Beacon API=%s", API_BEACON))
	http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}

	// Set user agent string if provided
	if providedUserAgent, ok := c2Config["httpUserAgent"]; ok && len(providedUserAgent) > 0 {
		u.userAgent = providedUserAgent
	}

	// Handle proxy gateway configuration.
	if proxyUrlStr, ok := c2Config["httpProxyGateway"]; ok && len(proxyUrlStr) > 0 {
		proxyUrl, err := url.Parse(proxyUrlStr)
		if err != nil {
			output.VerbosePrint(fmt.Sprintf("[!] Error - could not establish HTTP proxy requirements: %s", err.Error()))
			return false, nil
		}
		http.DefaultTransport.(*http.Transport).Proxy = http.ProxyURL(proxyUrl)
	}
	u.client = &http.Client{Transport: http.DefaultTransport}

	return true, nil
}

func (u *URL) SetUpstreamDestAddr(upstreamDestAddr string) {
	u.upstreamDestAddr = upstreamDestAddr
}

// SendExecutionResults will send the execution results to the upstream destination.
func (u *URL) SendExecutionResults(profile map[string]interface{}, result map[string]interface{}) {
	address := fmt.Sprintf("%s%s", u.upstreamDestAddr, API_BEACON)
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
		u.request(address, data)
	}
}

func (u *URL) GetName() string {
	return u.name
}

func (u *URL) UploadFileBytes(profile map[string]interface{}, uploadName string, data []byte) error {
	return nil
}

func (u *URL) SupportsContinuous() bool {
	return false
}

func (u *URL) request(address string, data []byte) []byte {
	query, err := url.Parse(address)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed parse address: %s", err.Error()))
		return nil
	}

	params := query.Query()

	params.Set("data", base64.RawURLEncoding.EncodeToString(data))

	req, err := http.NewRequest("POST", address, nil)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to create HTTP request: %s", err.Error()))
		return nil
	}
	req.Header.Set("User-Agent", u.userAgent)
	resp, err := u.client.Do(req)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to perform HTTP request: %s", err.Error()))
		return nil
	}
	defer resp.Body.Close()

	location, err := resp.Location()
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to read HTTP location response: %s", err.Error()))
		return nil
	}
	encoded := location.Query().Get("data")
	decodedData, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		output.VerbosePrint(fmt.Sprintf("[-] Failed to decode HTTP location response: %s", err.Error()))
		return nil
	}
	return decodedData
}
