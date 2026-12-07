package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// Host is a server that runs the WatchFor agent, as the API returns it.
type Host struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	// MonitorID is the monitor the host's alert rules, incidents and uptime
	// belong to: the ID to give a maintenance window or a status page
	// component.
	MonitorID *string `json:"monitor_id"`
	CreatedAt string  `json:"created_at"`
	// Token is the agent's token. The API returns it from CreateHost and
	// RotateHostToken only, and stores a hash of it.
	Token *string `json:"token"`

	// What the agent reports. For data sources only.
	HostID              *string  `json:"host_id"`
	Status              string   `json:"status"`
	LastSeenAt          *string  `json:"last_seen_at"`
	AgentVersion        *string  `json:"agent_version"`
	OS                  *string  `json:"os"`
	Kernel              *string  `json:"kernel"`
	Arch                *string  `json:"arch"`
	Tags                []string `json:"tags"`
	PushIntervalSeconds int64    `json:"push_interval_seconds"`
}

// HostCreate is the body of POST /hosts.
type HostCreate struct {
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
}

func hostPath(id string) string {
	return "/hosts/" + url.PathEscape(id)
}

// ListHosts returns the organization's hosts, newest first. status, when
// not empty, keeps only hosts in that liveness state (online, stale,
// offline, never).
func (c *Client) ListHosts(ctx context.Context, status string) ([]Host, error) {
	q := url.Values{}
	if status != "" {
		q.Set("status", status)
	}
	return listAll[Host](ctx, c, "/hosts", q)
}

// CreateHost adds a host and returns it with its agent token. When the
// request had to be repeated, the API answers the repeat without the token
// (it never stores one): Token is then nil and RotateHostToken issues a new
// one. A name another host of the organization has is a 409.
func (c *Client) CreateHost(ctx context.Context, in HostCreate, idempotencyKey string) (*Host, error) {
	var out Host
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/hosts",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetHost reads one host. The token is never part of it.
func (c *Client) GetHost(ctx context.Context, id string) (*Host, error) {
	var out Host
	if err := c.do(ctx, request{method: http.MethodGet, path: hostPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteHost removes a host: its token stops working, and its monitor,
// alert rules, incidents and metric history are deleted. A host that is
// already gone is not an error.
func (c *Client) DeleteHost(ctx context.Context, id string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: hostPath(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// RotateHostToken issues a new agent token for a host and returns the host
// with it. The old token stops working within a minute.
//
// A repeated request is answered without the token, so a rotation whose
// first answer was lost is done again, with a new key.
func (c *Client) RotateHostToken(ctx context.Context, id string) (*Host, error) {
	for range 2 {
		var out Host
		err := c.do(ctx, request{
			method:         http.MethodPost,
			path:           hostPath(id) + "/rotate-token",
			idempotencyKey: NewIdempotencyKey(),
			out:            &out,
		})
		if err != nil {
			return nil, err
		}
		if out.Token != nil && *out.Token != "" {
			return &out, nil
		}
	}
	return nil, errors.New("POST " + hostPath(id) + "/rotate-token: the API did not return the new token")
}
