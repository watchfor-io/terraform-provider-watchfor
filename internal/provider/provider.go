// Package provider implements the WatchFor Terraform provider: its
// configuration, resources and data sources. docs/ARCHITECTURE.md describes
// how a resource is structured here.
package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Environment variables the provider reads when the matching attribute is
// not set.
const (
	envAPIKey         = "WATCHFOR_API_KEY" //nolint:gosec // the name of an environment variable, not a credential
	envAPIURL         = "WATCHFOR_API_URL"
	envOrganizationID = "WATCHFOR_ORGANIZATION_ID"
)

var (
	_ provider.Provider                  = (*watchforProvider)(nil)
	_ provider.ProviderWithActions       = (*watchforProvider)(nil)
	_ provider.ProviderWithListResources = (*watchforProvider)(nil)
)

type watchforProvider struct {
	version string
}

// New returns the provider factory. version is the release version, "dev"
// for local builds and "test" in acceptance tests.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &watchforProvider{version: version}
	}
}

type providerModel struct {
	APIKey               types.String `tfsdk:"api_key"`
	BaseURL              types.String `tfsdk:"base_url"`
	OrganizationID       types.String `tfsdk:"organization_id"`
	MaxRequestsPerMinute types.Int64  `tfsdk:"max_requests_per_minute"`
	MaxRetries           types.Int64  `tfsdk:"max_retries"`
	RequestTimeout       types.Int64  `tfsdk:"request_timeout"`
	BulkRead             types.String `tfsdk:"bulk_read"`
}

// providerData is what Configure hands to every resource and data source.
type providerData struct {
	client *client.Client
	// identity is the organization and scope the credential resolved to.
	identity *client.Identity
}

func (p *watchforProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "watchfor"
	resp.Version = p.version
}

func (p *watchforProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [WatchFor](https://watchfor.io) uptime and infrastructure monitoring as code: monitors of every type and their alert rules.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "API key of the organization to manage (Settings → API keys), with the `write` scope for anything but data sources. " +
					"Can also be set with the `" + envAPIKey + "` environment variable, which keeps the key out of the configuration.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"base_url": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Root URL of the API. Defaults to `" + client.DefaultBaseURL + "`; can also be set with `" + envAPIURL + "`. " +
					"It must use https; http is accepted only for `localhost`.",
				Validators: []validator.String{baseURLValidator{}},
			},
			"organization_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "ID of the organization to act on, sent as the `X-WatchFor-Organization` header. Needed only with an OAuth access token whose user " +
					"belongs to several organizations; an API key always acts on its own organization. Can also be set with `" + envOrganizationID + "`.",
				Validators: []validator.String{uuidValidator{}},
			},
			"max_requests_per_minute": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "Upper bound on API requests per minute. By default the provider stays just under the limit the API reports for the key " +
					"(60 per minute on most plans) and waits instead of failing. Set a lower number when the same key is used by other tools at the same time.",
				Validators: []validator.Int64{int64validator.Between(1, 100000)},
			},
			"max_retries": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "How many times a request is retried after a server error (5xx) or a network failure. Defaults to `3`; `0` disables retries. " +
					"Only requests that are safe to repeat are retried. Waiting out a rate limit (429) does not count.",
				Validators: []validator.Int64{int64validator.Between(0, 10)},
			},
			"bulk_read": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "How a refresh reads monitors and their alert rules, in an organization of M monitors and a plan that reads N of them. " +
					"`auto` (the default) decides from the reads as they arrive. A read that comes alone goes by ID: a `-target` of one monitor costs one request. " +
					"Several read the first page of the organization's listing (100 monitors with their settings and rules): up to 100 monitors, that is all of them, " +
					"one request in all, or two when Terraform's first read came alone. In a larger organization the monitors of the plan are then read by ID, " +
					"joined as Terraform reads them in parallel (about N divided by `-parallelism` requests), until that would cost more than a tenth of the listing, ⌈M/100⌉ requests; " +
					"then the rest of the organization is listed. Below 1,000 monitors (fewer than ten pages) that happens at once. Either way it costs `GET /plan` once, " +
					"and a read by ID more when the first read came alone: a plan of a small part of a large organization pays about N/10 requests and two or three more, " +
					"a plan of most of it ⌈M/100⌉ requests, up to a tenth of that by ID, and one or two more. " +
					"`organization`: the organization is listed on the first read, ⌈M/100⌉ requests whatever N is; the cheapest for a configuration that manages most of the organization. " +
					"`by_id`: the organization is never listed; for a state of a few thousand monitors in an organization of tens of thousands. " +
					"`off`: one request per monitor and per rule. See the [Rate limits](guides/rate-limits.md) guide.",
				Validators: []validator.String{stringvalidator.OneOf("auto", "organization", "by_id", "off")},
			},
			"request_timeout": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Timeout of a single API request in seconds. Defaults to `60`.",
				Validators:          []validator.Int64{int64validator.Between(1, 600)},
			},
		},
	}
}

func (p *watchforProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A value that is only known after apply cannot configure a client.
	// Say which attribute it is instead of failing later with "missing key".
	unknown := map[string]bool{
		"api_key":                 cfg.APIKey.IsUnknown(),
		"base_url":                cfg.BaseURL.IsUnknown(),
		"organization_id":         cfg.OrganizationID.IsUnknown(),
		"max_requests_per_minute": cfg.MaxRequestsPerMinute.IsUnknown(),
		"max_retries":             cfg.MaxRetries.IsUnknown(),
		"request_timeout":         cfg.RequestTimeout.IsUnknown(),
		"bulk_read":               cfg.BulkRead.IsUnknown(),
	}
	for attr, isUnknown := range unknown {
		if isUnknown {
			resp.Diagnostics.AddAttributeError(path.Root(attr), "Provider attribute is not known yet",
				"`"+attr+"` depends on a value that is only known after apply. The provider must be configured before it can plan anything: "+
					"use a value that is known at plan time, or the matching environment variable.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	apiKey := firstNonEmpty(cfg.APIKey.ValueString(), os.Getenv(envAPIKey))
	baseURL := firstNonEmpty(cfg.BaseURL.ValueString(), os.Getenv(envAPIURL))
	orgID := firstNonEmpty(cfg.OrganizationID.ValueString(), os.Getenv(envOrganizationID))

	if strings.TrimSpace(apiKey) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing WatchFor API key",
			"Set the `"+envAPIKey+"` environment variable or the provider's `api_key` attribute. "+
				"Create a key in the dashboard under Settings → API keys; managing resources needs the `write` scope.")
		return
	}
	// The attribute is validated by the schema; the environment variable is not.
	if baseURL != "" {
		if _, err := client.ParseBaseURL(baseURL); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("base_url"), "Invalid WatchFor API URL", "The API URL (`base_url` or `"+envAPIURL+"`) is not usable: "+err.Error()+".")
			return
		}
	}
	if orgID != "" && !uuidPattern.MatchString(orgID) {
		resp.Diagnostics.AddAttributeError(path.Root("organization_id"), "Invalid organization ID", "The organization ID (`organization_id` or `"+envOrganizationID+"`) must be a UUID.")
		return
	}

	clientCfg := client.Config{
		BaseURL:        baseURL,
		APIKey:         apiKey,
		OrganizationID: orgID,
		UserAgent:      fmt.Sprintf("terraform-provider-watchfor/%s terraform/%s", p.version, req.TerraformVersion),
		// This client lives for one Terraform command: reads can be
		// batched and cached.
		BulkRead: client.BulkAuto,
	}
	switch cfg.BulkRead.ValueString() {
	case "organization":
		clientCfg.BulkRead = client.BulkOrganization
	case "by_id":
		clientCfg.BulkRead = client.BulkByID
	case "off":
		clientCfg.BulkRead = client.BulkOff
	}
	if !cfg.MaxRequestsPerMinute.IsNull() {
		clientCfg.RequestsPerMinute = int(cfg.MaxRequestsPerMinute.ValueInt64())
	}
	if !cfg.MaxRetries.IsNull() {
		retries := int(cfg.MaxRetries.ValueInt64())
		clientCfg.MaxRetries = &retries
	}
	if !cfg.RequestTimeout.IsNull() {
		clientCfg.Timeout = time.Duration(cfg.RequestTimeout.ValueInt64()) * time.Second
	}

	c, err := client.New(clientCfg)
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the WatchFor API client", err.Error())
		return
	}

	// One request that proves the key works and tells its scope, so a bad
	// key fails here, with a clear message, and not on the first resource.
	identity, err := c.Me(ctx)
	if err != nil {
		summary, detail := describeConfigureError(err)
		resp.Diagnostics.AddError(summary, detail)
		return
	}

	data := &providerData{client: c, identity: identity}
	resp.ResourceData = data
	resp.DataSourceData = data
	resp.ActionData = data
	resp.ListResourceData = data
}

func describeConfigureError(err error) (string, string) {
	switch {
	case client.IsUnauthorized(err):
		return "WatchFor API key rejected",
			"The API did not accept the key (" + apiMessage(err) + "). Check `" + envAPIKey + "` or the provider's `api_key`: the key may be mistyped, revoked or expired, " +
				"or it belongs to another environment than the API URL points to."
	case client.IsForbidden(err):
		return "WatchFor API access refused",
			"The API refused the credential (" + apiMessage(err) + "). With `organization_id` set, the credential must belong to that organization; " +
				"API access must also be part of the organization's plan."
	default:
		return "Cannot reach the WatchFor API", "The request that checks the API key failed: " + err.Error()
	}
}

func (p *watchforProvider) Resources(_ context.Context) []func() resource.Resource {
	return resources()
}

func (p *watchforProvider) Actions(_ context.Context) []func() action.Action {
	return actions()
}

func (p *watchforProvider) ListResources(_ context.Context) []func() list.ListResource {
	return listResources()
}

func (p *watchforProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return dataSources()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
