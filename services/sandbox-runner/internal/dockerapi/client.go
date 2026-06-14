// Package dockerapi provides a minimal Docker Engine REST API client that
// speaks HTTP directly over the Docker Unix socket. It requires no external
// dependencies and works with any Go version, bypassing the module-version
// compatibility issues that affect github.com/docker/docker on Go 1.21+.
package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
)

const apiVersion = "v1.41"

// Client talks to the Docker Engine API over a Unix socket.
type Client struct {
	hc   *http.Client
	base string // e.g. "http://localhost/v1.41"
}

// NewClient returns a Client using $DOCKER_HOST (unix:// prefix) if set,
// otherwise /var/run/docker.sock.
func NewClient() *Client {
	socket := "/var/run/docker.sock"
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		socket = strings.TrimPrefix(h, "unix://")
	}
	return NewClientAt(socket)
}

// NewClientAt returns a Client dialling the given Unix socket path.
func NewClientAt(socketPath string) *Client {
	return &Client{
		hc: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
				},
			},
		},
		// The hostname is irrelevant for a Unix socket dial but must form a
		// valid URL so net/http can parse it.
		base: "http://localhost/" + apiVersion,
	}
}

// ─── internal helpers ─────────────────────────────────────────────────────────

// call makes a JSON API call. reqBody and respBody may be nil.
func (c *Client) call(ctx context.Context, method, path string, reqBody, respBody any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return &APIError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}

	if respBody != nil && resp.StatusCode != http.StatusNoContent {
		if err = json.NewDecoder(resp.Body).Decode(respBody); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// stream issues a GET and returns the raw response body. Caller must close it.
func (c *Client) stream(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, &APIError{Code: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return resp.Body, nil
}

// APIError is returned for HTTP 4xx/5xx responses from the Docker daemon.
type APIError struct {
	Code int
	Body string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker API %d: %s", e.Code, e.Body) }

// IsNotFound returns true when the error is a 404 from the Docker daemon.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == http.StatusNotFound
}
