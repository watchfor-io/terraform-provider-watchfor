package provider

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// addAPIError reports a failed API call. action says what the provider was
// doing, as "create the monitor" or "read alert rule <id>": the summary is
// "Could not <action>".
//
// The detail names the request, the HTTP status and the API's own message,
// which is written for the person fixing the configuration, and adds what
// the provider knows about the cause.
func addAPIError(diags *diag.Diagnostics, action string, err error) {
	diags.AddError("Could not "+action, describeAPIError(err))
}

func describeAPIError(err error) string {
	var readOnly *client.ReadOnlyKeyError
	if errors.As(err, &readOnly) {
		return fmt.Sprintf("%s %s was not sent: the API key has the `read` scope, which allows data sources and `terraform plan` only. "+
			"Create a key with the `write` scope in the dashboard (Settings → API keys) and set it as `%s` or the provider's `api_key`.",
			readOnly.Method, readOnly.Path, envAPIKey)
	}

	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return err.Error()
	}
	detail := fmt.Sprintf("%s %s returned %d", apiErr.Method, apiErr.Path, apiErr.StatusCode)
	if apiErr.Code != "" {
		detail += " (" + apiErr.Code + ")"
	}
	detail += ": " + apiErr.Message

	switch apiErr.StatusCode {
	case http.StatusUnauthorized:
		detail += "\n\nThe API key is no longer accepted. It may have been revoked or have expired since the provider was configured."
	case http.StatusForbidden:
		detail += "\n\nThe credential is not allowed to do this. Common causes: the organization's plan does not include the feature " +
			"(a monitor type, a check interval, a scheduling strategy, a limit that is used up), or an OAuth token whose user is a member, not an owner or admin."
	case http.StatusTooManyRequests:
		detail += "\n\nThe API key's request limit was still exhausted after the provider waited and retried. Other tools are probably using the same key: " +
			"give Terraform its own key, set the provider's `max_requests_per_minute`, or lower `-parallelism`."
	}
	return detail
}

// apiMessage returns the API's message of err, or err's own text.
func apiMessage(err error) string {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Message
	}
	return err.Error()
}

// resourceClient returns the API client from the provider data a resource's
// Configure receives. It returns nil without an error while the provider is
// not configured yet (Terraform calls Configure early, with nil data).
func resourceClient(req resource.ConfigureRequest, resp *resource.ConfigureResponse) *client.Client {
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

// dataSourceClient is resourceClient for data sources.
func dataSourceClient(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) *client.Client {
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
