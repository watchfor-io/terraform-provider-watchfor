package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

const (
	// pageSize is the largest page the API serves.
	pageSize = 100
	// maxPages stops a list that never ends (a server bug) from looping.
	maxPages = 1000
)

// page is the list envelope: {"object":"list","data":[…],"has_more":…,
// "next_cursor":…}. Lists the API does not page omit next_cursor and always
// say has_more: false.
type page[T any] struct {
	Data       []T     `json:"data"`
	HasMore    bool    `json:"has_more"`
	NextCursor *string `json:"next_cursor"`
}

// listAll reads every page of a cursor-paginated list.
func listAll[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", strconv.Itoa(pageSize))

	var all []T
	for range maxPages {
		var p page[T]
		if err := c.do(ctx, request{method: http.MethodGet, path: path, query: q, out: &p}); err != nil {
			return nil, err
		}
		all = append(all, p.Data...)
		if !p.HasMore {
			return all, nil
		}
		if p.NextCursor == nil || *p.NextCursor == "" {
			return nil, errors.New("GET " + path + ": the API reported more results without a cursor")
		}
		q.Set("cursor", *p.NextCursor)
	}
	return nil, errors.New("GET " + path + ": the list did not end after " + strconv.Itoa(maxPages) + " pages")
}

// listUnpaged reads a list the API returns whole (no limit or cursor
// parameters; sending them is a 400).
func listUnpaged[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	var p page[T]
	if err := c.do(ctx, request{method: http.MethodGet, path: path, out: &p}); err != nil {
		return nil, err
	}
	return p.Data, nil
}
