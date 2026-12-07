package catalog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// FetchLatest downloads the catalog with a JSON Schema per config field
// (?include=schema). While the API at source does not serve that form yet
// (it answers 400 for the parameter), it downloads the plain catalog
// instead; withSchemas says which one came back.
func FetchLatest(ctx context.Context, source string) (data []byte, withSchemas bool, err error) {
	data, err = Fetch(ctx, source+"?include=schema")
	if err == nil {
		return data, true, nil
	}
	var status *statusError
	if !errors.As(err, &status) || status.code != http.StatusBadRequest {
		return nil, false, err
	}
	data, err = Fetch(ctx, source)
	return data, false, err
}

// statusError is a non-200 answer.
type statusError struct {
	url  string
	code int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d", e.url, e.code)
}

// Fetch downloads a catalog document from source (normally SourceURL). The
// provider itself never calls it; the snapshot generator and the staleness
// test do.
func Fetch(ctx context.Context, source string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// source is the public catalog endpoint or a maintainer's override of
	// it (WATCHFOR_CATALOG_URL); this code never runs inside the provider.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil) //nolint:gosec // see above
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "terraform-provider-watchfor/catalog")
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // see above
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{url: source, code: resp.StatusCode}
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}
