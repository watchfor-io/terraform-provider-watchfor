package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// List resources (Terraform 1.14 and later): `list` blocks in a .tfquery.hcl
// file and `terraform query`, which finds existing objects and, with
// -generate-config-out, writes a resource block and an import block for each.
//
// A list resource lists the objects (one or a few requests), and returns
// each one's identity. When Terraform asks for the objects themselves
// (include_resource = true, or config generation), each found object is read
// with the resource's own Read, exactly as after `terraform import`: the
// generated configuration is what an import with -generate-config-out would
// write, and the plan after it is empty for the same reasons. Reads of
// monitors and alert rules are answered from the bulk read: the monitors
// found are read by ID beforehand, 100 per request (client.PrefetchMonitors);
// other objects cost one request each.

// listResources lists every list resource of the provider: one line per
// resource that can be listed, sorted by name. The resource and its
// identity are the ones in resources().
func listResources() []func() list.ListResource {
	out := []func() list.ListResource{
		listable(newAlertRuleResource, alertRuleIdentity, alertRuleLister),                              // watchfor_alert_rule
		listable(newContactResource, byID("contact"), contactLister),                                    // watchfor_contact
		listable(newContactGroupResource, byID("contact group"), contactGroupLister),                    // watchfor_contact_group
		listable(newEscalationPolicyResource, byIntegerID("escalation policy"), escalationPolicyLister), // watchfor_escalation_policy
		listable(newHomeAlertingResource, homeIdentity, homeLister("the alerting")),                     // watchfor_home_alerting
		listable(newHomeSettingsResource, homeIdentity, homeLister("the settings")),                     // watchfor_home_settings
		listable(newMaintenanceWindowResource, byID("maintenance window"), maintenanceWindowLister),     // watchfor_maintenance_window
		listable(newNotificationChannelResource, byIntegerID("notification channel"), channelLister),    // watchfor_notification_channel
		listable(newOnCallScheduleResource, byIntegerID("on-call schedule"), onCallScheduleLister),      // watchfor_on_call_schedule
		listable(newSandboxGroupResource, byID("group of sandboxes"), sandboxGroupLister),               // watchfor_sandbox_group
		listable(newStatusPageResource, byID("status page"), statusPageLister),                          // watchfor_status_page
	}
	for _, spec := range monitorSpecs() {
		out = append(out, listable(newMonitorResource(spec), byID("monitor"), monitorLister(spec))) // watchfor_<type>_monitor
	}
	return out
}

// listedObject is one object a lister found: the values of its identity
// parts in order (types.String or types.Int64) and a name for people.
type listedObject struct {
	parts   []any
	display string
}

// lister is what a list resource adds to its resource: the filters of the
// list block and the request that finds the objects.
type lister struct {
	// description is the first paragraph of the list resource's page.
	description string
	filters     map[string]listschema.Attribute
	list        func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics)
	// monitors: the first identity part of every object is a monitor ID,
	// and the resource's Read is answered from the bulk read. The monitors
	// are read beforehand, 100 per request, when the objects are read.
	monitors bool
}

var (
	_ list.ListResource              = (*listResource)(nil)
	_ list.ListResourceWithConfigure = (*listResource)(nil)
)

// listResource is a list resource built on an identified resource.
type listResource struct {
	identifiedResource
	lister lister
}

func listable(newResource func() resource.Resource, spec identitySpec, l lister) func() list.ListResource {
	return func() list.ListResource {
		return &listResource{identifiedResource: identifiedResource{inner: newResource(), spec: spec}, lister: l}
	}
}

func (r *listResource) ListResourceConfigSchema(_ context.Context, _ list.ListResourceSchemaRequest, resp *list.ListResourceSchemaResponse) {
	filters := r.lister.filters
	if filters == nil {
		filters = map[string]listschema.Attribute{}
	}
	resp.Schema = listschema.Schema{
		MarkdownDescription: r.lister.description + "\n\n" +
			"Needs Terraform 1.14 or later (`terraform query`). Each result carries the object's identity; with `include_resource = true` or " +
			"`terraform query -generate-config-out=FILE` the object is read as an import would read it, so the generated configuration plans empty. " +
			"The [Adopting existing WatchFor objects](../guides/adopting-existing-objects.md) guide walks through it.",
		Attributes: filters,
	}
}

func (r *listResource) List(ctx context.Context, req list.ListRequest, stream *list.ListResultsStream) {
	if r.client == nil {
		var diags diag.Diagnostics
		diags.AddError("Provider not configured", "The list resource has no API client. This is a bug in the provider; please report it.")
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}
	objects, diags := r.lister.list(ctx, r.client, req.Config)
	if diags.HasError() {
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}
	if req.IncludeResource && r.lister.monitors {
		// The objects are read one at a time below: without this every read
		// would be a request of its own.
		r.client.PrefetchMonitors(ctx, monitorIDsOf(objects, req.Limit))
	}
	stream.Results = func(push func(list.ListResult) bool) {
		sent := int64(0)
		for _, o := range objects {
			if req.Limit > 0 && sent >= req.Limit {
				return
			}
			result := req.NewListResult(ctx)
			result.DisplayName = o.display
			result.Diagnostics.Append(r.spec.fromValues(ctx, r.org, o.parts, result.Identity)...)
			if req.IncludeResource && !result.Diagnostics.HasError() && !r.readImported(ctx, req, o, &result) {
				continue // deleted between the listing and the read
			}
			sent++
			if !push(result) {
				return
			}
		}
	}
}

// monitorIDsOf returns the first identity part of the first limit objects
// (all of them when limit is 0): the monitor IDs of monitors or rules.
func monitorIDsOf(objects []listedObject, limit int64) []string {
	if limit > 0 && int64(len(objects)) > limit {
		objects = objects[:limit]
	}
	ids := make([]string, 0, len(objects))
	for _, o := range objects {
		if id, ok := o.parts[0].(types.String); ok {
			ids = append(ids, id.ValueString())
		}
	}
	return ids
}

// readImported reads one listed object the way Read does after an import:
// a state with nothing but the ID attributes. It reports false when the
// object is gone.
func (r *listResource) readImported(ctx context.Context, req list.ListRequest, o listedObject, result *list.ListResult) bool {
	state := tfsdk.State{Schema: req.ResourceSchema, Raw: tftypes.NewValue(req.ResourceSchema.Type().TerraformType(ctx), nil)}
	for i, p := range r.spec.parts {
		result.Diagnostics.Append(state.SetAttribute(ctx, path.Root(p.name), o.parts[i])...)
	}
	if result.Diagnostics.HasError() {
		return true
	}
	readResp := resource.ReadResponse{State: state}
	r.inner.Read(ctx, resource.ReadRequest{State: state}, &readResp)
	result.Diagnostics.Append(readResp.Diagnostics...)
	if readResp.State.Raw.IsNull() && !readResp.Diagnostics.HasError() {
		return false
	}
	result.Resource = &tfsdk.Resource{Schema: req.ResourceSchema, Raw: readResp.State.Raw}
	return true
}

// Filters shared by several list resources.

const namePrefixDoc = "Only objects whose name starts with this text (letter case matters)."

func namePrefixFilter() listschema.StringAttribute {
	return listschema.StringAttribute{Optional: true, MarkdownDescription: namePrefixDoc, Validators: []validator.String{stringvalidator.LengthAtLeast(1)}}
}

// listFilters reads a list block's configuration into a struct.
func listFilters[T any](ctx context.Context, config tfsdk.Config) (T, diag.Diagnostics) {
	var filters T
	diags := config.Get(ctx, &filters)
	return filters, diags
}

func hasPrefix(name string, prefix types.String) bool {
	return !known(prefix) || strings.HasPrefix(name, prefix.ValueString())
}

func listError(diags *diag.Diagnostics, what string, err error) {
	addAPIError(diags, "list "+what, err)
}

func stringParts(ids ...string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = types.StringValue(id)
	}
	return out
}

// Monitors.

type monitorListFilters struct {
	NamePrefix types.String `tfsdk:"name_prefix"`
	Tag        types.String `tfsdk:"tag"`
}

// monitorLister finds the monitors of one type.
func monitorLister(spec *monitorSpec) lister {
	return lister{
		description: "Finds the organization's " + spec.catalog.Label + " monitors (`" + spec.name + "`), newest first, optionally with one tag or a name prefix.",
		filters: map[string]listschema.Attribute{
			"name_prefix": namePrefixFilter(),
			"tag": listschema.StringAttribute{
				Optional: true, MarkdownDescription: "Only monitors with this tag.",
				Validators: []validator.String{stringvalidator.RegexMatches(tagPattern, "must be a tag: lower-case letters, digits, `:` and `-`, up to 32 characters")},
			},
		},
		list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
			f, diags := listFilters[monitorListFilters](ctx, config)
			if diags.HasError() {
				return nil, diags
			}
			monitors, err := c.ListMonitors(ctx, client.MonitorListOptions{
				Type: spec.name, Tag: f.Tag.ValueString(), Query: f.NamePrefix.ValueString(),
			})
			if err != nil {
				listError(&diags, "monitors", err)
				return nil, diags
			}
			var out []listedObject
			for _, m := range monitors {
				if m.Type == spec.name && hasPrefix(m.Name, f.NamePrefix) {
					out = append(out, listedObject{parts: stringParts(m.ID), display: m.Name})
				}
			}
			return out, diags
		},
		monitors: true,
	}
}

// Alert rules.

type alertRuleListFilters struct {
	MonitorIDs        types.List   `tfsdk:"monitor_ids"`
	MonitorTag        types.String `tfsdk:"monitor_tag"`
	MonitorNamePrefix types.String `tfsdk:"monitor_name_prefix"`
	System            types.Bool   `tfsdk:"system"`
}

var alertRuleLister = lister{
	description: "Finds the alert rules of the organization's monitors, including the default rules a monitor is created with " +
		"(imported with `adopt_system_rule = true`). Filter by the monitors they belong to, and by whether they are default rules.",
	filters: map[string]listschema.Attribute{
		"monitor_ids": listschema.ListAttribute{
			Optional: true, ElementType: types.StringType, MarkdownDescription: "Only rules of these monitors (IDs).",
			Validators: []validator.List{listvalidator.ValueStringsAre(uuidValidator{})},
		},
		"monitor_tag": listschema.StringAttribute{
			Optional: true, MarkdownDescription: "Only rules of monitors with this tag.",
			Validators: []validator.String{stringvalidator.RegexMatches(tagPattern, "must be a tag: lower-case letters, digits, `:` and `-`, up to 32 characters")},
		},
		"monitor_name_prefix": listschema.StringAttribute{
			Optional: true, MarkdownDescription: "Only rules of monitors whose name starts with this text (letter case matters).",
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		},
		"system": listschema.BoolAttribute{
			Optional: true, MarkdownDescription: "`true`: only the default rules monitors are created with; `false`: only rules added later. Left out, both.",
		},
	},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[alertRuleListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		var only []string
		if known(f.MonitorIDs) {
			diags.Append(f.MonitorIDs.ElementsAs(ctx, &only, false)...)
			if diags.HasError() {
				return nil, diags
			}
		}
		monitors, err := c.ListMonitors(ctx, client.MonitorListOptions{Tag: f.MonitorTag.ValueString(), Query: f.MonitorNamePrefix.ValueString()})
		if err != nil {
			listError(&diags, "monitors", err)
			return nil, diags
		}
		var selected []client.Monitor
		for _, m := range monitors {
			if hasPrefix(m.Name, f.MonitorNamePrefix) && (only == nil || slices.ContainsFunc(only, func(id string) bool { return strings.EqualFold(id, m.ID) })) {
				selected = append(selected, m)
			}
		}
		// The rules of every selected monitor are read below, one monitor
		// at a time: read the monitors by ID first, 100 per request.
		ids := make([]string, len(selected))
		for i, m := range selected {
			ids[i] = m.ID
		}
		c.PrefetchMonitors(ctx, ids)
		var out []listedObject
		for _, m := range selected {
			rules, err := c.ListAlertRules(ctx, m.ID)
			if client.IsNotFound(err) {
				continue // deleted since the listing
			}
			if err != nil {
				listError(&diags, "the alert rules of monitor "+m.ID, err)
				return nil, diags
			}
			for _, rule := range rules {
				if known(f.System) && rule.IsSystem != f.System.ValueBool() {
					continue
				}
				out = append(out, listedObject{parts: stringParts(m.ID, rule.ID), display: m.Name + ": " + rule.Name})
			}
		}
		return out, diags
	},
}

// Notification channels.

type channelListFilters struct {
	NamePrefix types.String `tfsdk:"name_prefix"`
	Type       types.String `tfsdk:"type"`
	IsDefault  types.Bool   `tfsdk:"is_default"`
}

var channelLister = lister{
	description: "Finds the notification channels of the organization, optionally of one type. Credentials are never read: " +
		"the generated configuration has none, and the channel keeps the ones stored in WatchFor until the configuration sets them.",
	filters: map[string]listschema.Attribute{
		"name_prefix": namePrefixFilter(),
		"type": listschema.StringAttribute{
			Optional: true, MarkdownDescription: "Only channels of this type, e.g. `slack`.",
			Validators: []validator.String{stringvalidator.OneOf(channelTypeNames()...)},
		},
		"is_default": listschema.BoolAttribute{
			Optional: true, MarkdownDescription: "`true`: only the organization's default channel; `false`: every channel but that one. Left out, all. " +
				"The default channel cannot be deleted, so a configuration that manages it cannot be destroyed as a whole.",
		},
	},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[channelListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		channels, err := c.ListNotificationChannels(ctx)
		if err != nil {
			listError(&diags, "notification channels", err)
			return nil, diags
		}
		var out []listedObject
		for _, ch := range channels {
			if !hasPrefix(ch.Name, f.NamePrefix) || (known(f.Type) && ch.Type != f.Type.ValueString()) ||
				(known(f.IsDefault) && ch.IsDefault != f.IsDefault.ValueBool()) {
				continue
			}
			out = append(out, listedObject{parts: []any{types.Int64Value(ch.ID)}, display: ch.Name + " (" + ch.Type + ")"})
		}
		return out, diags
	},
}

// Contacts and contact groups.

type namePrefixListFilters struct {
	NamePrefix types.String `tfsdk:"name_prefix"`
}

var contactLister = lister{
	description: "Finds the contacts of the organization.",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		contacts, err := c.ListContacts(ctx)
		if err != nil {
			listError(&diags, "contacts", err)
			return nil, diags
		}
		var out []listedObject
		for _, ct := range contacts {
			if hasPrefix(ct.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: stringParts(ct.ID), display: ct.Name + " <" + ct.Email + ">"})
			}
		}
		return out, diags
	},
}

type contactGroupListFilters struct {
	NamePrefix types.String `tfsdk:"name_prefix"`
	IsDefault  types.Bool   `tfsdk:"is_default"`
}

var contactGroupLister = lister{
	description: "Finds the contact groups of the organization.",
	filters: map[string]listschema.Attribute{
		"name_prefix": namePrefixFilter(),
		"is_default": listschema.BoolAttribute{
			Optional: true, MarkdownDescription: "`true`: only the organization's default group; `false`: every group but that one. Left out, all. " +
				"The default group cannot be deleted, so a configuration that manages it cannot be destroyed as a whole.",
		},
	},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[contactGroupListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		groups, err := c.ListContactGroups(ctx)
		if err != nil {
			listError(&diags, "contact groups", err)
			return nil, diags
		}
		var out []listedObject
		for _, g := range groups {
			if !hasPrefix(g.Name, f.NamePrefix) || (known(f.IsDefault) && g.IsDefault != f.IsDefault.ValueBool()) {
				continue
			}
			out = append(out, listedObject{parts: stringParts(g.ID), display: g.Name})
		}
		return out, diags
	},
}

// Homes. Both resources of a home are found by the home.

func homeLister(what string) lister {
	return lister{
		description: "Finds " + what + " of the organization's homes: one result per home. Homes themselves are registered by Home Assistant.",
		filters: map[string]listschema.Attribute{"name_prefix": listschema.StringAttribute{
			Optional: true, MarkdownDescription: "Only homes whose name starts with this text (letter case matters).",
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		}},
		list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
			f, diags := listFilters[namePrefixListFilters](ctx, config)
			if diags.HasError() {
				return nil, diags
			}
			homes, err := c.ListHomes(ctx)
			if err != nil {
				listError(&diags, "homes", err)
				return nil, diags
			}
			var out []listedObject
			for _, h := range homes {
				if hasPrefix(h.Name, f.NamePrefix) {
					out = append(out, listedObject{parts: stringParts(h.ID), display: h.Name})
				}
			}
			return out, diags
		},
	}
}

// Maintenance windows.

var maintenanceWindowLister = lister{
	description: "Finds the maintenance windows of the organization: upcoming, running, recurring and ended ones.",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		windows, err := c.ListMaintenanceWindows(ctx)
		if err != nil {
			listError(&diags, "maintenance windows", err)
			return nil, diags
		}
		var out []listedObject
		for _, w := range windows {
			if hasPrefix(w.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: stringParts(w.ID), display: w.Name})
			}
		}
		return out, diags
	},
}

// Groups of sandboxes.

var sandboxGroupLister = lister{
	description: "Finds the groups of sandboxes of the organization. Their keys (`watchfor_sandbox_key`) cannot be read back and are not listed.",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		groups, err := c.ListSandboxGroups(ctx)
		if err != nil {
			listError(&diags, "groups of sandboxes", err)
			return nil, diags
		}
		var out []listedObject
		for _, g := range groups {
			if hasPrefix(g.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: stringParts(g.ID), display: g.Name})
			}
		}
		return out, diags
	},
}

// Status pages.

var statusPageLister = lister{
	description: "Finds the status pages of the organization. Their components are separate resources (`watchfor_status_page_component`).",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		pages, err := c.ListStatusPages(ctx)
		if err != nil {
			listError(&diags, "status pages", err)
			return nil, diags
		}
		var out []listedObject
		for _, p := range pages {
			if hasPrefix(p.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: stringParts(p.ID), display: fmt.Sprintf("%s (/%s)", p.Name, p.Slug)})
			}
		}
		return out, diags
	},
}

// On-call.

var onCallScheduleLister = lister{
	description: "Finds the on-call schedules of the organization.",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		schedules, err := c.ListOnCallSchedules(ctx)
		if err != nil {
			listError(&diags, "on-call schedules", err)
			return nil, diags
		}
		var out []listedObject
		for _, s := range schedules {
			if hasPrefix(s.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: []any{types.Int64Value(s.ID)}, display: s.Name})
			}
		}
		return out, diags
	},
}

var escalationPolicyLister = lister{
	description: "Finds the escalation policies of the organization.",
	filters:     map[string]listschema.Attribute{"name_prefix": namePrefixFilter()},
	list: func(ctx context.Context, c *client.Client, config tfsdk.Config) ([]listedObject, diag.Diagnostics) {
		f, diags := listFilters[namePrefixListFilters](ctx, config)
		if diags.HasError() {
			return nil, diags
		}
		policies, err := c.ListEscalationPolicies(ctx)
		if err != nil {
			listError(&diags, "escalation policies", err)
			return nil, diags
		}
		var out []listedObject
		for _, p := range policies {
			if hasPrefix(p.Name, f.NamePrefix) {
				out = append(out, listedObject{parts: []any{types.Int64Value(p.ID)}, display: p.Name})
			}
		}
		return out, diags
	},
}
