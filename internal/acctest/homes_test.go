package acctest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The cleanup of a test must not leave a home behind because the key's
// request budget is used up at that moment.
func TestDeleteHomeWaitsOutTheRateLimit(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests++; requests == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv(EnvAPIURL, server.URL)
	t.Setenv(EnvAPIKey, "test")
	if err := DeleteHome(context.Background(), "x"); err != nil || requests != 2 {
		t.Errorf("DeleteHome: %v after %d requests, want no error after 2", err, requests)
	}
}
