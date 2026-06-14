package dockerapi

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// ContainerCreate creates a container with the given name and spec.
func (c *Client) ContainerCreate(ctx context.Context, name string, spec ContainerSpec) (ContainerCreateResponse, error) {
	path := "/containers/create"
	if name != "" {
		path += "?name=" + url.QueryEscape(name)
	}
	var resp ContainerCreateResponse
	if err := c.call(ctx, "POST", path, spec, &resp); err != nil {
		return ContainerCreateResponse{}, err
	}
	return resp, nil
}

// ContainerStart starts the container with the given ID.
func (c *Client) ContainerStart(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/containers/"+id+"/start", nil, nil)
}

// ContainerWait blocks until the container exits and returns its exit code.
// Use condition "not-running" to wait for stop or "removed" to wait for removal.
func (c *Client) ContainerWait(ctx context.Context, id, condition string) (int64, error) {
	var resp ContainerWaitResponse
	if err := c.call(ctx, "POST",
		"/containers/"+id+"/wait?condition="+url.QueryEscape(condition),
		nil, &resp,
	); err != nil {
		return 0, err
	}
	return resp.StatusCode, nil
}

// ContainerLogs returns the combined stdout+stderr of the container as a string.
// Docker uses a multiplexed framing protocol; this function demultiplexes it.
func (c *Client) ContainerLogs(ctx context.Context, id string) (string, error) {
	rc, err := c.stream(ctx, "/containers/"+id+"/logs?stdout=1&stderr=1")
	if err != nil {
		return "", fmt.Errorf("container logs: %w", err)
	}
	defer rc.Close()
	return demuxLogs(rc)
}

// ContainerStop sends SIGTERM (then SIGKILL after t seconds) to the container.
func (c *Client) ContainerStop(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/containers/"+id+"/stop?t=10", nil, nil)
}

// ContainerRemove force-removes the container (running or stopped).
func (c *Client) ContainerRemove(ctx context.Context, id string) error {
	return c.call(ctx, "DELETE", "/containers/"+id+"?force=1", nil, nil)
}

// ── Docker multiplexed log stream ─────────────────────────────────────────────
//
// Docker streams container logs in frames. Each frame starts with an 8-byte
// header:
//   byte 0:   stream type (1=stdout, 2=stderr)
//   bytes 1–3: zeros (reserved)
//   bytes 4–7: big-endian uint32, payload size in bytes
// followed by exactly that many bytes of payload.

func demuxLogs(r io.Reader) (string, error) {
	var sb strings.Builder
	hdr := make([]byte, 8)
	for {
		_, err := io.ReadFull(r, hdr)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return sb.String(), fmt.Errorf("read log header: %w", err)
		}
		size := binary.BigEndian.Uint32(hdr[4:])
		if size == 0 {
			continue
		}
		payload := make([]byte, size)
		if _, err = io.ReadFull(r, payload); err != nil {
			return sb.String(), fmt.Errorf("read log payload: %w", err)
		}
		sb.Write(payload)
	}
	return sb.String(), nil
}
