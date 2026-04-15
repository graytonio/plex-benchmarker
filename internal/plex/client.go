package plex

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Client is a thin HTTP wrapper around the Plex Media Server API.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a Client for the given host (e.g. "192.168.1.100:32400").
// token may be empty for unauthenticated local servers.
func NewClient(host, token string) *Client {
	return &Client{
		baseURL: "http://" + host,
		token:   token,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// BaseURL returns the scheme+host used for all requests.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// Get performs a GET request to the given path with optional query params.
func (c *Client) Get(path string, params url.Values) (*http.Response, error) {
	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	return c.Do(req)
}

// GetURL performs a GET request to an absolute URL (used for HLS segment URLs).
func (c *Client) GetURL(rawURL string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	return c.Do(req)
}

// Do executes an http.Request through the client's transport.
// The Plex auth token is added as a header if present, so callers that
// build requests manually (e.g. worker streaming loops) are authenticated
// without having to know about the token themselves.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if c.token != "" {
		req.Header.Set("X-Plex-Token", c.token)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	return c.httpClient.Do(req)
}
