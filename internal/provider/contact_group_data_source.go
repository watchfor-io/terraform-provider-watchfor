package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource                     = (*contactGroupDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*contactGroupDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*contactGroupDataSource)(nil)
	_ datasource.DataSourceWithValidateConfig   = (*contactGroupDataSource)(nil)
)

type contactGroupDataSource struct {
	client *client.Client
}

func newContactGroupDataSource() datasource.DataSource {
	return &contactGroupDataSource{}
}

type contactGroupDataModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Default     types.Bool   `tfsdk:"default"`
	Description types.String `tfsdk:"description"`
	IsDefault   types.Bool   `tfsdk:"is_default"`
	MemberCount types.Int64  `tfsdk:"member_count"`
	ContactIDs  types.Set    `tfsdk:"contact_ids"`
	Members     types.List   `tfsdk:"members"`
}

var contactGroupMemberAttrTypes = map[string]attr.Type{
	"id":    types.StringType,
	"name":  types.StringType,
	"email": types.StringType,
}

func (d *contactGroupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_group"
}

func (d *contactGroupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One contact group, found by `id`, by `name`, or as the organization's default group (`default = true`). Set exactly one of the three.\n\n" +
			"The default group is the one new monitors notify. It exists in every organization and cannot be deleted, so it is read with this data source " +
			"rather than created with a resource: `notification_group_ids = [data.watchfor_contact_group.default.id]`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "ID of the group (UUID).",
				Validators:          []validator.String{uuidValidator{}},
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Name of the group. The match is exact and case-sensitive.",
			},
			"default": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Set to `true` to read the organization's default group. `false` is not a filter and is refused.",
			},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description of the group, when it has one."},
			"is_default":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the organization's default group."},
			"member_count": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Number of contacts in the group.",
			},
			"contact_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the contacts in the group.",
			},
			"members": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The contacts in the group, sorted by name, then by ID.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":    schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the contact (UUID)."},
						"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the contact."},
						"email": schema.StringAttribute{Computed: true, MarkdownDescription: "Email address of the contact."},
					},
				},
			},
		},
	}
}

func (d *contactGroupDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

// ConfigValidators: a group is found in exactly one of three ways.
func (d *contactGroupDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name"), path.MatchRoot("default")),
	}
}

// ValidateConfig refuses `default = false`: it would count as one of the
// three ways and find nothing.
func (d *contactGroupDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var config contactGroupDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(config.Default) && !config.Default.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("default"), "`default = false` selects nothing",
			"Set `default = true` to read the default group, or leave it out and set `id` or `name`.")
	}
}

func (d *contactGroupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model contactGroupDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := model.ID.ValueString()
	if !known(model.ID) {
		// The list has no members; it finds the ID to read.
		groups, err := d.client.ListContactGroups(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the contact groups", err)
			return
		}
		var matches []client.ContactGroup
		for _, g := range groups {
			if (known(model.Name) && g.Name == model.Name.ValueString()) || (model.Default.ValueBool() && g.IsDefault) {
				matches = append(matches, g)
			}
		}
		what := "a default contact group"
		if known(model.Name) {
			what = fmt.Sprintf("a contact group named %q", model.Name.ValueString())
		}
		switch len(matches) {
		case 1:
			id = matches[0].ID
		case 0:
			resp.Diagnostics.AddError("Contact group not found", fmt.Sprintf("The organization has no %s. It has %d contact groups.", what[2:], len(groups)))
			return
		default:
			resp.Diagnostics.AddError("Several contact groups match", fmt.Sprintf("The organization has %d groups that are %s. Use `id` to pick one.", len(matches), what))
			return
		}
	}

	group, err := d.client.GetContactGroup(ctx, id)
	if client.IsNotFound(err) {
		resp.Diagnostics.AddError("Contact group not found", "The organization has no contact group with the ID "+id+".")
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read contact group "+id, err)
		return
	}

	members := append([]client.ContactGroupMember(nil), group.Members...)
	sort.SliceStable(members, func(i, j int) bool {
		if members[i].Name != members[j].Name {
			return members[i].Name < members[j].Name
		}
		return members[i].ID < members[j].ID
	})
	objects := make([]attr.Value, 0, len(members))
	for _, m := range members {
		objects = append(objects, types.ObjectValueMust(contactGroupMemberAttrTypes, map[string]attr.Value{
			"id":    types.StringValue(m.ID),
			"name":  types.StringValue(m.Name),
			"email": types.StringValue(m.Email),
		}))
	}
	model.ID = types.StringValue(group.ID)
	model.Name = types.StringValue(group.Name)
	model.Description = types.StringPointerValue(group.Description)
	model.IsDefault = types.BoolValue(group.IsDefault)
	model.MemberCount = types.Int64Value(int64(len(members)))
	model.ContactIDs = stringSet(group.MemberIDs())
	model.Members = types.ListValueMust(types.ObjectType{AttrTypes: contactGroupMemberAttrTypes}, objects)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
