package client

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bulk read.
//
// Terraform refreshes every resource on every plan, one Read per resource.
// One GET per monitor and one per alert rule is what makes a plan of a few
// hundred monitors slow under a per-minute request limit. Where the API
// supports it, the client answers those reads from two kinds of request:
//
//	GET /monitors?include=config,alert_rules&limit=100[&cursor=…]   (listing)
//	GET /monitors?ids=<up to 100>&include=config,alert_rules        (by id)
//
// By id. Reads that arrive within a short window share one request. Terraform
// reads at most -parallelism resources at a time, so a request carries about
// that many monitors: a refresh of N monitors costs about N/10 requests. A
// batch takes its turn at the rate limiter before it is put together, so
// that when requests wait for the limit, the reads that arrive meanwhile
// travel with it instead of in a request of their own.
//
// Listing. A paged listing of every monitor the key can see. It costs
// ⌈M/100⌉ requests for an organization of M monitors, whatever the plan
// reads; a read waits until the page with its monitor has arrived. A monitor
// the listing does not have (created or written to since) is read by id.
//
// Which one is cheaper depends on the share of the organization a plan
// reads, which the provider cannot know in advance: Terraform does not tell
// a provider how many resources it will refresh. Config.BulkRead chooses:
//
//   - BulkOrganization: the first read starts the listing.
//   - BulkByID: never the listing.
//   - BulkAuto: by id first, and the listing once the demand shows that it
//     is cheaper. A first batch of a single read goes by
//     id: a -target of one monitor costs one request in any organization.
//     A larger batch first reads the listing's first page (the probe): in
//     an organization of up to 100 monitors it is the whole listing (one
//     request, two after a single first read), and in
//     a larger one it is the start of the listing should it follow. Then
//     the organization's size (GET /plan, once) sets the budget: reads by id
//     may cost up to a tenth of what the listing costs (autoListingShare).
//     The batch that would exceed it starts the listing instead. At the
//     default -parallelism that is about 1 % of the organization's monitors;
//     a plan that reads most of the organization pays the listing and about
//     a tenth of it on top, and a smaller one pays only for its own monitors.
//     Monitors this client created are read by id outside the budget: the
//     listing cannot have them if it started before, and they are never a
//     sign that the plan reads the organization.
//
// Not listed. An id that the listing does not have, and the read by id does
// not return either, is not taken for deleted: the listing does not show
// everything that has alert rules. The monitor behind a host is one such
// object (GET /monitors and GET /monitors/{id} do not know it, GET
// /monitors/{id}/alert-rules does). Such an id is remembered, and every
// read of it is a per-object GET, whose answer is the API's own.
//
// The cache lives as long as the client, which is one Terraform command. A
// monitor leaves it when its read has taken it; its alert rules stay.
// Every write to a monitor or to one of its alert rules drops that monitor
// from it before the request and again after it returns, and an answer that
// was requested before the second drop is not put back afterwards.
//
// Whether the API supports the query is not known in advance: an older API
// answers 400 for the unknown parameters. The first attempt finds out. After
// that 400 the session remembers it and every read is a plain per-object
// GET, as it is whenever a bulk answer is not usable for any other reason.

const (
	// bulkWindow is how long a read by id waits for others to join it.
	bulkWindow = 20 * time.Millisecond
	// bulkMaxIDs is the most ids the API takes in one request, and the
	// largest page.
	bulkMaxIDs = 100
	// bulkInclude is what a bulk read asks for besides the summary.
	bulkInclude = "config,alert_rules"
	// truncated stands for the cursor of an answer that says there is more
	// and does not say where. It is never sent.
	truncated = "\x00truncated"
	// autoListingShare: in BulkAuto, reads by id may cost up to
	// 1/autoListingShare of the requests the listing of the organization
	// costs. The batch that would exceed that starts the listing.
	autoListingShare = 10
)

// BulkReadMode says how a client batches reads of monitors and alert rules
// (see bulk.go).
type BulkReadMode string

const (
	// BulkOff reads every monitor and alert rule with a request of its own.
	// It is the zero value: a long-lived client must see every change.
	BulkOff BulkReadMode = ""
	// BulkAuto reads by id and lists the organization when that is cheaper.
	BulkAuto BulkReadMode = "auto"
	// BulkOrganization lists the organization on the first read.
	BulkOrganization BulkReadMode = "organization"
	// BulkByID reads by id and never lists the organization.
	BulkByID BulkReadMode = "by_id"
)

// Bulk support of the API behind a session.
const (
	bulkUnknown int32 = iota
	bulkSupported
	bulkUnsupported
)

// State of the listing of the organization.
const (
	listingNotStarted = iota
	listingRunning
	listingDone
)

// What the flush does with a batch of reads that wait (BulkAuto).
type flushStep int

const (
	// stepByID reads the batch by id.
	stepByID flushStep = iota
	// stepByIDCounted reads the batch by id, within the budget for reads
	// by id before the listing.
	stepByIDCounted
	// stepProbe reads the first page of the listing.
	stepProbe
	// stepSize asks for the organization's number of monitors.
	stepSize
	// stepList starts the listing.
	stepList
)

// bulkEntry is one monitor as a bulk read returned it. monitor is set to
// nil once a read has taken it (takeMonitor); rules are kept.
type bulkEntry struct {
	monitor *Monitor
	rules   []AlertRule
}

// bulkAnswer is what a waiting read gets back. ok is false when the read
// must fall back to a per-object GET. again tells it to start over: the
// listing has started, and the read waits for it instead.
type bulkAnswer struct {
	entry *bulkEntry
	ok    bool
	again bool
}

type bulkReader struct {
	client *Client
	mode   BulkReadMode

	mu    sync.Mutex
	cache map[string]*bulkEntry
	// waiting are the reads by id that have not been sent yet.
	waiting map[string][]chan bulkAnswer
	// scheduled is true while a flush of waiting is on its way.
	scheduled bool
	// epoch counts writes; invalidatedAt is the epoch of the last write to a
	// monitor. A bulk answer is stored only for monitors that were not
	// written to after the request for it started.
	epoch         uint64
	invalidatedAt map[string]uint64
	// absent are the ids no bulk request returned. They are read one by
	// one (see "Not listed" above).
	absent map[string]bool
	// created are the monitors this client created.
	created map[string]bool

	// listing is listingNotStarted, listingRunning or listingDone. cursor
	// is where the next page starts ("" for the first). pageStored is
	// closed, and replaced, whenever a page has been stored and when the
	// listing ends: reads that wait for the listing wait for it.
	listing    int
	cursor     string
	pageStored chan struct{}

	// BulkAuto: reads by id sent before the listing, whether the probe was
	// read, and the number of pages the listing costs (-1: unknown).
	byIDRequests int
	probed       bool
	sizeKnown    bool
	listingPages int
}

func newBulkReader(c *Client, mode BulkReadMode) *bulkReader {
	return &bulkReader{
		client:        c,
		mode:          mode,
		cache:         map[string]*bulkEntry{},
		waiting:       map[string][]chan bulkAnswer{},
		invalidatedAt: map[string]uint64{},
		absent:        map[string]bool{},
		created:       map[string]bool{},
		pageStored:    make(chan struct{}),
		listingPages:  -1,
	}
}

// monitor returns the monitor and its rules from a bulk read. ok is false
// when bulk reads are off or unusable and the caller must read the object
// itself.
func (b *bulkReader) monitor(ctx context.Context, id string) (*bulkEntry, bool) {
	if b == nil {
		return nil, false
	}
	for {
		if b.unsupported() {
			return nil, false
		}
		b.mu.Lock()
		if entry, hit := b.cache[id]; hit {
			b.mu.Unlock()
			return entry, true
		}
		if b.absent[id] {
			b.mu.Unlock()
			return nil, false
		}
		if b.mode == BulkOrganization && b.listing == listingNotStarted {
			b.startListingLocked(ctx)
		}
		if b.listing == listingRunning {
			// Wait for the next page, then look again. A monitor the
			// listing does not have is read by id once it has ended.
			stored := b.pageStored
			b.mu.Unlock()
			select {
			case <-stored:
				continue
			case <-ctx.Done():
				return nil, false
			}
		}
		ch := make(chan bulkAnswer, 1)
		b.waiting[id] = append(b.waiting[id], ch)
		if !b.scheduled {
			b.scheduled = true
			// The flush serves every read that joins it, so it must not die
			// with the read that happened to start it. It keeps that read's
			// log context, not its cancellation.
			go b.flushAfter(context.WithoutCancel(ctx), bulkWindow)
		}
		b.mu.Unlock()

		select {
		case answer := <-ch:
			if answer.again {
				continue
			}
			return answer.entry, answer.ok
		case <-ctx.Done():
			return nil, false
		}
	}
}

// takeMonitor returns the monitor of a bulk entry and drops it from the
// entry: a resource is read once per command, and holding thousands of
// decoded monitors until the command ends only costs memory.
// The entry and its rules stay, for the reads of the monitor's alert rules.
// nil means the monitor was taken before; the caller reads it by itself.
func (b *bulkReader) takeMonitor(entry *bulkEntry) *Monitor {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := entry.monitor
	entry.monitor = nil
	return m
}

func (b *bulkReader) unsupported() bool {
	return b.client.session.bulk.Load() == bulkUnsupported
}

// invalidate drops a monitor from the cache (see writing).
func (b *bulkReader) invalidate(monitorID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.epoch++
	b.invalidatedAt[monitorID] = b.epoch
	delete(b.cache, monitorID)
	delete(b.absent, monitorID)
	b.mu.Unlock()
}

// writing drops monitors from the cache for a write to them: once now, and
// once more when the returned function runs, after the write has returned.
// A bulk answer requested after the first drop and answered before the
// write landed holds the old state; the second drop removes it, and an
// answer requested before the second drop is not stored after it (store
// compares epochs). Every method that writes to a monitor or to its alert
// rules starts with
//
//	defer c.bulk.writing(id)()
func (b *bulkReader) writing(monitorIDs ...string) func() {
	if b == nil {
		return func() {}
	}
	for _, id := range monitorIDs {
		b.invalidate(id)
	}
	return func() {
		for _, id := range monitorIDs {
			b.invalidate(id)
		}
	}
}

// createdMonitor records a monitor this client created. Its reads go by id
// and do not count towards the listing (BulkAuto).
func (b *bulkReader) createdMonitor(monitorID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.created[monitorID] = true
	b.mu.Unlock()
}

// storeLocked puts the entries of an answer into the cache, except for
// monitors that were written to after the request started (at epoch since).
func (b *bulkReader) storeLocked(entries map[string]*bulkEntry, since uint64) {
	for id, entry := range entries {
		if b.invalidatedAt[id] > since {
			continue
		}
		b.cache[id] = entry
	}
}

func (b *bulkReader) store(entries map[string]*bulkEntry, since uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.storeLocked(entries, since)
}

func (b *bulkReader) currentEpoch() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.epoch
}

// broadcastLocked wakes every read that waits for the listing.
func (b *bulkReader) broadcastLocked() {
	close(b.pageStored)
	b.pageStored = make(chan struct{})
}

// startListingLocked starts the listing from where it stands (after the
// probe, from its second page).
func (b *bulkReader) startListingLocked(ctx context.Context) {
	b.listing = listingRunning
	// Like a flush, the listing serves every read of this client.
	go b.list(context.WithoutCancel(ctx))
}

// list reads the rest of the listing, page by page. It always ends the
// listing, however it ends.
func (b *bulkReader) list(ctx context.Context) {
	defer b.endListing()
	for range maxPages {
		if b.listPage(ctx) {
			return
		}
	}
}

// endListing marks the listing as finished: reads that are not answered by
// it are read by id from now on.
func (b *bulkReader) endListing() {
	b.mu.Lock()
	b.listing = listingDone
	b.broadcastLocked()
	b.mu.Unlock()
}

// listPage reads the next page of the listing and stores it. done is true
// when there is nothing more to read: the last page, an answer that says
// "more" without a cursor, or a failure. What was read so far stays; the
// rest is read by id or one by one.
func (b *bulkReader) listPage(ctx context.Context) (done bool) {
	b.mu.Lock()
	since, cursor := b.epoch, b.cursor
	b.mu.Unlock()

	q := url.Values{}
	q.Set("include", bulkInclude)
	q.Set("limit", strconv.Itoa(bulkMaxIDs))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	entries, next, ok := b.send(ctx, request{method: http.MethodGet, path: "/monitors", query: q})
	if !ok {
		return true
	}
	b.mu.Lock()
	b.storeLocked(entries, since)
	b.cursor = next
	b.broadcastLocked()
	b.mu.Unlock()
	return next == "" || next == truncated
}

// nextStepLocked decides what the flush does with ids, the next batch of
// waiting reads.
func (b *bulkReader) nextStepLocked(ids []string) flushStep {
	if b.mode != BulkAuto || b.listing != listingNotStarted {
		return stepByID
	}
	if !slices.ContainsFunc(ids, func(id string) bool { return !b.created[id] }) {
		return stepByID
	}
	switch {
	case !b.probed && b.byIDRequests == 0 && len(ids) == 1:
		// One read: one request either way, and the cheapest answer.
		return stepByIDCounted
	case !b.probed:
		return stepProbe
	case !b.sizeKnown:
		return stepSize
	case b.byIDRequests+1 > b.byIDBudgetLocked():
		return stepList
	}
	return stepByIDCounted
}

// byIDBudgetLocked is how many reads by id BulkAuto sends before it lists
// the organization: a tenth of the listing's pages. Without the size, none.
func (b *bulkReader) byIDBudgetLocked() int {
	if b.listingPages < 0 {
		return 0
	}
	return b.listingPages / autoListingShare
}

// organizationPages is the number of pages the listing of the organization
// costs, from the number of monitors GET /plan reports; -1 when it does not
// say.
func (b *bulkReader) organizationPages(ctx context.Context) int {
	plan, err := b.client.GetPlan(ctx)
	if err != nil || plan == nil {
		return -1
	}
	monitors, ok := plan.Usage["monitors"].(float64)
	if !ok || monitors < 0 {
		return -1
	}
	return int(math.Ceil(monitors / bulkMaxIDs))
}

func (b *bulkReader) flushAfter(ctx context.Context, wait time.Duration) {
	time.Sleep(wait)
	for {
		b.mu.Lock()
		if b.unsupported() {
			// The probe found out that the API has no bulk reads.
			b.answerAllLocked(bulkAnswer{})
			b.scheduled = false
			b.mu.Unlock()
			return
		}
		b.answerFromCacheLocked()
		ids := b.batchLocked()
		if len(ids) == 0 {
			b.scheduled = false
			b.mu.Unlock()
			return
		}
		switch b.nextStepLocked(ids) {
		case stepList:
			b.startListingLocked(ctx)
			b.answerAllLocked(bulkAnswer{again: true})
			b.scheduled = false
			b.mu.Unlock()
			return
		case stepProbe:
			b.probed = true
			b.mu.Unlock()
			if b.listPage(ctx) {
				// The organization fits on one page (or the probe failed):
				// the listing is complete, and what it does not have is
				// read by id.
				b.endListing()
			}
			continue
		case stepSize:
			b.mu.Unlock()
			pages := b.organizationPages(ctx)
			b.mu.Lock()
			b.sizeKnown, b.listingPages = true, pages
			b.mu.Unlock()
			continue
		case stepByID, stepByIDCounted:
		}
		b.mu.Unlock()

		// A read by id. Its turn at the rate limiter comes first, and the
		// batch is put together after it: reads that arrive while it waits
		// travel with it.
		queued := time.Now()
		err := b.client.session.limiter.wait(ctx)
		waited := time.Since(queued)
		b.mu.Lock()
		if err != nil {
			b.answerAllLocked(bulkAnswer{})
			b.scheduled = false
			b.mu.Unlock()
			return
		}
		b.answerFromCacheLocked()
		ids = b.batchLocked()
		if len(ids) == 0 {
			b.scheduled = false
			b.mu.Unlock()
			return
		}
		switch b.nextStepLocked(ids) {
		case stepByIDCounted:
			b.byIDRequests++
		case stepByID:
		default:
			// Only monitors this client created were waiting when the turn
			// was taken, and now others are: decide again.
			b.mu.Unlock()
			continue
		}
		batch := make(map[string][]chan bulkAnswer, len(ids))
		for _, id := range ids {
			batch[id] = b.waiting[id]
			delete(b.waiting, id)
		}
		full := len(b.waiting) >= bulkMaxIDs
		b.mu.Unlock()

		entries, ok := b.fetchByID(ctx, ids, &waited)
		for id, waiters := range batch {
			answer := bulkAnswer{}
			if entry, found := entries[id]; ok && found {
				answer = bulkAnswer{entry: entry, ok: true}
			}
			for _, ch := range waiters {
				ch <- answer
			}
		}
		if !full {
			// Terraform reads the next resource when one of its slots is
			// free: give the reads just answered a window to come back.
			time.Sleep(wait)
		}
	}
}

// batchLocked returns up to bulkMaxIDs ids of waiting reads, without taking
// them out.
func (b *bulkReader) batchLocked() []string {
	ids := make([]string, 0, min(len(b.waiting), bulkMaxIDs))
	for id := range b.waiting {
		if len(ids) == bulkMaxIDs {
			break
		}
		ids = append(ids, id)
	}
	return ids
}

// answerFromCacheLocked answers the waiting reads that a stored page (the
// probe) has the monitor for.
func (b *bulkReader) answerFromCacheLocked() {
	for id, waiters := range b.waiting {
		entry, hit := b.cache[id]
		if !hit {
			continue
		}
		for _, ch := range waiters {
			ch <- bulkAnswer{entry: entry, ok: true}
		}
		delete(b.waiting, id)
	}
}

// answerAllLocked gives every waiting read the same answer.
func (b *bulkReader) answerAllLocked(answer bulkAnswer) {
	for id, waiters := range b.waiting {
		for _, ch := range waiters {
			ch <- answer
		}
		delete(b.waiting, id)
	}
}

// fetchByID reads up to bulkMaxIDs monitors by id and stores them. ok is
// false when the answer cannot be used. tokenWaited is set when the caller
// has taken the turn at the rate limiter, after waiting that long.
func (b *bulkReader) fetchByID(ctx context.Context, ids []string, tokenWaited *time.Duration) (map[string]*bulkEntry, bool) {
	since := b.currentEpoch()
	q := url.Values{}
	q.Set("ids", strings.Join(ids, ","))
	q.Set("include", bulkInclude)
	q.Set("limit", strconv.Itoa(bulkMaxIDs))
	req := request{method: http.MethodGet, path: "/monitors", query: q}
	if tokenWaited != nil {
		req.tokenTaken, req.tokenWaited = true, *tokenWaited
	}
	entries, next, ok := b.send(ctx, req)
	if !ok {
		return nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.storeLocked(entries, since)
	if next == "" {
		// An id that is missing from a complete answer is deleted, or it is
		// something the listing does not show. The per-object GET knows
		// which; these reads, and later ones, go there. From a truncated
		// answer nothing follows.
		for _, id := range ids {
			if _, found := entries[id]; !found && b.invalidatedAt[id] <= since {
				b.absent[id] = true
			}
		}
	}
	return entries, true
}

// PrefetchMonitors reads the monitors with these ids by id, 100 per
// request, ahead of reads that will ask for them one at a time: a list
// resource that reads every object it found. One read at a time would make
// every read a request of its own (the window has nobody to join), and in
// BulkAuto it would soon start the listing of the whole organization; the
// ids at hand are never more requests than the listing. Without bulk reads,
// and in BulkOrganization (where the listing answers them), it does nothing.
// Failures are left to the reads, which fall back by themselves.
func (c *Client) PrefetchMonitors(ctx context.Context, ids []string) {
	b := c.bulk
	if b == nil || b.mode == BulkOrganization {
		return
	}
	b.mu.Lock()
	seen := make(map[string]bool, len(ids))
	var todo []string
	for _, id := range ids {
		if _, hit := b.cache[id]; hit || b.absent[id] || seen[id] {
			continue
		}
		seen[id] = true
		todo = append(todo, id)
	}
	b.mu.Unlock()
	for chunk := range slices.Chunk(todo, bulkMaxIDs) {
		if b.unsupported() {
			return
		}
		if _, ok := b.fetchByID(ctx, chunk, nil); !ok {
			return
		}
	}
}

// bulkMonitor is a monitor in a bulk answer: the monitor plus what
// `include` added. The pointer tells "absent" from "empty".
type bulkMonitor struct {
	Monitor
	AlertRules *[]AlertRule `json:"alert_rules"`
}

// send sends one bulk request (GET /monitors with include). ok is false when
// the answer cannot be used. next is the cursor of the following page, empty
// on the last one.
func (b *bulkReader) send(ctx context.Context, req request) (entries map[string]*bulkEntry, next string, ok bool) {
	var p page[bulkMonitor]
	req.out = &p
	err := b.client.do(ctx, req)
	if err != nil {
		if hasStatus(err, http.StatusBadRequest) || hasStatus(err, http.StatusUnauthorized) || hasStatus(err, http.StatusForbidden) {
			// The API does not know the parameters (400), or does not let
			// this credential use them (401, 403). Stop asking: the reads
			// go one by one, and their own answers say what is wrong.
			b.client.session.bulk.CompareAndSwap(bulkUnknown, bulkUnsupported)
		}
		return nil, "", false
	}

	entries = make(map[string]*bulkEntry, len(p.Data))
	for i := range p.Data {
		m := &p.Data[i]
		// An answer without what `include` asked for is not the bulk read
		// this code was written against. Do not build state from it.
		if m.AlertRules == nil || len(m.Config) == 0 {
			b.client.session.bulk.CompareAndSwap(bulkUnknown, bulkUnsupported)
			return nil, "", false
		}
		monitor := m.Monitor
		entries[m.ID] = &bulkEntry{monitor: &monitor, rules: *m.AlertRules}
	}
	b.client.session.bulk.CompareAndSwap(bulkUnknown, bulkSupported)

	if p.HasMore {
		if p.NextCursor == nil || *p.NextCursor == "" {
			// More results and no way to get them: usable, but incomplete.
			return entries, truncated, true
		}
		next = *p.NextCursor
	}
	return entries, next, true
}

func notFound(method, path, what string) *APIError {
	return &APIError{StatusCode: http.StatusNotFound, Code: CodeNotFound, Message: what + " not found", Method: method, Path: path}
}
