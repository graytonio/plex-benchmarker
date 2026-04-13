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
	if c.token != "" {
		req.Header.Set("X-Plex-Token", c.token)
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
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.httpClient.Do(req)
}
