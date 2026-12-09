package mailcowApi

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	// Upper bound for a single API response. Protects the exporter against
	// memory exhaustion by a misbehaving or malicious endpoint.
	maxResponseBytes = 64 << 20 // 64 MiB
	// Only this many bytes of a response body are ever included in errors/logs,
	// so API payloads (mail addresses etc.) do not end up in log files.
	maxBodyInError = 256
	requestTimeout = 30 * time.Second
)

type FloatStat struct {
	StatusCode int
	Value      float64
}

type BoolStat struct {
	Value bool
}

// Client for mailcow API
type MailcowApiClient struct {
	Scheme        string
	Host          string
	ApiKey        string
	ResponseTimes map[string]FloatStat
	ResponseSizes map[string]FloatStat
	Success       map[string]BoolStat
	httpClient    *http.Client
}

func NewMailcowApiClient(scheme string, host string, apiKey string) MailcowApiClient {
	return MailcowApiClient{
		Scheme:        scheme,
		Host:          host,
		ApiKey:        apiKey,
		ResponseSizes: map[string]FloatStat{},
		ResponseTimes: map[string]FloatStat{},
		Success:       map[string]BoolStat{},
		httpClient:    newHTTPClient(host),
	}
}

var sharedTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	t.ResponseHeaderTimeout = requestTimeout
	t.MaxIdleConnsPerHost = 4
	return t
}()

func newHTTPClient(host string) *http.Client {
	return &http.Client{
		Timeout:   requestTimeout,
		Transport: sharedTransport,
		// Go forwards custom headers such as X-Api-Key on redirects, even to
		// other hosts. Never follow a redirect that leaves the mailcow host or
		// downgrades to plain HTTP, otherwise the admin API key could leak.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return fmt.Errorf("refusing redirect to other host %q", req.URL.Host)
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing redirect from https to http")
			}
			return nil
		},
	}
}

func truncateForLog(body []byte) string {
	s := strings.ToValidUTF8(string(body), "?")
	if len(s) > maxBodyInError {
		return s[:maxBodyInError] + "…(truncated)"
	}
	return s
}

// GetRaw performs an authenticated GET request and returns the raw body.
func (api MailcowApiClient) GetRaw(endpoint string) ([]byte, error) {
	url := fmt.Sprintf("%s://%s/%s", api.Scheme, api.Host, endpoint)
	log.Print(url)

	client := api.httpClient
	if client == nil {
		client = newHTTPClient(api.Host)
	}

	request, err := http.NewRequest("GET", url, nil)
	if err != nil {
		api.Success[endpoint] = BoolStat{Value: false}
		return nil, fmt.Errorf("could not prepare API request to `%s`: %s", endpoint, err.Error())
	}
	request.Header.Set("X-Api-Key", api.ApiKey)
	request.Header.Set("Accept", "application/json")
	start := time.Now()

	response, err := client.Do(request)
	if err != nil {
		api.Success[endpoint] = BoolStat{Value: false}
		return nil, fmt.Errorf("could not execute API request to `%s`: %s", endpoint, err.Error())
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))

	// Metric collection about the API request
	api.ResponseTimes[endpoint] = FloatStat{
		StatusCode: response.StatusCode,
		Value:      float64(time.Since(start).Milliseconds()),
	}

	if err != nil {
		api.Success[endpoint] = BoolStat{Value: false}
		return nil, fmt.Errorf("could not read API response body from endpoint `%s`: %s", endpoint, err.Error())
	}
	if len(body) > maxResponseBytes {
		api.Success[endpoint] = BoolStat{Value: false}
		return nil, fmt.Errorf("API response from endpoint `%s` exceeds %d bytes", endpoint, maxResponseBytes)
	}

	api.ResponseSizes[endpoint] = FloatStat{
		StatusCode: response.StatusCode,
		Value:      float64(len(body)),
	}

	if response.StatusCode != http.StatusOK {
		api.Success[endpoint] = BoolStat{Value: false}
		return nil, fmt.Errorf("received %d response from endpoint `%s`: %s", response.StatusCode, endpoint, truncateForLog(body))
	}

	// mailcow answers authentication problems with HTTP 200 and an error object.
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"type"`) {
		var apiErr struct {
			Type string      `json:"type"`
			Msg  interface{} `json:"msg"`
		}
		if json.Unmarshal(body, &apiErr) == nil && (apiErr.Type == "error" || apiErr.Type == "danger") {
			api.Success[endpoint] = BoolStat{Value: false}
			return nil, fmt.Errorf("mailcow API returned an error for `%s`: %v", endpoint, apiErr.Msg)
		}
	}

	api.Success[endpoint] = BoolStat{Value: true}
	return body, nil
}

// Given an endpoint, this method will do the HTTP request
// with the correct authentication and unserialize the JSON
// response into a given target reference.
func (api MailcowApiClient) Get(endpoint string, target interface{}) error {
	body, err := api.GetRaw(endpoint)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(body, target); err != nil {
		api.Success[endpoint] = BoolStat{Value: false}
		return fmt.Errorf("could not parse JSON response from endpoint `%s`: %s (body: %s)", endpoint, err.Error(), truncateForLog(body))
	}

	api.Success[endpoint] = BoolStat{Value: true}
	return nil
}
