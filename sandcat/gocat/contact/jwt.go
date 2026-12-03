package contact

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mitre/gocat/output"
)

var (
	API_BEACON_JWT = "/beacon/jwt"
)

var (
	secretKey = []byte("SiEdd")
)

type JWT struct {
	name             string
	client           *http.Client
	upstreamDestAddr string
	userAgent        string
}

func init() {
	CommunicationChannels["JWT"] = &JWT{name: "JWT"}
}

// GetInstructions sends a beacon and returns response.
func (j *JWT) GetBeaconBytes(profile map[string]interface{}) []byte {
	profileCopy := make(map[string]interface{})
	for k, v := range profile {
		profileCopy[k] = v
	}
	address := fmt.Sprintf("%s%s", j.upstreamDestAddr, API_BEACON_JWT)
	return j.request(address, profileCopy)

}

// Return the file bytes for the requested payload.
func (j *JWT) GetPayloadBytes(profile map[string]interface{}, payload string) ([]byte, string) {
	var payloadBytes []byte
	var filename string
	platform := profile["platform"]
	if platform != nil {
		address := fmt.Sprintf("%s/file/download", j.upstreamDestAddr)
		req, err := http.NewRequest("POST", address, nil)
		if err != nil {
			output.VerbosePrint(fmt.Sprintf("[-] Failed to create HTTP request: %s", err.Error()))
			return nil, ""
		}
		req.Header.Set("file", payload)
		req.Header.Set("platform", platform.(string))
		req.Header.Set("paw", profile["paw"].(string))
		req.Header.Set("User-Agent", j.userAgent)
		resp, err := j.client.Do(req)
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
func (j *JWT) C2RequirementsMet(profile map[string]interface{}, c2Config map[string]string) (bool, map[string]string) {
	output.VerbosePrint(fmt.Sprintf("Beacon API=%s", API_BEACON_JWT))
	http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}

	// Set user agent string if provided
	if providedUserAgent, ok := c2Config["httpUserAgent"]; ok && len(providedUserAgent) > 0 {
		j.userAgent = providedUserAgent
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
	j.client = &http.Client{
		Transport: http.DefaultTransport,
		Timeout:   10 * time.Second,
	}

	return true, nil
}

func (j *JWT) SetUpstreamDestAddr(upstreamDestAddr string) {
	j.upstreamDestAddr = upstreamDestAddr
}

// SendExecutionResults will send the execution results to the upstream destination.
func (j *JWT) SendExecutionResults(profile map[string]interface{}, result map[string]interface{}) {
	address := fmt.Sprintf("%s%s", j.upstreamDestAddr, API_BEACON_JWT)
	profileCopy := make(map[string]interface{})
	for k, v := range profile {
		profileCopy[k] = v
	}
	results := make([]map[string]interface{}, 1)
	results[0] = result
	profileCopy["results"] = results

	j.request(address, profileCopy)

}

func (j *JWT) GetName() string {
	return j.name
}

func (j *JWT) SupportsContinuous() bool {
	return false
}

func (j *JWT) UploadFileBytes(profile map[string]interface{}, uploadName string, data []byte) error {
	return errors.New("file upload is disabled")
}

func (j *JWT) request(address string, profile map[string]interface{}) []byte {
	req, err := http.NewRequest("POST", address, nil)
	if err != nil {
		return nil
	}

	token, err := createJWT(profile, secretKey)
	if err != nil {
		return nil
	}

	req.Header.Set("User-Agent", j.userAgent)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := j.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	auth := resp.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return nil
	}
	claims, err := parseJWT(strings.TrimPrefix(auth, "Bearer "))
	if err != nil {
		return nil
	}

	response, ok := claims["profile"].(map[string]interface{})
	if !ok {
		return nil
	}
	// processBeacon() ожидает JSON-байты ответа CALDERA.
	data, err := json.Marshal(response)
	if err != nil {
		return nil
	}
	return data
}

func createJWT(profile map[string]interface{}, key []byte) (string, error) {
	claims := jwt.MapClaims{
		"profile": profile,
		"iat":     time.Now().Unix(),
		"exp":     time.Now().Add(time.Hour).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

func parseJWT(respToken string) (jwt.MapClaims, error) {

	token, err := jwt.Parse(respToken, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return secretKey, nil
	})
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}

	return claims, nil
}
