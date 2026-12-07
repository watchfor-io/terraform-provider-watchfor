package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/settings"
)

var (
	_ resource.Resource                   = (*notificationChannelResource)(nil)
	_ resource.ResourceWithConfigure      = (*notificationChannelResource)(nil)
	_ resource.ResourceWithImportState    = (*notificationChannelResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*notificationChannelResource)(nil)
	_ resource.ResourceWithValidateConfig = (*notificationChannelResource)(nil)
)

type notificationChannelResource struct {
	client *client.Client
}

func newNotificationChannelResource() resource.Resource {
	return &notificationChannelResource{}
}

type notificationChannelModel struct {
	ID              types.Int64       `tfsdk:"id"`
	Name            types.String      `tfsdk:"name"`
	Type            types.String      `tfsdk:"type"`
	Enabled         types.Bool        `tfsdk:"enabled"`
	IsDefault       types.Bool        `tfsdk:"is_default"`
	SeverityFilter  types.Set         `tfsdk:"severity_filter"`
	ContactGroupIDs types.Set         `tfsdk:"contact_group_ids"`
	CreatedAt       timetypes.RFC3339 `tfsdk:"created_at"`

	channelSettings
}

// settings returns the settings object of the channel's own type. ok is
// false for email, which has none.
func (m *notificationChannelModel) settings() (*types.Object, settings.Type, bool) {
	t, ok := channelType(m.Type.ValueString())
	if !ok {
		return nil, settings.Type{}, false
	}
	return m.object(t.Name), t, true
}

func channelBlockDescription(t settings.Type) string {
	return "Settings of a `" + t.Name + "` channel (" + t.Label + "). Valid only with `type = \"" + t.Name + "\"`."
}

func (r *notificationChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_notification_channel"
}

func (r *notificationChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	typeNames := channelTypeNames()
	blocks := make(map[string]schema.Block, len(channelTypes))
	for _, t := range channelTypes {
		blocks[t.Name] = t.Block(t.Name, channelBlockDescription(t))
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "A notification channel: where incidents are delivered (Slack, email, PagerDuty, a webhook, …).\n\n" +
			"A channel delivers for contact groups. A monitor notifies its contact groups (`notification_group_ids`), and every enabled channel of those " +
			"groups receives the incident: `contact_group_ids` is the alert route. The [Alert routing](../guides/alert-routing.md) guide shows the whole chain.\n\n" +
			"The settings of the channel's type go in the block of the same name (`slack { … }` for `type = \"slack\"`); `email` has none. " +
			"Credentials are never read back from the API. See [State and secrets](../guides/state-and-secrets.md).",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "ID of the channel. A whole number, unlike the UUIDs of other objects.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name of the channel, 1–100 characters. Unique among the channels of the same type in the organization, ignoring case: " +
					"a second one is refused with a conflict.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Channel type. One of: `" + strings.Join(typeNames, "`, `") + "`. Changing it replaces the channel.",
				Validators:          []validator.String{stringvalidator.OneOf(typeNames...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"contact_group_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				MarkdownDescription: "IDs of the contact groups the channel delivers for. Left out, a new channel is linked to the organization's default contact group. " +
					"An empty set links no group: the channel then receives nothing, and the API says so in a warning. An `email` channel needs at least one group: " +
					"it mails the members of its groups.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(50),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"severity_filter": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Which incident severities the channel delivers: `critical`, `warning`, or both. Left out, a new channel delivers both.",
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf("critical", "warning")),
				},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Whether the channel delivers. `false` keeps its settings and delivers nothing. Left out, the channel keeps the state it has (a new channel is on).",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"is_default": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether this is the organization's default channel. Read-only: the default is chosen with " +
					"[`watchfor_default_notification_channel`](default_notification_channel.md). The default channel cannot be deleted.",
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the channel was created (RFC 3339, UTC).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: blocks,
	}
}

func (r *notificationChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *notificationChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Invalid import ID", "A notification channel is imported by its ID, a whole number such as 500. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// ValidateConfig checks what can be checked without the API and without
// the state: the settings block matches the type, and the settings a
// channel of the type cannot be without are there. Unknown values are
// skipped. Credentials are checked in ModifyPlan: an imported channel has
// them on the server and need not have them in the configuration.
func (r *notificationChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config notificationChannelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !known(config.Type) {
		return
	}
	typ := config.Type.ValueString()

	for _, t := range channelTypes {
		if t.Name == typ || config.object(t.Name).IsNull() {
			continue
		}
		detail := fmt.Sprintf("`%s` holds the settings of a `%s` channel, but `type` is %q.", t.Name, t.Name, typ)
		if typ == channelTypeEmail {
			detail += " An `email` channel has no settings; remove the block, or change `type`."
		} else {
			detail += fmt.Sprintf(" Put the settings in a `%s { … }` block, or change `type`.", typ)
		}
		resp.Diagnostics.AddAttributeError(path.Root(t.Name), "Settings do not match the channel type", detail)
	}

	if typ == channelTypeEmail && known(config.ContactGroupIDs) && len(config.ContactGroupIDs.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("contact_group_ids"), "An email channel needs a contact group",
			"An `email` channel mails the members of its contact groups; without a group it has nobody to mail. List at least one group, or leave the attribute out to use the default group.")
	}

	t, ok := channelType(typ)
	if !ok {
		return // email, or a type the attribute's own validator reports
	}
	object := config.object(t.Name)
	if object.IsUnknown() {
		return
	}
	var attrs map[string]attr.Value
	if !object.IsNull() {
		attrs = object.Attributes()
	}
	var missing []string
	for _, f := range t.Fields {
		if f.Required && !f.Secret && (attrs == nil || attrs[f.Attr].IsNull()) {
			missing = append(missing, "`"+f.Attr+"`")
		}
	}
	switch {
	case len(missing) == 0:
	case object.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root(t.Name), "Missing channel settings",
			fmt.Sprintf("A `%s` channel needs a `%s { … }` block with %s.", typ, typ, strings.Join(missing, " and ")))
	default:
		resp.Diagnostics.AddAttributeError(path.Root(t.Name), "Missing channel setting",
			fmt.Sprintf("A `%s` channel needs %s.", typ, strings.Join(missing, " and ")))
	}
}

func (r *notificationChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	var plan, config notificationChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	var state *notificationChannelModel
	if !req.State.Raw.IsNull() {
		state = &notificationChannelModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	checkChannelCredentials(config, state, &resp.Diagnostics)

	// Read-only, and not touched by an update of this channel: the plan
	// keeps the value of the state instead of "known after apply". The
	// flag moves through watchfor_default_notification_channel, which a
	// refresh picks up.
	if state != nil && plan.IsDefault.IsUnknown() {
		plan.IsDefault = state.IsDefault
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
	}
}

// checkChannelCredentials reports a credential the channel's type cannot be
// without and the configuration does not give.
//
// A new channel needs it. A channel that exists needs it only when this
// configuration has managed it so far: an imported channel has its
// credential on the server, where it stays until the configuration sets one.
// state is nil when the channel is being created.
func checkChannelCredentials(config notificationChannelModel, state *notificationChannelModel, diags *diag.Diagnostics) {
	if !known(config.Type) {
		return
	}
	t, ok := channelType(config.Type.ValueString())
	if !ok {
		return
	}
	object := config.object(t.Name)
	if object.IsUnknown() {
		return
	}
	var attrs, prior map[string]attr.Value
	if !object.IsNull() {
		attrs = object.Attributes()
	}
	creating := state == nil || !state.Type.Equal(config.Type) // a new type replaces the channel
	if !creating && !state.object(t.Name).IsNull() {
		prior = state.object(t.Name).Attributes()
	}
	set := func(values map[string]attr.Value, name string) bool {
		return values != nil && values[name] != nil && !values[name].IsNull()
	}
	for _, f := range t.Fields {
		if !f.Secret || !f.Required {
			continue
		}
		writeOnly, version := secret.WriteOnlyName(f.Attr), secret.VersionName(f.Attr)
		switch {
		case set(attrs, f.Attr) || set(attrs, writeOnly):
		case creating:
			diags.AddAttributeError(path.Root(t.Name), "Missing channel credential",
				fmt.Sprintf("A `%s` channel needs `%s`: set `%s` with `%s`, or `%s`.", t.Name, f.Attr, writeOnly, version, f.Attr))
		case set(prior, f.Attr) || set(prior, version):
			diags.AddAttributeError(path.Root(t.Name), "A channel credential cannot be removed",
				fmt.Sprintf("`%s` was set by this configuration, and a `%s` channel cannot be without it. Keep `%s` with `%s`, or `%s`.",
					f.Attr, t.Name, writeOnly, version, f.Attr))
		}
	}
}

func (r *notificationChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config notificationChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.NotificationChannelCreate{
		Name: plan.Name.ValueString(),
		Type: plan.Type.ValueString(),
	}
	if object, t, ok := plan.settings(); ok {
		body.Config = map[string]string{}
		for key, value := range t.Expand(*object, *config.object(t.Name)) {
			if s, isString := value.(string); isString {
				body.Config[key] = s
			}
		}
	}
	if known(plan.ContactGroupIDs) {
		ids := setStrings(plan.ContactGroupIDs)
		if ids == nil {
			ids = []string{}
		}
		body.ContactGroupIDs = &ids
	}
	if known(plan.SeverityFilter) {
		body.SeverityFilter = setStrings(plan.SeverityFilter)
	}
	if known(plan.Enabled) {
		body.Enabled = plan.Enabled.ValueBoolPointer()
	}

	created, err := r.client.CreateNotificationChannel(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		r.addWriteError(&resp.Diagnostics, "create the notification channel", err)
		return
	}
	channel := created
	warnings := created.Warnings

	state, diags := channelApplied(plan, channel)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() {
		return
	}
	if problems := channelMismatches(plan, channel); len(problems) > 0 {
		outcome := "The channel was not created."
		if err := r.client.DeleteNotificationChannel(ctx, channel.ID); err != nil {
			outcome = "The channel exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the notification channel that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the notification channel as configured", storedDifferently(problems, outcome))
		return
	}
	addChannelWarnings(&resp.Diagnostics, warnings)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *notificationChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state notificationChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	channel, err := r.client.GetNotificationChannel(ctx, state.ID.ValueInt64())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("read notification channel %d", state.ID.ValueInt64()), err)
		return
	}
	refreshed, diags := channelFromAPI(state, channel, state.Name.IsNull())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *notificationChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config notificationChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()

	var patch client.NotificationChannelUpdate
	if !plan.Name.Equal(state.Name) {
		patch.Name = client.Value(plan.Name.ValueString())
	}
	if object, t, ok := plan.settings(); ok {
		// A changed setting sends the channel's credentials with it: the
		// API refuses to move a stored credential to a new address.
		changes := t.ExpandChanges(*state.object(t.Name), *object, *config.object(t.Name), false)
		if len(changes) > 0 {
			patch.Config = make(map[string]*string, len(changes))
			for key, value := range changes {
				if s, isString := value.(string); isString {
					patch.Config[key] = &s
				} else {
					patch.Config[key] = nil
				}
			}
		}
	}
	if known(plan.ContactGroupIDs) && !plan.ContactGroupIDs.Equal(state.ContactGroupIDs) {
		ids := setStrings(plan.ContactGroupIDs)
		if ids == nil {
			ids = []string{}
		}
		patch.ContactGroupIDs = client.Value(ids)
	}
	if known(plan.SeverityFilter) && !plan.SeverityFilter.Equal(state.SeverityFilter) {
		patch.SeverityFilter = client.Value(setStrings(plan.SeverityFilter))
	}
	if known(plan.Enabled) && !plan.Enabled.Equal(state.Enabled) {
		patch.Enabled = client.Value(plan.Enabled.ValueBool())
	}
	if patch.IsEmpty() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateNotificationChannel(ctx, id, patch)
	if err != nil {
		r.addWriteError(&resp.Diagnostics, fmt.Sprintf("update notification channel %d", id), err)
		return
	}
	problems := channelMismatches(plan, updated)
	if len(problems) > 0 {
		if actual, diags := channelFromAPI(plan, updated, false); !diags.HasError() {
			resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		}
		resp.Diagnostics.AddError("The API did not store the notification channel as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next, diags := channelApplied(plan, updated)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() {
		return
	}
	addChannelWarnings(&resp.Diagnostics, updated.Warnings)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *notificationChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state notificationChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	err := r.client.DeleteNotificationChannel(ctx, id)
	if client.IsConflict(err) {
		resp.Diagnostics.AddError("The default channel cannot be deleted",
			fmt.Sprintf("The API refused to delete notification channel %d: %s\n\n"+
				"An organization always has one default channel. Point `watchfor_default_notification_channel` at another channel, apply, "+
				"and destroy this one in a second step. (Without that resource: make another channel the default in the dashboard.)", id, apiMessage(err)))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("delete notification channel %d", id), err)
	}
}

// addWriteError reports a failed create or update. The API uses 409 for two
// different things; the message says which, and this adds the way out.
func (r *notificationChannelResource) addWriteError(diags *diag.Diagnostics, action string, err error) {
	if !client.IsConflict(err) {
		addAPIError(diags, action, err)
		return
	}
	diags.AddError("The notification channel conflicts with an existing one",
		"The API refused to "+action+": "+apiMessage(err)+"\n\n"+
			"A channel is refused when\n\n"+
			"  - another channel of the same type has the same name (names are compared ignoring case). Choose another name, or bring the existing "+
			"channel under Terraform: terraform import <address> <id> (the ID is in the message above);\n"+
			"  - another `webhook` channel has the same `url`, contact groups and severities, which would notify twice. "+
			"Change `url`, `contact_group_ids` or `severity_filter`, or remove one of the two.")
}

func addChannelWarnings(diags *diag.Diagnostics, warnings []string) {
	for _, w := range warnings {
		diags.AddWarning("Notification channel saved with a warning", w)
	}
}

// channelFromAPI maps an API channel to the resource model. prior decides
// which settings are tracked (see package settings); with importing true
// everything is read.
func channelFromAPI(prior notificationChannelModel, ch *client.NotificationChannel, importing bool) (notificationChannelModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	cfg, err := settings.DecodeConfig(ch.Config)
	if err != nil {
		diags.AddError("Unexpected API response", fmt.Sprintf("Notification channel %d: %s", ch.ID, err))
		return prior, diags
	}
	out := notificationChannelModel{
		ID:              types.Int64Value(ch.ID),
		Name:            types.StringValue(ch.Name),
		Type:            types.StringValue(ch.Type),
		Enabled:         types.BoolValue(ch.Enabled),
		IsDefault:       types.BoolValue(ch.IsDefault),
		SeverityFilter:  stringSet(ch.SeverityFilter),
		ContactGroupIDs: stringSet(ch.ContactGroupIDs),
		CreatedAt:       timestamp(&ch.CreatedAt, &diags),
	}
	for _, t := range channelTypes {
		object := types.ObjectNull(t.AttrTypes())
		if t.Name == ch.Type {
			object = t.Flatten(*prior.object(t.Name), cfg, importing)
		}
		*out.object(t.Name) = object
	}
	return out, diags
}

// channelApplied is the state after a write: the plan, with the values only
// the server knows filled in.
func channelApplied(plan notificationChannelModel, ch *client.NotificationChannel) (notificationChannelModel, diag.Diagnostics) {
	stored, diags := channelFromAPI(plan, ch, false)
	if diags.HasError() {
		return plan, diags
	}
	state := plan
	state.ID = stored.ID
	state.CreatedAt = stored.CreatedAt
	if plan.Enabled.IsUnknown() {
		state.Enabled = stored.Enabled
	}
	if plan.IsDefault.IsUnknown() {
		state.IsDefault = stored.IsDefault
	}
	if plan.SeverityFilter.IsUnknown() {
		state.SeverityFilter = stored.SeverityFilter
	}
	if plan.ContactGroupIDs.IsUnknown() {
		state.ContactGroupIDs = stored.ContactGroupIDs
	}
	return state, diags
}

// channelMismatches compares what the configuration set with what the API
// stored. is_default is not compared: it is read-only here, and may rightly
// move to or from this channel in the same apply.
func channelMismatches(plan notificationChannelModel, ch *client.NotificationChannel) []string {
	stored, diags := channelFromAPI(plan, ch, false)
	if diags.HasError() {
		return nil // reported by the caller through channelApplied
	}
	var out []string
	check := func(name string, want, got attr.Value) {
		if known(want) && !want.Equal(got) {
			out = append(out, fmt.Sprintf("%s: configured %s, the API stored %s", name, want, got))
		}
	}
	check("name", plan.Name, stored.Name)
	check("enabled", plan.Enabled, stored.Enabled)
	check("severity_filter", plan.SeverityFilter, stored.SeverityFilter)
	check("contact_group_ids", plan.ContactGroupIDs, stored.ContactGroupIDs)
	if object, t, ok := plan.settings(); ok {
		out = append(out, t.Mismatches(*object, *stored.object(t.Name))...)
	}
	return out
}
