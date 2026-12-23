package mlai

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultBaseURL     = "https://code.ml.ai"
	ClientSurface      = "laptop"
	ClientVersion      = "0.3.66"
	ProtocolVersion    = "1"
	EngineUserAgent    = "mlai-engine/1 (+https://ml.ai)"
	DeviceUserAgent    = "node"
	DeviceAcceptLang   = "*"
	DeviceFetchMode    = "cors"
	DeviceEncoding     = "gzip, deflate"
	defaultHTTPTimeout = 45 * time.Second
	maxBodyBytes       = 1 << 20
)

const (
	clientsPath     = "/api/clients"
	laptopPath      = "/api/laptop"
	clientsAuthPath = "/clients/auth"
)

type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

type Client struct {
	http    Doer
	baseURL string
}

func NewClient(doer Doer) *Client {
	if doer == nil {
		doer = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &Client{http: doer, baseURL: DefaultBaseURL}
}

func (c *Client) WithBaseURL(base string) *Client {
	if c == nil {
		return c
	}
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	if trimmed == "" {
		return c
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil {
		return c
	}
	if parsed.Scheme != "https" && !isLoopbackHost(parsed.Hostname()) {
		return c
	}
	c.baseURL = trimmed
	return c
}

func (c *Client) BaseURL() string {
	if c == nil || c.baseURL == "" {
		return DefaultBaseURL
	}
	return c.baseURL
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func (c *Client) AuthorizeURL(state, challenge, label, port string) string {
	query := url.Values{}
	query.Set("state", state)
	query.Set("challenge", challenge)
	query.Set("surface", ClientSurface)
	if trimmedPort := strings.TrimSpace(port); trimmedPort != "" {
		query.Set("port", trimmedPort)
	}
	if trimmedLabel := strings.TrimSpace(label); trimmedLabel != "" {
		query.Set("label", trimmedLabel)
	}
	return c.BaseURL() + clientsAuthPath + "?" + query.Encode()
}
