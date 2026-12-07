package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*statusPagesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*statusPagesDataSource)(nil)
)

type statusPagesDataSource struct {
	client *client.Client
}

func newStatusPagesDataSource() datasource.DataSource {
	return &statusPagesDataSource{}
}

type statusPagesModel struct {
	IDs         types.List               `tfsdk:"ids"`
	StatusPages []statusPageSummaryModel `tfsdk:"status_pages"`
}

func (d *statusPagesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_pages"
}

func (d *statusPagesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every status page of the organization, without components. " +
			"The [`watchfor_status_page`](status_page.md) data source reads one page with its components.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the status pages, in the order of `status_pages`.",
			},
			"status_pages": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The status pages, sorted by slug.",
				NestedObject:        schema.NestedAttributeObject{Attributes: statusPageSummaryAttributes()},
			},
		},
	}
}

func (d *statusPagesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *statusPagesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	pages, err := d.client.ListStatusPages(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the status pages", err)
		return
	}
	// Slugs are unique, so this order is stable.
	sort.Slice(pages, func(i, j int) bool { return pages[i].Slug < pages[j].Slug })

	model := statusPagesModel{StatusPages: make([]statusPageSummaryModel, 0, len(pages))}
	ids := make([]string, 0, len(pages))
	for i := range pages {
		summary, diags := statusPageSummary(&pages[i])
		resp.Diagnostics.Append(diags...)
		ids = append(ids, pages[i].ID)
		model.StatusPages = append(model.StatusPages, summary)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	model.IDs = stringList(ids)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
