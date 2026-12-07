package client

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// A token bucket lets burst + refill*window requests through any window. For
// the server's one-minute window that sum must stay under the key's limit.
func TestBucketStaysUnderTheLimit(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{1, 2, 5, 10, 30, 60, 120, 600, 100000} {
		refill, burst := bucketFor(limit)
		perWindow := float64(burst) + float64(refill)*60
		if limit >= 10 && perWindow > float64(limit-limitReserve)+0.001 {
			t.Errorf("limit %d: up to %.1f requests per minute, want at most %d", limit, perWindow, limit-limitReserve)
		}
		if burst < 1 || burst > maxBurst || refill <= 0 {
			t.Errorf("limit %d: burst %d refill %v", limit, burst, refill)
		}
	}
	if refill, burst := bucketFor(60); burst != 10 || refill != rate.Limit(48.0/60.0) {
		t.Errorf("limit 60: burst %d refill %v, want burst 10 and 48 per minute", burst, refill)
	}
}

func TestLimiterAdoptsTheServerLimit(t *testing.T) {
	t.Parallel()
	l := newLimiter(defaultRequestsPerMinute)
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "600")
	h.Set("X-RateLimit-Remaining", "599")
	h.Set("X-RateLimit-Reset", "60")
	l.observe(h)
	if l.perMinute != 600 {
		t.Fatalf("perMinute = %d, want 600", l.perMinute)
	}
	if got, want := l.bucket.Limit(), rate.Limit(588.0/60.0); got != want {
		t.Errorf("refill = %v, want %v", got, want)
	}
	if !l.blockedUntil.IsZero() {
		t.Error("a response with requests remaining paused the limiter")
	}

	// Headers that are missing or not numbers change nothing.
	l.observe(http.Header{"X-Ratelimit-Limit": {"lots"}})
	if l.perMinute != 600 {
		t.Errorf("perMinute = %d after a malformed header", l.perMinute)
	}
}

func TestLimiterCeiling(t *testing.T) {
	t.Parallel()
	l := newLimiter(defaultRequestsPerMinute)
	l.setCeiling(20)
	if l.perMinute != 20 {
		t.Fatalf("perMinute = %d, want the ceiling 20", l.perMinute)
	}
	// A higher server limit does not lift the ceiling…
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "600")
	h.Set("X-RateLimit-Remaining", "599")
	l.observe(h)
	if l.perMinute != 20 {
		t.Errorf("perMinute = %d after the server reported 600, want 20", l.perMinute)
	}
	// …a lower one wins…
	h.Set("X-RateLimit-Limit", "10")
	l.observe(h)
	if l.perMinute != 10 {
		t.Errorf("perMinute = %d after the server reported 10, want 10", l.perMinute)
	}
	// …and without a ceiling the server limit applies.
	l.setCeiling(0)
	if l.perMinute != 10 {
		t.Errorf("perMinute = %d without a ceiling, want the server's 10", l.perMinute)
	}
}

// A new process starts with a full burst. When the server says that less of
// the key's window is left than that (a command ran a moment ago), the
// bucket gives the difference up instead of spending it and collecting 429s.
func TestLimiterGivesUpTokensTheServerNoLongerHas(t *testing.T) {
	t.Parallel()
	header := func(remaining string) http.Header {
		h := http.Header{}
		h.Set("X-RateLimit-Limit", "60")
		h.Set("X-RateLimit-Remaining", remaining)
		h.Set("X-RateLimit-Reset", "60")
		return h
	}
	tokens := func(l *limiter) int { return int(l.bucket.TokensAt(time.Now())) }

	// Plenty left: the burst stays.
	l := newLimiter(defaultRequestsPerMinute)
	l.observe(header("59"))
	if got := tokens(l); got != 10 {
		t.Errorf("tokens = %d with 59 remaining, want the full burst of 10", got)
	}

	// 6 left, 2 of them kept in reserve: 4 requests may go at once.
	l = newLimiter(defaultRequestsPerMinute)
	l.observe(header("6"))
	if got := tokens(l); got != 4 {
		t.Errorf("tokens = %d with 6 remaining, want 4", got)
	}
	// The same answer again takes nothing more away.
	l.observe(header("6"))
	if got := tokens(l); got != 4 {
		t.Errorf("tokens = %d after the same header twice, want 4", got)
	}

	// Fewer left than the reserve: nothing goes out ahead of the refill.
	l = newLimiter(defaultRequestsPerMinute)
	l.observe(header("1"))
	if got := tokens(l); got != 0 {
		t.Errorf("tokens = %d with 1 remaining, want 0", got)
	}
	if !l.blockedUntil.IsZero() {
		t.Error("a response with a request remaining paused the limiter")
	}
	// The refill still runs: the next request waits for one token, not for a window.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := l.wait(ctx); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("waited %v for one token at 48 per minute, want about 1.25 s", waited)
	}
}

func TestLimiterWaitsOutABlock(t *testing.T) {
	t.Parallel()
	l := newLimiter(defaultRequestsPerMinute)
	now := time.Unix(1_700_000_000, 0)
	var slept time.Duration
	l.now = func() time.Time { return now }
	l.sleep = func(_ context.Context, d time.Duration) error {
		slept += d
		now = now.Add(d)
		return nil
	}
	l.block(5 * time.Second)
	l.block(2 * time.Second) // a shorter block never shortens a longer one
	if err := l.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if slept != 5*time.Second {
		t.Errorf("slept %v, want 5s", slept)
	}
}

// A request that is already waiting for its token when a response says the
// key's window is spent must wait out that pause too, not go out into a 429.
func TestLimiterWaitHonoursABlockThatArrivesWhileWaitingForAToken(t *testing.T) {
	t.Parallel()
	l := newLimiter(defaultRequestsPerMinute)
	l.mu.Lock()
	l.drainToLocked(0) // the next token is about 1.25 s away (48 per minute)
	l.mu.Unlock()

	var mu sync.Mutex
	var slept time.Duration
	l.sleep = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		slept += d
		mu.Unlock()
		l.mu.Lock()
		l.blockedUntil = time.Time{} // the pause is over
		l.mu.Unlock()
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- l.wait(context.Background()) }()
	time.Sleep(200 * time.Millisecond) // the waiter is inside bucket.Wait now
	l.block(30 * time.Second)          // another response: nothing left for 30 s
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return")
	}
	mu.Lock()
	defer mu.Unlock()
	// The rest of the pause: 30 s from the block, less the ~1 s the token took.
	if slept < 25*time.Second || slept > 30*time.Second {
		t.Errorf("slept %v after the token, want the rest of the 30 s pause", slept)
	}
}

func TestLimiterWaitHonoursContext(t *testing.T) {
	t.Parallel()
	l := newLimiter(defaultRequestsPerMinute)
	l.block(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := l.wait(ctx); err == nil {
		t.Fatal("wait returned without an error on an expired context")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("wait did not return promptly when the context expired")
	}
}

func TestLimiterSpacesRequestsAfterTheBurst(t *testing.T) {
	t.Parallel()
	// 600/min: burst 10, then one request every 60s/588 ≈ 102 ms.
	l := newLimiter(600)
	ctx := context.Background()
	start := time.Now()
	for range 13 {
		if err := l.wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Errorf("13 requests took %v; the 3 after the burst must wait ≈100 ms each", elapsed)
	}
}

func TestRetryAfterForms(t *testing.T) {
	t.Parallel()
	if got := retryAfter(http.Header{"Retry-After": {"30"}}); got != 30*time.Second {
		t.Errorf("seconds form = %v", got)
	}
	date := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryAfter(http.Header{"Retry-After": {date}}); got < 80*time.Second || got > 91*time.Second {
		t.Errorf("date form = %v", got)
	}
	for _, v := range []string{"", "-5", "soon"} {
		if got := retryAfter(http.Header{"Retry-After": {v}}); got != 0 {
			t.Errorf("Retry-After %q = %v, want 0", v, got)
		}
	}
}

func TestDefaultBackoffGrowsAndIsCapped(t *testing.T) {
	t.Parallel()
	for retry, step := range map[int]time.Duration{1: 500 * time.Millisecond, 2: time.Second, 3: 2 * time.Second, 20: backoffMax} {
		for range 50 {
			d := defaultBackoff(retry)
			if d < step/2 || d > step {
				t.Fatalf("retry %d: backoff %v outside [%v, %v]", retry, d, step/2, step)
			}
		}
	}
}
