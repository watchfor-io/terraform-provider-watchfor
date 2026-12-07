package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/settings"
)

// ── watchfor_notification_channel ───────────────────────────────────────────

var (
	_ datasource.DataSource                     = (*notificationChannelDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*notificationChannelDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*notificationChannelDataSource)(nil)
)

type notificationChannelDataSource struct {
	client *client.Client
}

func newNotificationChannelDataSource() datasource.DataSource {
	return &notificationChannelDataSource{}
}

type notificationChannelDataModel struct {
	ID              types.Int64          `tfsdk:"id"`
	Name            types.String         `tfsdk:"name"`
	Type            types.String         `tfsdk:"type"`
	Enabled         types.Bool           `tfsdk:"enabled"`
	IsDefault       types.Bool           `tfsdk:"is_default"`
	SeverityFilter  types.Set            `tfsdk:"severity_filter"`
	ContactGroupIDs types.Set            `tfsdk:"contact_group_ids"`
	ConfigJSON      jsontypes.Normalized `tfsdk:"config_json"`
	CreatedAt       timetypes.RFC3339    `tfsdk:"created_at"`
}

func (d *notificationChannelDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_notification_channel"
}

func (d *notificationChannelDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One notification channel, looked up by `id` or by its `name`. Use it to read a channel that is managed elsewhere, " +
			"for example the organization's default channel that exists from the start.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "ID of the channel (a whole number). Exactly one of `id` and `name` must be set.",
			},
			"name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Name of the channel, exactly as it is stored. Names are unique per channel type only: set `type` as well when channels " +
					"of several types share the name. Exactly one of `id` and `name` must be set.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"type": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Channel type, e.g. `slack`. With `name`: only a channel of this type matches. One of: `" + strings.Join(channelTypeNames(), "`, `") + "`.",
				Validators:          []validator.String{stringvalidator.OneOf(channelTypeNames()...)},
			},
			"enabled":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the channel delivers."},
			"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the organization's default channel."},
			"severity_filter": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "The incident severities the channel delivers: `critical`, `warning`.",
			},
			"contact_group_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the contact groups the channel delivers for.",
			},
			"config_json": schema.StringAttribute{
				CustomType: jsontypes.NormalizedType{},
				Computed:   true,
				MarkdownDescription: "The settings of the channel's type as the API returns them, as JSON. Credentials and delivery addresses are masked " +
					"(`__redacted__`); the API never returns them.",
			},
			"created_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the channel was created (RFC 3339, UTC)."},
		},
	}
}

func (d *notificationChannelDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *notificationChannelDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *notificationChannelDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config notificationChannelDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var channel *client.NotificationChannel
	if known(config.Name) {
		name := config.Name.ValueString()
		all, err := d.client.ListNotificationChannels(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the notification channels", err)
			return
		}
		var matches []client.NotificationChannel
		for _, ch := range all {
			if ch.Name == name && (!known(config.Type) || ch.Type == config.Type.ValueString()) {
				matches = append(matches, ch)
			}
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Notification channel not found",
				"No notification channel of this organization is named "+quoted(name)+channelTypeHint(config.Type)+". The name must match exactly, including case.")
			return
		case 1:
			channel = &matches[0]
		default:
			found := make([]string, len(matches))
			for i, ch := range matches {
				found[i] = fmt.Sprintf("%d (%s)", ch.ID, ch.Type)
			}
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Several notification channels have this name",
				fmt.Sprintf("%d channels are named %s: %s. Set `type`, or look the channel up by `id`.", len(matches), quoted(name), strings.Join(found, ", ")))
			return
		}
	} else {
		id := config.ID.ValueInt64()
		ch, err := d.client.GetNotificationChannel(ctx, id)
		if client.IsNotFound(err) {
			resp.Diagnostics.AddAttributeError(path.Root("id"), "Notification channel not found", "This organization has no notification channel with the ID "+strconv.FormatInt(id, 10)+".")
			return
		}
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("read notification channel %d", id), err)
			return
		}
		if known(config.Type) && ch.Type != config.Type.ValueString() {
			resp.Diagnostics.AddAttributeError(path.Root("type"), "Notification channel has another type",
				fmt.Sprintf("Notification channel %d is a %s channel, not %s. Remove `type`, or correct it.", id, ch.Type, config.Type.ValueString()))
			return
		}
		channel = ch
	}

	state, diags := channelDataFromAPI(channel)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func channelTypeHint(typ types.String) string {
	if !known(typ) {
		return ""
	}
	return " with the type " + typ.ValueString()
}

// channelDerivedKeys are keys of a channel's config that the server derives
// from its contact groups. They are attributes of their own (or noise) and
// are left out of config_json.
var channelDerivedKeys = []string{"contact_group_id", "contact_group_ids", "to"}

func channelDataFromAPI(ch *client.NotificationChannel) (notificationChannelDataModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	cfg, err := settings.DecodeConfig(ch.Config)
	if err != nil {
		diags.AddError("Unexpected API response", fmt.Sprintf("Notification channel %d: %s", ch.ID, err))
		return notificationChannelDataModel{}, diags
	}
	for _, key := range channelDerivedKeys {
		delete(cfg, key)
	}
	encoded, err := marshalJSONObject(cfg)
	if err != nil {
		diags.AddError("Unexpected API response", fmt.Sprintf("Notification channel %d: encoding config: %s", ch.ID, err))
		return notificationChannelDataModel{}, diags
	}
	return notificationChannelDataModel{
		ID:              types.Int64Value(ch.ID),
		Name:            types.StringValue(ch.Name),
		Type:            types.StringValue(ch.Type),
		Enabled:         types.BoolValue(ch.Enabled),
		IsDefault:       types.BoolValue(ch.IsDefault),
		SeverityFilter:  stringSet(ch.SeverityFilter),
		ContactGroupIDs: stringSet(ch.ContactGroupIDs),
		ConfigJSON:      jsontypes.NewNormalizedValue(encoded),
		CreatedAt:       timestamp(&ch.CreatedAt, &diags),
	}, diags
}

// ── watchfor_notification_channels ──────────────────────────────────────────

var (
	_ datasource.DataSource              = (*notificationChannelsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*notificationChannelsDataSource)(nil)
)

type notificationChannelsDataSource struct {
	client *client.Client
}

func newNotificationChannelsDataSource() datasource.DataSource {
	return &notificationChannelsDataSource{}
}

type notificationChannelsModel struct {
	Type      types.String `tfsdk:"type"`
	IsDefault types.Bool   `tfsdk:"is_default"`
	IDs       types.List   `tfsdk:"ids"`
	Channels  types.List   `tfsdk:"channels"`
}

var channelSummaryAttrTypes = map[string]attr.Type{
	"id":                types.Int64Type,
	"name":              types.StringType,
	"type":              types.StringType,
	"enabled":           types.BoolType,
	"is_default":        types.BoolType,
	"severity_filter":   types.SetType{ElemType: types.StringType},
	"contact_group_ids": types.SetType{ElemType: types.StringType},
}

func (d *notificationChannelsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_notification_channels"
}

func (d *notificationChannelsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The notification channels of the organization, optionally filtered. Settings are not included; read one channel with " +
			"`watchfor_notification_channel` for those.",
		Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only channels of this type, e.g. `slack`.",
				Validators:          []validator.String{stringvalidator.OneOf(channelTypeNames()...)},
			},
			"is_default": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "`true` for the organization's default channel only, `false` for all others. Left out, both.",
			},
			"ids": schema.ListAttribute{
				ElementType:         types.Int64Type,
				Computed:            true,
				MarkdownDescription: "IDs of the matching channels, in the order of `channels`.",
			},
			"channels": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching channels, sorted by ID (oldest first).",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":         schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of the channel."},
						"name":       schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the channel."},
						"type":       schema.StringAttribute{Computed: true, MarkdownDescription: "Channel type."},
						"enabled":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the channel delivers."},
						"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the organization's default channel."},
						"severity_filter": schema.SetAttribute{ElementType: types.StringType, Computed: true,
							MarkdownDescription: "The incident severities the channel delivers."},
						"contact_group_ids": schema.SetAttribute{ElementType: types.StringType, Computed: true,
							MarkdownDescription: "IDs of the contact groups the channel delivers for."},
					},
				},
			},
		},
	}
}

func (d *notificationChannelsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *notificationChannelsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model notificationChannelsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := d.client.ListNotificationChannels(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the notification channels", err)
		return
	}

	// The API lists newest first; IDs grow with time. Oldest first is a
	// stable order: a new channel is added at the end.
	ids := []attr.Value{}
	channels := []attr.Value{}
	for i := len(all) - 1; i >= 0; i-- {
		ch := all[i]
		if known(model.Type) && ch.Type != model.Type.ValueString() {
			continue
		}
		if known(model.IsDefault) && ch.IsDefault != model.IsDefault.ValueBool() {
			continue
		}
		ids = append(ids, types.Int64Value(ch.ID))
		channels = append(channels, types.ObjectValueMust(channelSummaryAttrTypes, map[string]attr.Value{
			"id":                types.Int64Value(ch.ID),
			"name":              types.StringValue(ch.Name),
			"type":              types.StringValue(ch.Type),
			"enabled":           types.BoolValue(ch.Enabled),
			"is_default":        types.BoolValue(ch.IsDefault),
			"severity_filter":   stringSet(ch.SeverityFilter),
			"contact_group_ids": stringSet(ch.ContactGroupIDs),
		}))
	}
	model.IDs = types.ListValueMust(types.Int64Type, ids)
	model.Channels = types.ListValueMust(types.ObjectType{AttrTypes: channelSummaryAttrTypes}, channels)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
