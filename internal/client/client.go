// Package client is the HTTP client for the WatchFor REST API
// (https://watchfor.io/docs/api).
//
// It owns everything that is the same for every endpoint: authentication,
// the User-Agent, rate limiting, retries, idempotency keys, cursor
// pagination, the error envelope and logging. Resource code calls the typed
// methods (monitors.go, alert_rules.go, …) and never builds requests itself.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	// DefaultBaseURL is the production API.
	DefaultBaseURL = "https://watchfor.io/api/v1"

	// ScopeRead is the scope of a key that can only read.
	ScopeRead = "read"
	// ScopeWrite is the scope of a key that can read and change.
	ScopeWrite = "write"

	headerIdempotencyKey = "Idempotency-Key"
	headerOrganization   = "X-WatchFor-Organization"

	// maxResponseBytes bounds how much of a response body is read.
	maxResponseBytes = 16 << 20

	defaultRequestTimeout = 60 * time.Second
	defaultMaxRetries     = 3
	// maxRateLimitWait is how long one call waits, in total, for 429
	// responses to end: two of the API's one-minute windows, and a little.
	maxRateLimitWait = 150 * time.Second
	// rateLimitFloorMax caps the shortest wait after repeated 429s.
	rateLimitFloorMax = 30 * time.Second
	// maxRetryAfter is the longest Retry-After the client honors; a longer
	// one is returned to the caller as an error.
	maxRetryAfter = 2 * time.Minute

	backoffBase = 500 * time.Millisecond
	backoffMax  = 20 * time.Second
)

// apiKeyPattern matches WatchFor API keys wherever they appear in a log line.
var apiKeyPattern = regexp.MustCompile(`wf_[a-z]+_[0-9a-fA-F]{8,}`)

// Config configures a Client.
type Config struct {
	// BaseURL is the API root, e.g. https://watchfor.io/api/v1. Empty means
	// DefaultBaseURL. It must be https, except for loopback hosts.
	BaseURL string
	// APIKey is the Bearer credential (an API key or an OAuth access token).
	APIKey string
	// OrganizationID is sent as X-WatchFor-Organization when set. OAuth
	// tokens use it to pick the organization to act on.
	OrganizationID string
	// UserAgent is sent with every request.
	UserAgent string
	// HTTPClient overrides the transport (tests). TLS verification is never
	// disabled by this package.
	HTTPClient *http.Client
	// MaxRetries is the number of retries after a failed attempt (5xx or a
	// transport error). Nil means the default (3); 0 disables retries.
	MaxRetries *int
	// RequestsPerMinute caps the client below the API key's own limit, for
	// keys shared with other tools. Zero means no cap: the client follows the
	// limit the API reports.
	RequestsPerMinute int
	// Timeout bounds one HTTP request. Zero means the default (60 s).
	Timeout time.Duration
	// BulkRead answers reads of monitors and alert rules from batched
	// requests and caches them for the life of the client (see bulk.go):
	// BulkAuto, BulkOrganization or BulkByID. The provider turns it on: its
	// client lives for one Terraform command. Leave it off (BulkOff, the
	// zero value) for a long-lived client that must see every change.
	BulkRead BulkReadMode
}

// Client is a WatchFor API client. It is safe for concurrent use.
type Client struct {
	baseURL    *url.URL
	apiKey     string
	orgID      string
	userAgent  string
	http       *http.Client
	maxRetries int
	session    *session
	// bulk is nil when Config.BulkRead is BulkOff.
	bulk *bulkReader

	// Test hooks.
	sleep   func(ctx context.Context, d time.Duration) error
	backoff func(retry int) time.Duration
}

// session is the state shared by every Client of one credential in this
// process: the rate limiter and the identity the credential resolved to.
// Terraform configures a provider several times per command (and the
// acceptance tests run every command in one process); sharing the limiter is
// what keeps all of them together under the key's limit.
type session struct {
	limiter *limiter
	// bulk is whether the API supports bulk reads: bulkUnknown until the
	// first attempt.
	bulk atomic.Int32
	// requests counts the HTTP requests sent, retries included.
	requests atomic.Int64

	mu       sync.Mutex
	identity *Identity
}

var (
	sessionsMu sync.Mutex
	sessions   = map[string]*session{}
)

func sessionFor(baseURL, apiKey, orgID string) *session {
	sum := sha256.Sum256([]byte(baseURL + "\x00" + apiKey + "\x00" + orgID))
	key := hex.EncodeToString(sum[:])
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	s, ok := sessions[key]
	if !ok {
		s = &session{limiter: newLimiter(defaultRequestsPerMinute)}
		sessions[key] = s
	}
	return s
}

// New returns a Client for cfg.
func New(cfg Config) (*Client, error) {
	raw := cfg.BaseURL
	if raw == "" {
		raw = DefaultBaseURL
	}
	base, err := ParseBaseURL(raw)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("an API key is required")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = defaultRequestTimeout
		}
		httpClient = &http.Client{Timeout: timeout, CheckRedirect: refuseRedirects}
	}
	maxRetries := defaultMaxRetries
	if cfg.MaxRetries != nil {
		maxRetries = max(*cfg.MaxRetries, 0)
	}
	userAgent := cfg.UserAgent
	if userAgent == "" {
		userAgent = "terraform-provider-watchfor"
	}
	sess := sessionFor(base.String(), cfg.APIKey, cfg.OrganizationID)
	sess.limiter.setCeiling(max(cfg.RequestsPerMinute, 0))
	c := &Client{
		baseURL:    base,
		apiKey:     cfg.APIKey,
		orgID:      cfg.OrganizationID,
		userAgent:  userAgent,
		http:       httpClient,
		maxRetries: maxRetries,
		session:    sess,
		sleep:      sleepContext,
		backoff:    defaultBackoff,
	}
	switch cfg.BulkRead {
	case BulkOff:
	case BulkAuto, BulkOrganization, BulkByID:
		c.bulk = newBulkReader(c, cfg.BulkRead)
	default:
		return nil, fmt.Errorf("unknown bulk read mode %q", cfg.BulkRead)
	}
	return c, nil
}

// RequestCount returns how many HTTP requests have been sent with this
// client's credential in this process, retries included. Tests use it to
// measure what an operation costs.
func (c *Client) RequestCount() int64 {
	return c.session.requests.Load()
}

// ParseBaseURL validates an API base URL: absolute, https (http only for a
// loopback host, for local development and tests), no credentials, query or
// fragment. A trailing slash is dropped.
func ParseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("base URL is not a valid URL: %w", err)
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("base URL must be absolute, e.g. " + DefaultBaseURL)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return nil, errors.New("base URL must use https (http is accepted only for localhost)")
		}
	default:
		return nil, errors.New("base URL must use https")
	}
	if u.User != nil {
		return nil, errors.New("base URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base URL must not contain a query string or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

// refuseRedirects stops the HTTP client from following a redirect: the
// redirect response is returned as it is and becomes an APIError. Go's
// client would follow it with the Authorization header to the same host
// over plain http, and to a subdomain; an API key goes to base_url and
// nowhere else.
func refuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewIdempotencyKey returns a random key for the Idempotency-Key header.
// Generate one per logical create and reuse it for every attempt, so a retry
// after a lost response replays the first result instead of creating twice.
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms.
		panic(fmt.Sprintf("client: reading random bytes: %v", err))
	}
	return "tf-" + hex.EncodeToString(b[:])
}

// maskSecrets returns a context whose tflog output never contains apiKey or
// anything shaped like a WatchFor API key.
func maskSecrets(ctx context.Context, apiKey string) context.Context {
	ctx = tflog.MaskAllFieldValuesStrings(ctx, apiKey)
	ctx = tflog.MaskMessageStrings(ctx, apiKey)
	ctx = tflog.MaskAllFieldValuesRegexes(ctx, apiKeyPattern)
	ctx = tflog.MaskMessageRegexes(ctx, apiKeyPattern)
	return ctx
}

// request describes one API call.
type request struct {
	method string
	// path is relative to the base URL and starts with "/".
	path  string
	query url.Values
	// body is marshaled as JSON when non-nil.
	body any
	// idempotencyKey is sent as Idempotency-Key. A POST is retried only when
	// it has one.
	idempotencyKey string
	// out receives the decoded 2xx response body when non-nil.
	out any
	// tokenWaited is how long the caller waited for the rate limiter before
	// it built the request (a read by id collects the reads that arrived
	// meanwhile). The first attempt does not wait again; retries do.
	tokenWaited time.Duration
	tokenTaken  bool
}

// do sends req and decodes the response. It waits for the rate limiter,
// retries what is safe to retry and turns error responses into *APIError.
func (c *Client) do(ctx context.Context, req request) error {
	if req.method != http.MethodGet && c.knownScope() == ScopeRead {
		return &ReadOnlyKeyError{Method: req.method, Path: req.path}
	}

	// The key must never reach a log sink, whatever a caller logs with this
	// context later.
	ctx = maskSecrets(ctx, c.apiKey)

	var payload []byte
	if req.body != nil {
		var err error
		if payload, err = json.Marshal(req.body); err != nil {
			return fmt.Errorf("%s %s: encoding request body: %w", req.method, req.path, err)
		}
	}
	target := c.baseURL.JoinPath(req.path)
	if len(req.query) > 0 {
		target.RawQuery = req.query.Encode()
	}

	retries, rateLimitWaits := 0, 0
	var rateLimited time.Duration // waited for 429s so far
	for attempt := 1; ; attempt++ {
		queued := time.Now()
		if attempt == 1 && req.tokenTaken {
			queued = queued.Add(-req.tokenWaited)
		} else if err := c.session.limiter.wait(ctx); err != nil {
			if attempt == 1 {
				// Canceled (Ctrl-C, a timeout) while it waited its turn:
				// the request never left, so nothing was changed.
				return fmt.Errorf("%s %s: not sent (stopped while waiting for the API rate limit; nothing was changed): %w", req.method, req.path, err)
			}
			return fmt.Errorf("%s %s: %w", req.method, req.path, err)
		}

		// A write that is on the wire is finished, whatever happens to ctx.
		// Terraform cancels the context of every running operation on the
		// first Ctrl-C and then waits for them. Dropping the connection at
		// that moment does not undo the write on the server; it only loses
		// the answer, and with it the object's place in the state: the next
		// apply would create it a second time. The HTTP client's own
		// timeout still bounds the request.
		sendCtx := ctx
		if req.method != http.MethodGet {
			sendCtx = context.WithoutCancel(ctx)
		}
		start := time.Now()
		c.session.requests.Add(1)
		status, header, body, err := c.send(sendCtx, req, target.String(), payload)
		fields := map[string]any{
			"method":      req.method,
			"path":        req.path,
			"attempt":     attempt,
			"duration_ms": time.Since(start).Milliseconds(),
			// How long this attempt waited for the rate limiter before it
			// was sent. In a large apply this, not the API, is where the
			// time goes; the log is the only place that shows it.
			"wait_ms": start.Sub(queued).Milliseconds(),
		}
		if len(req.query) > 0 {
			// Filters, IDs, cursors and page sizes: nothing secret, except
			// an email address (a member looked up by email), which is
			// personal data and stays out of the log.
			fields["query"] = loggableQuery(req.query)
		}
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("%s %s: %w", req.method, req.path, ctx.Err())
			}
			fields["error"] = err.Error()
			if c.retryable(req) && retries < c.maxRetries {
				retries++
				tflog.Debug(ctx, "WatchFor API request failed, retrying", fields)
				if err := c.sleep(ctx, c.backoff(retries)); err != nil {
					return fmt.Errorf("%s %s: %w", req.method, req.path, err)
				}
				continue
			}
			tflog.Debug(ctx, "WatchFor API request failed", fields)
			return fmt.Errorf("%s %s: %w", req.method, req.path, err)
		}

		c.session.limiter.observe(header)
		fields["status"] = status
		if v := header.Get("X-RateLimit-Remaining"); v != "" {
			fields["ratelimit_remaining"] = v
		}
		tflog.Debug(ctx, "WatchFor API request", fields)

		if status >= 200 && status < 300 {
			return decodeBody(req, body)
		}

		apiErr := newAPIError(req, status, header, body)
		switch {
		case status == http.StatusTooManyRequests && apiErr.NextAllowedAt != "":
			// A budget of the plan (immediate checks), not the request rate
			// limit: the key may go on, and waiting minutes for this one
			// operation is the caller's decision.
			return apiErr
		case status == http.StatusTooManyRequests:
			// The request was not processed, so every method is safe to repeat.
			wait := apiErr.RetryAfter
			if wait > maxRetryAfter {
				return apiErr
			}
			// The hint is not to be trusted twice. When a key's window is
			// full, the API has answered "retry in a second" for as long as
			// no slot was free; a command that started right after another
			// one had used the key up then failed within seconds. Every
			// further 429 of a call at least doubles the wait.
			if floor := rateLimitFloor(rateLimitWaits); wait < floor {
				wait = floor
			}
			if rateLimited+wait > maxRateLimitWait {
				return apiErr
			}
			rateLimitWaits++
			rateLimited += wait
			c.session.limiter.block(wait)
			continue
		case busyConflict(apiErr) && retries < c.maxRetries:
			// Another change of the organization is being saved. Nothing
			// was written, so every method is safe to repeat, when the API
			// says.
			retries++
			if err := c.sleep(ctx, apiErr.RetryAfter); err != nil {
				return fmt.Errorf("%s %s: %w", req.method, req.path, err)
			}
			continue
		case retryableStatus(status) && c.retryable(req) && retries < c.maxRetries,
			inProgressConflict(req, apiErr) && retries < c.maxRetries:
			retries++
			if err := c.sleep(ctx, c.backoff(retries)); err != nil {
				return fmt.Errorf("%s %s: %w", req.method, req.path, err)
			}
			continue
		}
		return apiErr
	}
}

// send performs one HTTP round trip and returns the status, headers and body.
func (c *Client) send(ctx context.Context, req request, target string, payload []byte) (int, http.Header, []byte, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.method, target, body)
	if err != nil {
		return 0, nil, nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", c.userAgent)
	if payload != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if c.orgID != "" {
		httpReq.Header.Set(headerOrganization, c.orgID)
	}
	if req.idempotencyKey != "" {
		httpReq.Header.Set(headerIdempotencyKey, req.idempotencyKey)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		// *url.Error includes the URL but never headers; the key is not in it.
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("reading response body: %w", err)
	}
	if len(data) > maxResponseBytes {
		return 0, nil, nil, fmt.Errorf("response body exceeds %d bytes", maxResponseBytes)
	}
	return resp.StatusCode, resp.Header, data, nil
}

// retryable reports whether req may be sent again after a 5xx or a transport
// error, i.e. after a failure that leaves it unknown whether the server
// applied it.
//
// GET, PUT and DELETE are idempotent by definition. PATCH is idempotent in
// this API: it sets fields and merges config, so repeating one yields the
// same stored object. A POST creates something and is repeated only under an
// Idempotency-Key, which makes the server replay the first result.
func (c *Client) retryable(req request) bool {
	switch req.method {
	case http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	case http.MethodPost:
		return req.idempotencyKey != ""
	default:
		return false
	}
}

func retryableStatus(status int) bool {
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// withoutRetries returns a client that sends a request once. It shares
// everything with c, the rate limiter included, and still waits out a 429:
// a rate-limited request was not processed.
func (c *Client) withoutRetries() *Client {
	once := *c
	once.maxRetries = 0
	return &once
}

// inProgressConflict reports whether the 409 means "the first attempt with
// this Idempotency-Key is still running" — the one conflict worth waiting
// out, because the replay of its result follows.
func inProgressConflict(req request, apiErr *APIError) bool {
	return req.idempotencyKey != "" &&
		apiErr.StatusCode == http.StatusConflict &&
		strings.Contains(apiErr.Message, "still in progress")
}

// rateLimitFloor is the shortest wait after the n-th 429 of a call in a
// row (n from 0): 1 s, 2 s, 4 s, … up to rateLimitFloorMax.
func rateLimitFloor(n int) time.Duration {
	if n >= 5 {
		return rateLimitFloorMax
	}
	return time.Second << n
}

// busyConflict reports whether the 409 means "another change is being
// saved right now": the write waited for a lock and gave up without writing
// anything. The API marks it with a Retry-After header, which no other
// conflict has.
func busyConflict(apiErr *APIError) bool {
	return apiErr.StatusCode == http.StatusConflict && apiErr.RetryAfter > 0 && apiErr.RetryAfter <= maxRetryAfter
}

func decodeBody(req request, body []byte) error {
	if req.out == nil {
		return nil
	}
	if err := json.Unmarshal(body, req.out); err != nil {
		return fmt.Errorf("%s %s: decoding response: %w", req.method, req.path, err)
	}
	return nil
}

func newAPIError(req request, status int, header http.Header, body []byte) *APIError {
	apiErr := &APIError{
		StatusCode: status,
		Method:     req.method,
		Path:       req.path,
		RetryAfter: retryAfter(header),
	}
	var envelope struct {
		Error struct {
			Code          string `json:"code"`
			Message       string `json:"message"`
			NextAllowedAt string `json:"next_allowed_at"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && envelope.Error.Message != "" {
		apiErr.Code = envelope.Error.Code
		apiErr.Message = envelope.Error.Message
		apiErr.NextAllowedAt = envelope.Error.NextAllowedAt
		return apiErr
	}
	if status >= 300 && status < 400 {
		// Redirects are not followed (refuseRedirects).
		where := "another address"
		if loc, err := url.Parse(header.Get("Location")); err == nil && loc.Host != "" {
			where = loc.Scheme + "://" + loc.Host + loc.Path
		}
		apiErr.Message = "the server redirected the request to " + where + ". Redirects are not followed, so that the API key is sent only to base_url; " +
			"set base_url (WATCHFOR_API_URL) to the address of the API itself"
		return apiErr
	}
	// Not the API's envelope (a proxy or load balancer answered). Its body is
	// not shown: it can be an HTML page and is of no use in a diagnostic.
	apiErr.Message = "unexpected response from the server (no WatchFor error body)"
	return apiErr
}

// retryAfter parses Retry-After, which the API sends in seconds; the HTTP
// date form is accepted as well.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// defaultBackoff is exponential backoff with full jitter: a random delay
// between half of and the whole step, the step doubling from backoffBase up
// to backoffMax.
func defaultBackoff(retry int) time.Duration {
	if retry < 1 {
		retry = 1
	}
	step := time.Duration(float64(backoffBase) * math.Pow(2, float64(retry-1)))
	if step > backoffMax {
		step = backoffMax
	}
	half := step / 2
	return half + time.Duration(mathrand.Int64N(int64(half)+1)) //nolint:gosec // jitter, not a secret
}

// loggableQuery is the query string for the request log, with the values of
// parameters that identify a person replaced.
func loggableQuery(q url.Values) string {
	if q.Has("email") {
		redacted := url.Values{}
		for k, v := range q {
			redacted[k] = v
		}
		redacted.Set("email", "redacted")
		return redacted.Encode()
	}
	return q.Encode()
}
