package provider

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// ── watchfor_member ─────────────────────────────────────────────────────────

var (
	_ datasource.DataSource              = (*memberDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*memberDataSource)(nil)
)

type memberDataSource struct {
	client *client.Client
}

func newMemberDataSource() datasource.DataSource {
	return &memberDataSource{}
}

type memberDataModel struct {
	Email     types.String      `tfsdk:"email"`
	ID        types.String      `tfsdk:"id"`
	Name      types.String      `tfsdk:"name"`
	Role      types.String      `tfsdk:"role"`
	Reachable types.Bool        `tfsdk:"reachable"`
	JoinedAt  timetypes.RFC3339 `tfsdk:"joined_at"`
}

const memberReachable = "Whether the member can be paged: an enabled on-call contact method, or the app on a device with on-call pages switched on. " +
	"The contact methods themselves are never exposed."

func (d *memberDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member"
}

func (d *memberDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One member of the organization, found by email address. A member is a person with an account; on-call schedules, overrides and " +
			"escalation steps refer to members by `id`.\n\n" +
			"Members are invited, removed and given roles in the dashboard. This provider reads them.\n\n" +
			"A member is not a contact: a [`watchfor_contact`](../resources/contact.md) is an address that notifications are sent to, with or without an account.",
		Attributes: map[string]schema.Attribute{
			"email": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Email address of the member's account. Letter case does not matter.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(3)},
			},
			"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the member (UUID). Stable for as long as the account exists."},
			"name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the member, when the account has one."},
			"role":      schema.StringAttribute{Computed: true, MarkdownDescription: "Role in the organization: `owner`, `admin` or `member`."},
			"reachable": schema.BoolAttribute{Computed: true, MarkdownDescription: memberReachable},
			"joined_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the member joined the organization (RFC 3339, UTC)."},
		},
	}
}

func (d *memberDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *memberDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model memberDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	email := model.Email.ValueString()
	member, err := d.client.FindMemberByEmail(ctx, email)
	if err != nil {
		addAPIError(&resp.Diagnostics, "look up the member "+quoted(email), err)
		return
	}
	if member == nil {
		resp.Diagnostics.AddAttributeError(path.Root("email"), "Member not found",
			"No member of this organization has the email address "+quoted(email)+". A member is a person with an account who joined the organization; "+
				"invite them in the dashboard (Settings → Members). A contact is not a member.")
		return
	}
	// The configuration's spelling of the address stays; the account's own
	// spelling can differ in letter case.
	model.ID = types.StringValue(member.ID)
	model.Name = types.StringPointerValue(member.Name)
	model.Role = types.StringValue(member.Role)
	model.Reachable = types.BoolValue(member.Reachable)
	model.JoinedAt = timestamp(&member.JoinedAt, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// ── watchfor_members ────────────────────────────────────────────────────────

var (
	_ datasource.DataSource              = (*membersDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*membersDataSource)(nil)
)

type membersDataSource struct {
	client *client.Client
}

func newMembersDataSource() datasource.DataSource {
	return &membersDataSource{}
}

type membersDataModel struct {
	Role    types.String `tfsdk:"role"`
	IDs     types.List   `tfsdk:"ids"`
	Members types.List   `tfsdk:"members"`
}

var memberAttrTypes = map[string]attr.Type{
	"id":        types.StringType,
	"name":      types.StringType,
	"email":     types.StringType,
	"role":      types.StringType,
	"reachable": types.BoolType,
}

func (d *membersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_members"
}

func (d *membersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The members of the organization, optionally only those with one role. Use it to check a rotation before it is applied, " +
			"for example that everyone in it can be paged.",
		Attributes: map[string]schema.Attribute{
			"role": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only members with this role: `owner`, `admin` or `member`.",
				Validators:          []validator.String{stringvalidator.OneOf("owner", "admin", "member")},
			},
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the matching members, in the order of `members`.",
			},
			"members": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching members, sorted by email address.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the member (UUID)."},
						"name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the member, when the account has one."},
						"email":     schema.StringAttribute{Computed: true, MarkdownDescription: "Email address of the member's account."},
						"role":      schema.StringAttribute{Computed: true, MarkdownDescription: "Role in the organization: `owner`, `admin` or `member`."},
						"reachable": schema.BoolAttribute{Computed: true, MarkdownDescription: memberReachable},
					},
				},
			},
		},
	}
}

func (d *membersDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *membersDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model membersDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := d.client.ListMembers(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the members", err)
		return
	}
	// The API sorts by name, which people change. Addresses are stable.
	sort.SliceStable(all, func(i, j int) bool {
		a, b := strings.ToLower(all[i].Email), strings.ToLower(all[j].Email)
		if a != b {
			return a < b
		}
		return all[i].ID < all[j].ID
	})
	ids := []attr.Value{}
	members := []attr.Value{}
	for _, m := range all {
		if known(model.Role) && m.Role != model.Role.ValueString() {
			continue
		}
		ids = append(ids, types.StringValue(m.ID))
		members = append(members, types.ObjectValueMust(memberAttrTypes, map[string]attr.Value{
			"id":        types.StringValue(m.ID),
			"name":      types.StringPointerValue(m.Name),
			"email":     types.StringValue(m.Email),
			"role":      types.StringValue(m.Role),
			"reachable": types.BoolValue(m.Reachable),
		}))
	}
	model.IDs = types.ListValueMust(types.StringType, ids)
	model.Members = types.ListValueMust(types.ObjectType{AttrTypes: memberAttrTypes}, members)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
