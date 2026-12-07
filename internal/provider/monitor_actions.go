package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/actionvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Actions on monitors: watchfor_check_now, watchfor_pause_monitors and
// watchfor_resume_monitors. They select monitors the same way, by ID or by
// tag (monitorSelection).

const actionsNote = "Actions need Terraform 1.14 or later. OpenTofu and older Terraform versions cannot invoke them; the rest of the provider works there unchanged."

// actionClient is resourceClient for actions.
func actionClient(req action.ConfigureRequest, resp *action.ConfigureResponse) *client.Client {
	if req.ProviderData == nil {
		return nil
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("Expected *providerData, got %T. This is a bug in the provider; please report it.", req.ProviderData))
		return nil
	}
	return data.client
}

// monitorSelectionAttributes are `monitor_ids` and `tag`; exactly one of
// them is set (monitorSelectionValidators).
func monitorSelectionAttributes(verb string) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"monitor_ids": schema.SetAttribute{
			Optional:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "IDs of the monitors to " + verb + ", 1–" + fmt.Sprint(client.MaxBulkMonitors) + ". Exactly one of `monitor_ids` and `tag` must be set.",
			Validators: []validator.Set{
				setvalidator.SizeBetween(1, client.MaxBulkMonitors),
				setvalidator.ValueStringsAre(uuidValidator{}),
			},
		},
		"tag": schema.StringAttribute{
			Optional: true,
			MarkdownDescription: "The monitors with this tag, as the API lists them when the action runs. Exactly one of `monitor_ids` and `tag` must be set. " +
				"No monitor with the tag is an error: a mistyped tag would otherwise do nothing, silently.",
			Validators: []validator.String{stringvalidator.RegexMatches(tagPattern, "must be a tag: lower-case letters, digits, `:` and `-`, up to 32 characters")},
		},
	}
}

func monitorSelectionValidators() []action.ConfigValidator {
	return []action.ConfigValidator{actionvalidator.ExactlyOneOf(path.MatchRoot("monitor_ids"), path.MatchRoot("tag"))}
}

// selectedMonitor is a monitor an action works on.
type selectedMonitor struct {
	id   string
	name string // empty when selected by ID
}

func (m selectedMonitor) label() string {
	if m.name == "" {
		return "monitor " + m.id
	}
	return fmt.Sprintf("%q (%s)", m.name, m.id)
}

// selectMonitors resolves monitor_ids or tag to monitors, sorted by ID so
// that the order of requests does not depend on the set's order.
func selectMonitors(ctx context.Context, c *client.Client, ids types.Set, tag types.String, diags *diag.Diagnostics) []selectedMonitor {
	var out []selectedMonitor
	switch {
	case known(ids):
		var list []string
		diags.Append(ids.ElementsAs(ctx, &list, false)...)
		for _, id := range list {
			out = append(out, selectedMonitor{id: strings.ToLower(id)})
		}
	case known(tag):
		monitors, err := c.ListMonitors(ctx, client.MonitorListOptions{Tag: tag.ValueString()})
		if err != nil {
			addAPIError(diags, "list the monitors with the tag "+tag.ValueString(), err)
			return nil
		}
		for _, m := range monitors {
			if slices.Contains(m.Tags, tag.ValueString()) {
				out = append(out, selectedMonitor{id: m.ID, name: m.Name})
			}
		}
		if len(out) == 0 {
			diags.AddAttributeError(path.Root("tag"), "No monitor has this tag",
				fmt.Sprintf("No monitor of the organization has the tag %q, so there is nothing to act on. Check the spelling; tags are lower case.", tag.ValueString()))
			return nil
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return slices.CompactFunc(out, func(a, b selectedMonitor) bool { return a.id == b.id })
}

func chunks[T any](items []T, size int) [][]T {
	var out [][]T
	for len(items) > size {
		out = append(out, items[:size])
		items = items[size:]
	}
	if len(items) > 0 {
		out = append(out, items)
	}
	return out
}

// watchfor_pause_monitors and watchfor_resume_monitors.

var (
	_ action.Action                     = (*bulkMonitorAction)(nil)
	_ action.ActionWithConfigure        = (*bulkMonitorAction)(nil)
	_ action.ActionWithConfigValidators = (*bulkMonitorAction)(nil)
)

type bulkMonitorAction struct {
	client *client.Client
	action client.BulkAction
}

func newPauseMonitorsAction() action.Action  { return &bulkMonitorAction{action: client.BulkPause} }
func newResumeMonitorsAction() action.Action { return &bulkMonitorAction{action: client.BulkResume} }

type bulkMonitorActionModel struct {
	MonitorIDs  types.Set    `tfsdk:"monitor_ids"`
	Tag         types.String `tfsdk:"tag"`
	MaxMonitors types.Int64  `tfsdk:"max_monitors"`
}

// defaultMaxMonitors is how many monitors a pause or resume by tag may
// touch unless max_monitors says more: a tag that matches far more than
// meant must not pause the organization.
const defaultMaxMonitors = 100

func (a *bulkMonitorAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + string(a.action) + "_monitors"
}

func (a *bulkMonitorAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	attrs := monitorSelectionAttributes(string(a.action))
	attrs["max_monitors"] = schema.Int64Attribute{
		Optional: true,
		MarkdownDescription: fmt.Sprintf("With `tag`: the most monitors the action may %s. When the tag matches more, the action fails and changes nothing. "+
			"Left out, %d. A safety cap against a tag that matches far more monitors than meant.", a.action, defaultMaxMonitors),
		Validators: []validator.Int64{int64validator.Between(1, 100000)},
	}
	if a.action == client.BulkPause {
		resp.Schema = schema.Schema{
			MarkdownDescription: "Pauses monitors, chosen by ID or by tag: no checks run and no incidents open until they are resumed. " +
				"Pausing also closes the monitors' open incidents. Pausing a paused monitor changes nothing.\n\n" +
				"Use it for a pause that is part of a procedure, such as a migration that takes a service down on purpose, and " +
				"[`watchfor_resume_monitors`](resume_monitors.md) when the procedure is over. A monitor that should stay paused belongs in the configuration instead: " +
				"`paused = true` on the monitor resource (for example [`watchfor_http_monitor`](../resources/http_monitor.md)).\n\n" +
				"**A monitor whose configuration sets `paused`** is put back to that value by the next apply. Leave `paused` out of the configuration of monitors " +
				"that the actions pause and resume; the resource then keeps whatever state they are in.\n\n" +
				"For planned work, a [`watchfor_maintenance_window`](../resources/maintenance_window.md) is usually the better tool: checks keep running, alerts are muted, " +
				"and the time is left out of the uptime figures.\n\n" + actionsNote,
			Attributes: attrs,
		}
		return
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Resumes paused monitors, chosen by ID or by tag. Resuming a monitor that runs changes nothing. " +
			"A resumed monitor gets one immediate check (at most 20 per organization per minute; the others wait for their next scheduled check).\n\n" +
			"The counterpart of [`watchfor_pause_monitors`](pause_monitors.md). The same caveat applies: a monitor whose configuration sets `paused = true` " +
			"is paused again by the next apply.\n\n" + actionsNote,
		Attributes: attrs,
	}
}

func (a *bulkMonitorAction) ConfigValidators(context.Context) []action.ConfigValidator {
	return monitorSelectionValidators()
}

func (a *bulkMonitorAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.client = actionClient(req, resp)
}

func (a *bulkMonitorAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config bulkMonitorActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	monitors := selectMonitors(ctx, a.client, config.MonitorIDs, config.Tag, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	limit := int64(defaultMaxMonitors)
	if known(config.MaxMonitors) {
		limit = config.MaxMonitors.ValueInt64()
	}
	if known(config.Tag) && int64(len(monitors)) > limit {
		resp.Diagnostics.AddAttributeError(path.Root("max_monitors"), "The tag matches more monitors than allowed",
			fmt.Sprintf("The tag %q matches %d monitors, more than max_monitors (%d). Nothing was changed. Raise max_monitors to %s all of them, or use a narrower tag.",
				config.Tag.ValueString(), len(monitors), limit, a.action))
		return
	}
	verb, done := "Pausing", "paused"
	if a.action == client.BulkResume {
		verb, done = "Resuming", "resumed"
	}
	ids := make([]string, len(monitors))
	for i, m := range monitors {
		ids[i] = m.id
	}
	var succeeded, skipped, queued []string
	for _, batch := range chunks(ids, client.MaxBulkMonitors) {
		resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("%s %d monitor(s)", verb, len(batch))})
		result, err := a.client.BulkMonitors(ctx, a.action, batch, client.NewIdempotencyKey())
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("%s monitors", a.action), err)
			return
		}
		succeeded = append(succeeded, result.Succeeded...)
		skipped = append(skipped, result.Skipped...)
		queued = append(queued, result.ChecksQueued...)
	}
	message := fmt.Sprintf("%d monitor(s) %s", len(succeeded), done)
	if a.action == client.BulkResume && len(queued) > 0 {
		message += fmt.Sprintf(", %d of them with an immediate check", len(queued))
	}
	resp.SendProgress(action.InvokeProgressEvent{Message: message})
	if len(skipped) > 0 {
		sort.Strings(skipped)
		resp.Diagnostics.AddAttributeError(path.Root("monitor_ids"), "Monitors not found",
			fmt.Sprintf("The organization has no monitor with these IDs, so they were not %s: %s. The other monitors were.", done, strings.Join(skipped, ", ")))
	}
}

// watchfor_check_now.

var (
	_ action.Action                     = (*checkNowAction)(nil)
	_ action.ActionWithConfigure        = (*checkNowAction)(nil)
	_ action.ActionWithConfigValidators = (*checkNowAction)(nil)
)

const (
	checkNowDefaultTimeout = 180
	checkNowPollInterval   = 5 * time.Second
)

type checkNowAction struct {
	client *client.Client
	// pollInterval is checkNowPollInterval; tests shorten it.
	pollInterval time.Duration
}

func newCheckNowAction() action.Action { return &checkNowAction{pollInterval: checkNowPollInterval} }

type checkNowModel struct {
	MonitorIDs     types.Set    `tfsdk:"monitor_ids"`
	Tag            types.String `tfsdk:"tag"`
	WaitForResult  types.Bool   `tfsdk:"wait_for_result"`
	TimeoutSeconds types.Int64  `tfsdk:"timeout_seconds"`
}

func (a *checkNowAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_check_now"
}

func (a *checkNowAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	attrs := monitorSelectionAttributes("check")
	attrs["wait_for_result"] = schema.BoolAttribute{
		Optional: true,
		MarkdownDescription: "Wait for the result of each check and fail when a probe could not reach its target. " +
			"Left out or `false`, the action returns once the checks are dispatched, and the results appear in the dashboard and the API.",
	}
	attrs["timeout_seconds"] = schema.Int64Attribute{
		Optional:            true,
		MarkdownDescription: fmt.Sprintf("With `wait_for_result`: how long to wait for the results, 10–900 seconds. Left out, %d.", checkNowDefaultTimeout),
		Validators:          []validator.Int64{int64validator.Between(10, 900)},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Runs one check of each chosen monitor now, the dashboard's **Check now**, instead of waiting for the next scheduled one.\n\n" +
			"Typical use: right after a deployment, or after a monitor was created or changed (`action_trigger` with `after_create` / `after_update`), " +
			"so that its first result is there at once. With `wait_for_result = true` the action is a smoke test: it fails when a probe cannot reach the target.\n\n" +
			"The result of a check is what the monitor's alert rules see, like any other check: a failing one counts towards an incident.\n\n" +
			"The plan allows a number of immediate checks per monitor per hour, shared with the dashboard. Over that budget the action fails with the time of the next " +
			"allowed check. A monitor none of whose locations can run it right now (an IPv6 target without an IPv6 location) fails the action, and nothing is spent. " +
			"Heartbeat monitors have nothing to check: they wait for pings.\n\n" + actionsNote,
		Attributes: attrs,
	}
}

func (a *checkNowAction) ConfigValidators(context.Context) []action.ConfigValidator {
	return monitorSelectionValidators()
}

func (a *checkNowAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.client = actionClient(req, resp)
}

func (a *checkNowAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config checkNowModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	monitors := selectMonitors(ctx, a.client, config.MonitorIDs, config.Tag, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	wait := config.WaitForResult.ValueBool()

	// With a wait, the newest check before the dispatch tells ours apart:
	// the first check after it is the result.
	before := map[string]string{}
	var dispatched []selectedMonitor
	for _, m := range monitors {
		if wait {
			checks, err := a.client.RecentChecks(ctx, m.id, 1)
			if err != nil && !client.IsNotFound(err) {
				addAPIError(&resp.Diagnostics, "read the latest check of "+m.label(), err)
				continue
			}
			if len(checks) > 0 {
				before[m.id] = checks[0].Timestamp
			}
		}
		resp.SendProgress(action.InvokeProgressEvent{Message: "Dispatching a check of " + m.label()})
		_, err := a.client.CheckNow(ctx, m.id, client.NewIdempotencyKey())
		if err != nil {
			resp.Diagnostics.AddError("Could not check "+m.label()+" now", checkNowErrorDetail(err))
			continue
		}
		dispatched = append(dispatched, m)
	}
	if !wait || len(dispatched) == 0 {
		if len(dispatched) > 0 {
			resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("%d check(s) dispatched", len(dispatched))})
		}
		return
	}

	timeout := int64(checkNowDefaultTimeout)
	if known(config.TimeoutSeconds) {
		timeout = config.TimeoutSeconds.ValueInt64()
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	pending := dispatched
	for len(pending) > 0 {
		var still []selectedMonitor
		for _, m := range pending {
			checks, err := a.client.RecentChecks(ctx, m.id, 5)
			if err != nil {
				addAPIError(&resp.Diagnostics, "read the result of the check of "+m.label(), err)
				continue
			}
			result, ok := firstCheckAfter(checks, before[m.id])
			if !ok {
				still = append(still, m)
				continue
			}
			reportCheck(m, result, resp)
		}
		pending = still
		if len(pending) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, m := range pending {
				resp.Diagnostics.AddError("No result for "+m.label(),
					fmt.Sprintf("The check was dispatched, but no result arrived within %d seconds. It may still arrive; see the monitor's checks in the dashboard. "+
						"A longer `timeout_seconds` waits longer.", timeout))
			}
			return
		}
		select {
		case <-ctx.Done():
			resp.Diagnostics.AddError("Stopped while waiting for check results", ctx.Err().Error())
			return
		case <-time.After(a.pollInterval):
		}
	}
}

// firstCheckAfter returns the oldest check newer than after (RFC 3339 in the
// API's fixed form, so strings compare in time order); checks are newest
// first. With no check before the dispatch, any check is the result.
func firstCheckAfter(checks []client.CheckRun, after string) (client.CheckRun, bool) {
	for i := len(checks) - 1; i >= 0; i-- {
		if newerTimestamp(checks[i].Timestamp, after) {
			return checks[i], true
		}
	}
	return client.CheckRun{}, false
}

func newerTimestamp(a, b string) bool {
	if b == "" {
		return true
	}
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA != nil || errB != nil {
		return a > b
	}
	return ta.After(tb)
}

func reportCheck(m selectedMonitor, c client.CheckRun, resp *action.InvokeResponse) {
	where := ""
	if c.LocationName != nil && *c.LocationName != "" {
		where = " from " + *c.LocationName
	}
	if c.Success {
		detail := fmt.Sprintf("%.0f ms", c.DurationMS)
		if c.StatusCode != nil && *c.StatusCode > 0 {
			detail = fmt.Sprintf("HTTP %d, %s", *c.StatusCode, detail)
		}
		resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf("Check of %s%s: reached the target (%s)", m.label(), where, detail)})
		return
	}
	reason := "the API gave no reason"
	if c.Error != nil && *c.Error != "" {
		reason = *c.Error
	}
	resp.Diagnostics.AddError("Check failed: "+m.label(),
		fmt.Sprintf("The check%s at %s could not reach the target: %s.", where, c.Timestamp, reason))
}

func checkNowErrorDetail(err error) string {
	var apiErr *client.APIError
	if asAPIError(err, &apiErr) {
		switch {
		case apiErr.StatusCode == http.StatusTooManyRequests && apiErr.NextAllowedAt != "":
			return fmt.Sprintf("The plan's budget of immediate checks for this monitor is used up for now; the next one is allowed at %s. "+
				"The budget is shared with the dashboard. (%s)", apiErr.NextAllowedAt, apiErr.Message)
		case apiErr.StatusCode == http.StatusConflict:
			return "No location of the monitor can run it right now, so nothing was dispatched and nothing was spent: " + apiErr.Message
		case apiErr.StatusCode == http.StatusNotFound:
			return "The organization has no monitor with this ID."
		}
	}
	return err.Error()
}
