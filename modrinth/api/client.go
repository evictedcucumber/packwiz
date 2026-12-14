// Package api is a minimal client for the parts of the Modrinth API
// (https://docs.modrinth.com/api) that packwiz needs.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	defaultBaseURL   = "https://api.modrinth.com/v2/"
	defaultUserAgent = "evictedcucumber/packwiz"
)

// requestTimeout bounds a whole request, body included, as the transport's
// timeouts stop only at the response headers.
var requestTimeout = 60 * time.Second

// maxResponseSize caps how much of a response is read: the API's answers are small.
var maxResponseSize int64 = 32 << 20

// Client manages communication with the Modrinth API.
type Client struct {
	client *http.Client

	// BaseURL for API requests. Must always be set with a trailing slash.
	BaseURL *url.URL

	// UserAgent used when communicating with the Modrinth API.
	UserAgent string

	Projects *ProjectsService
	Versions *VersionsService
}

// NewClient returns a new Modrinth API client. If httpClient is nil,
// http.DefaultClient is used.
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	baseURL, _ := url.Parse(defaultBaseURL)

	c := &Client{
		client:    httpClient,
		BaseURL:   baseURL,
		UserAgent: defaultUserAgent,
	}
	c.Projects = &ProjectsService{client: c}
	c.Versions = &VersionsService{client: c}
	return c
}

// newRequest creates an API request. urlStr is resolved relative to the
// client's BaseURL, and should be specified without a preceding slash.
func (c *Client) newRequest(method string, urlStr string) (*http.Request, error) {
	u, err := c.BaseURL.Parse(urlStr)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(method, u.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}

	return req, nil
}

// do sends an API request and JSON-decodes the response body into v.
func (c *Client) do(req *http.Request, v interface{}) error {
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	defer cancel()
	resp, err := c.client.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		errResp := &ErrorResponse{StatusCode: resp.StatusCode}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
		if readErr == nil {
			// Best-effort decode; fall back to a bare status-code error below
			// if the body isn't the expected JSON error shape.
			_ = json.Unmarshal(data, errResp)
		}
		return errResp
	}

	if v != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(v)
	}
	return nil
}

// ErrorResponse is returned when the Modrinth API responds with a non-2xx
// status code.
type ErrorResponse struct {
	StatusCode  int
	ErrorType   string `json:"error"`
	Description string `json:"description"`
}

func (e *ErrorResponse) Error() string {
	if e.ErrorType == "" && e.Description == "" {
		return fmt.Sprintf("modrinth API returned status %d", e.StatusCode)
	}
	return fmt.Sprintf("modrinth API returned status %d: %s - %s", e.StatusCode, e.ErrorType, e.Description)
}

// pathID escapes an ID or slug for use as one path segment. It refuses the
// empty string and dot segments, which would change which route is requested.
func pathID(id string) (string, error) {
	if id == "" || id == "." || id == ".." {
		return "", errors.New("invalid Modrinth ID " + fmt.Sprintf("%q", id))
	}
	return url.PathEscape(id), nil
}
