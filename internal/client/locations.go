package client

import "context"

// Location is a probe location monitors can be checked from.
type Location struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	City        *string `json:"city"`
	Region      string  `json:"region"`
	Country     string  `json:"country"`
	CountryCode string  `json:"country_code"`
	// Browser locations run real-browser checks (Core Web Vitals, browser
	// checks, page integrity in browser mode). A browser location given to
	// any other monitor type is replaced by its city's monitoring location.
	Browser      bool     `json:"browser"`
	Capabilities []string `json:"capabilities"`
}

// ListLocations returns every active probe location. The API returns this
// list whole.
func (c *Client) ListLocations(ctx context.Context) ([]Location, error) {
	return listUnpaged[Location](ctx, c, "/locations")
}
