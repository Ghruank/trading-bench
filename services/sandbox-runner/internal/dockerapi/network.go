package dockerapi

import (
	"context"
	"encoding/json"
	"net/url"
)

// NetworkExists reports whether a Docker network with the given name exists.
func (c *Client) NetworkExists(ctx context.Context, name string) (bool, error) {
	// The filters query parameter expects a JSON-encoded map.
	filter, _ := json.Marshal(map[string][]string{"name": {name}})
	path := "/networks?filters=" + url.QueryEscape(string(filter))

	var nets []NetworkSummary
	if err := c.call(ctx, "GET", path, nil, &nets); err != nil {
		return false, err
	}
	// The filter is a substring match, so check for an exact name hit.
	for _, n := range nets {
		if n.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// NetworkCreate creates a bridge network with the given name.
func (c *Client) NetworkCreate(ctx context.Context, name string) error {
	req := NetworkCreateRequest{Name: name, Driver: "bridge"}
	var resp NetworkCreateResponse
	return c.call(ctx, "POST", "/networks/create", req, &resp)
}

// EnsureNetwork creates the network if it does not already exist.
func (c *Client) EnsureNetwork(ctx context.Context, name string) error {
	exists, err := c.NetworkExists(ctx, name)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return c.NetworkCreate(ctx, name)
}
