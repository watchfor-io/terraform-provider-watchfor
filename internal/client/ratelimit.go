package client

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// defaultRequestsPerMinute is the API's per-key limit on every plan that
	// does not say otherwise. The real limit is read from the X-RateLimit-Limit
	// response header and replaces this value after the first response.
	defaultRequestsPerMinute = 60

	// limitReserve is how many requests per minute are left unused, so that a
	// request the server counted a moment earlier than the client did never
	// pushes the key over its limit.
	limitReserve = 2

	// maxBurst caps how many requests may be sent back to back.
	maxBurst = 10

	// maxHeaderWait caps how long a "no requests remaining" header may pause
	// the client. The server's window is one minute.
	maxHeaderWait = 60 * time.Second
)

// limiter keeps the client under the API key's per-minute request limit.
//
// It is a token bucket sized so that burst + one minute of refill stays below
// the limit, which holds for a sliding one-minute window on the server. The
// limit itself and "the key has no requests left" are taken from the
// rate-limit headers of each response, so several processes sharing one key
// (parallel CI jobs, a plan next to an apply) slow each other down instead of
// collecting 429s.
type limiter struct {
	mu     sync.Mutex
	bucket *rate.Limiter
	// perMinute is the limit the bucket is sized for: the server's limit, or
	// ceiling when that is lower.
	perMinute int
	// serverLimit is the last limit the server reported (or the default).
	serverLimit int
	// ceiling is the user's own cap on requests per minute; 0 means none.
	ceiling      int
	blockedUntil time.Time

	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

func newLimiter(perMinute int) *limiter {
	l := &limiter{now: time.Now, sleep: sleepContext}
	l.configure(perMinute)
	return l
}

// bucketFor returns the refill rate and burst for a server limit of
// perMinute requests per minute.
func bucketFor(perMinute int) (rate.Limit, int) {
	if perMinute < 1 {
		perMinute = 1
	}
	burst := min(max(perMinute/6, 1), maxBurst)
	refill := perMinute - limitReserve - burst
	if refill < 1 {
		refill = 1
	}
	return rate.Limit(float64(refill) / 60.0), burst
}

// setCeiling caps the client below the server's limit (the provider's
// max_requests_per_minute). 0 removes the cap.
func (l *limiter) setCeiling(perMinute int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ceiling = perMinute
	l.configure(l.serverLimit)
}

// configure sets the bucket for a server limit. Callers hold l.mu, except
// during construction.
func (l *limiter) configure(serverLimit int) {
	l.serverLimit = serverLimit
	perMinute := serverLimit
	if l.ceiling > 0 && l.ceiling < perMinute {
		perMinute = l.ceiling
	}
	if l.bucket != nil && perMinute == l.perMinute {
		return
	}
	r, burst := bucketFor(perMinute)
	if l.bucket == nil {
		l.bucket = rate.NewLimiter(r, burst)
	} else {
		l.bucket.SetLimit(r)
		l.bucket.SetBurst(burst)
	}
	l.perMinute = perMinute
}

// wait blocks until the next request may be sent or ctx is done.
//
// The pause is checked again after the token arrives: while a request waited
// for its token, another response may have said that the key has nothing
// left (X-RateLimit-Remaining: 0, or a 429). Sending anyway only collects a
// 429, and every request that does so counts one of its few rate-limit
// waits; with -parallelism=10 on a key whose window is spent, that was up to
// ten 429s per window.
func (l *limiter) wait(ctx context.Context) error {
	tokenTaken := false
	for {
		l.mu.Lock()
		pause := l.blockedUntil.Sub(l.now())
		bucket := l.bucket
		l.mu.Unlock()
		if pause <= 0 {
			if tokenTaken {
				return nil
			}
			if err := bucket.Wait(ctx); err != nil {
				return err
			}
			tokenTaken = true
			continue
		}
		if err := l.sleep(ctx, pause); err != nil {
			return err
		}
	}
}

// observe updates the limiter from a response's rate-limit headers. Both the
// X-RateLimit-* and the IETF RateLimit-* families are understood; a response
// without them changes nothing.
func (l *limiter) observe(h http.Header) {
	limit, hasLimit := headerInt(h, "X-RateLimit-Limit", "RateLimit-Limit")
	remaining, hasRemaining := headerInt(h, "X-RateLimit-Remaining", "RateLimit-Remaining")
	reset, hasReset := headerInt(h, "X-RateLimit-Reset", "RateLimit-Reset")

	l.mu.Lock()
	defer l.mu.Unlock()
	if hasLimit && limit > 0 && limit != l.serverLimit {
		l.configure(limit)
	}
	if hasRemaining && remaining > 0 {
		l.drainToLocked(remaining - limitReserve)
	}
	if hasRemaining && remaining <= 0 {
		wait := maxHeaderWait
		if hasReset && reset > 0 && time.Duration(reset)*time.Second < wait {
			wait = time.Duration(reset) * time.Second
		}
		l.blockUntilLocked(l.now().Add(wait))
	}
}

// drainToLocked leaves the bucket with at most n tokens.
//
// The bucket of a new process is full, but the key's window on the server
// may still hold the requests of the command that ran a moment ago: a plan
// before an apply, two applies in a row, another job of the same pipeline.
// The server's count is the truth. Without this the first burst overshoots
// what is left of the window, the server answers 429 or "none remaining",
// and the client then sits out a whole window. Taking tokens away can only
// make the client slower, never faster, so it is safe whenever the server
// reports fewer requests remaining than the bucket holds.
func (l *limiter) drainToLocked(n int) {
	if n < 0 {
		n = 0
	}
	now := time.Now() // the bucket runs on the wall clock, as bucket.Wait does
	if excess := int(l.bucket.TokensAt(now)) - n; excess > 0 {
		l.bucket.ReserveN(now, excess)
	}
}

// block pauses every request of this limiter for d (a Retry-After).
func (l *limiter) block(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.blockUntilLocked(l.now().Add(d))
}

func (l *limiter) blockUntilLocked(t time.Time) {
	if t.After(l.blockedUntil) {
		l.blockedUntil = t
	}
}

func headerInt(h http.Header, names ...string) (int, bool) {
	for _, name := range names {
		if v := h.Get(name); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
