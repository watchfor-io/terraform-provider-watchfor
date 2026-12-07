package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The two "default" settings of an organization: which notification channel
// and which contact group is the default one.
//
// Each is a setting there is exactly one of, that can be moved and never
// cleared. That is not an attribute of a channel or a group (two of them
// could claim it, and none could give it up), so each is a resource of its
// own that only points: `watchfor_default_notification_channel` and
// `watchfor_default_contact_group`. See ARCHITECTURE.md, section 11.
//
// Destroying one of them changes nothing in WatchFor. There is no "no
// default" to go back to, and putting back whatever was the default before
// would be a guess: that object may be gone, and someone may have chosen the
// current one on purpose.

const defaultImportID = "default"

// ── watchfor_default_notification_channel ───────────────────────────────────

var (
	_ resource.Resource                = (*defaultChannelResource)(nil)
	_ resource.ResourceWithConfigure   = (*defaultChannelResource)(nil)
	_ resource.ResourceWithImportState = (*defaultChannelResource)(nil)
)

type defaultChannelResource struct {
	client *client.Client
}

func newDefaultNotificationChannelResource() resource.Resource {
	return &defaultChannelResource{}
}

type defaultChannelModel struct {
	ChannelID types.Int64 `tfsdk:"channel_id"`
}

func (r *defaultChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_default_notification_channel"
}

func (r *defaultChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Which notification channel is the organization's default channel. An organization always has exactly one, and the default channel cannot be deleted.\n\n" +
			"Declare this resource **once** per organization. It points at a channel and does nothing else:\n\n" +
			"- Creating it, or changing `channel_id`, makes that channel the default. The previous default loses the flag in the same step and is otherwise untouched.\n" +
			"- When someone makes another channel the default in the dashboard, the next plan shows the difference and puts it back.\n" +
			"- **Destroying it changes nothing in WatchFor.** The default cannot be cleared, only moved, so the channel it points at stays the default.\n\n" +
			"To delete the channel that is the default, point this resource at another channel first, apply, and delete the channel in a second step.",
		Attributes: map[string]schema.Attribute{
			"channel_id": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "ID of the notification channel that is the default.",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
		},
	}
}

func (r *defaultChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState takes the fixed ID "default": there is one such setting, and
// Read finds the channel.
func (r *defaultChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != defaultImportID {
		resp.Diagnostics.AddError("Invalid import ID",
			"The default notification channel of the organization is imported with the fixed ID `default`; the channel is then read from the API. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("channel_id"), types.Int64Null())...)
}

func (r *defaultChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan defaultChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.set(ctx, plan.ChannelID.ValueInt64(), &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *defaultChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan defaultChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.set(ctx, plan.ChannelID.ValueInt64(), &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// set makes the channel the default and reports whether it is.
func (r *defaultChannelResource) set(ctx context.Context, id int64, diags *diag.Diagnostics) bool {
	channel, err := r.client.UpdateNotificationChannel(ctx, id, client.NotificationChannelUpdate{IsDefault: client.Value(true)})
	switch {
	case client.IsNotFound(err):
		diags.AddAttributeError(path.Root("channel_id"), "Notification channel not found",
			fmt.Sprintf("This organization has no notification channel with the ID %d.", id))
		return false
	case err != nil:
		addAPIError(diags, fmt.Sprintf("make notification channel %d the default", id), err)
		return false
	case !channel.IsDefault:
		diags.AddError("The API did not make the channel the default",
			fmt.Sprintf("The request to make notification channel %d the default was accepted, but the channel is not the default.", id))
		return false
	}
	return true
}

func (r *defaultChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state defaultChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Usually nothing has changed, and the channel in the state answers
	// with one request. Otherwise the list says where the default went.
	if known(state.ChannelID) {
		channel, err := r.client.GetNotificationChannel(ctx, state.ChannelID.ValueInt64())
		if err == nil && channel.IsDefault {
			return
		}
		if err != nil && !client.IsNotFound(err) {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("read notification channel %d", state.ChannelID.ValueInt64()), err)
			return
		}
	}
	channels, err := r.client.ListNotificationChannels(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the notification channels", err)
		return
	}
	for _, ch := range channels {
		if ch.IsDefault {
			state.ChannelID = types.Int64Value(ch.ID)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	// No default at all: the setting is not there to manage.
	resp.State.RemoveResource(ctx)
}

func (r *defaultChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state defaultChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("The default notification channel is unchanged",
		fmt.Sprintf("Notification channel %d stays the organization's default channel: the default cannot be cleared, only moved. "+
			"Terraform no longer manages which channel it is.", state.ChannelID.ValueInt64()))
}

// ── watchfor_default_contact_group ──────────────────────────────────────────

var (
	_ resource.Resource                = (*defaultContactGroupResource)(nil)
	_ resource.ResourceWithConfigure   = (*defaultContactGroupResource)(nil)
	_ resource.ResourceWithImportState = (*defaultContactGroupResource)(nil)
)

type defaultContactGroupResource struct {
	client *client.Client
}

func newDefaultContactGroupResource() resource.Resource {
	return &defaultContactGroupResource{}
}

type defaultContactGroupModel struct {
	ContactGroupID types.String `tfsdk:"contact_group_id"`
}

func (r *defaultContactGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_default_contact_group"
}

func (r *defaultContactGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Which contact group is the organization's default group: the one a new monitor notifies, and a new notification channel delivers for, " +
			"when they name no group. An organization always has exactly one, and the default group cannot be deleted.\n\n" +
			"Declare this resource **once** per organization. It points at a group and does nothing else:\n\n" +
			"- Creating it, or changing `contact_group_id`, makes that group the default. The previous default loses the flag in the same step and is otherwise untouched; " +
			"monitors and channels that already use it keep using it.\n" +
			"- When someone makes another group the default in the dashboard, the next plan shows the difference and puts it back.\n" +
			"- **Destroying it changes nothing in WatchFor.** The default cannot be cleared, only moved, so the group it points at stays the default.\n\n" +
			"To delete the group that is the default, point this resource at another group first, apply, and delete the group in a second step.\n\n" +
			"To only read the default group, use the [`watchfor_contact_group`](../data-sources/contact_group.md) data source with `default = true`.",
		Attributes: map[string]schema.Attribute{
			"contact_group_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the contact group that is the default.",
				Validators:          []validator.String{uuidValidator{}},
			},
		},
	}
}

func (r *defaultContactGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *defaultContactGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != defaultImportID {
		resp.Diagnostics.AddError("Invalid import ID",
			"The default contact group of the organization is imported with the fixed ID `default`; the group is then read from the API. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("contact_group_id"), types.StringNull())...)
}

func (r *defaultContactGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan defaultContactGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.set(ctx, plan.ContactGroupID.ValueString(), &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *defaultContactGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan defaultContactGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.set(ctx, plan.ContactGroupID.ValueString(), &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// set makes the group the default and reports whether it is.
func (r *defaultContactGroupResource) set(ctx context.Context, id string, diags *diag.Diagnostics) bool {
	group, err := r.client.UpdateContactGroup(ctx, id, client.ContactGroupUpdate{IsDefault: client.Value(true)})
	switch {
	case client.IsNotFound(err):
		diags.AddAttributeError(path.Root("contact_group_id"), "Contact group not found", "This organization has no contact group with the ID "+id+".")
		return false
	case err != nil:
		addAPIError(diags, "make contact group "+id+" the default", err)
		return false
	case !group.IsDefault:
		diags.AddError("The API did not make the group the default",
			"The request to make contact group "+id+" the default was accepted, but the group is not the default.")
		return false
	}
	return true
}

func (r *defaultContactGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state defaultContactGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(state.ContactGroupID) {
		group, err := r.client.GetContactGroup(ctx, state.ContactGroupID.ValueString())
		if err == nil && group.IsDefault {
			return
		}
		if err != nil && !client.IsNotFound(err) {
			addAPIError(&resp.Diagnostics, "read contact group "+state.ContactGroupID.ValueString(), err)
			return
		}
	}
	groups, err := r.client.ListContactGroups(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the contact groups", err)
		return
	}
	for _, g := range groups {
		if g.IsDefault {
			state.ContactGroupID = types.StringValue(g.ID)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *defaultContactGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state defaultContactGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("The default contact group is unchanged",
		"Contact group "+state.ContactGroupID.ValueString()+" stays the organization's default group: the default cannot be cleared, only moved. "+
			"Terraform no longer manages which group it is.")
}
