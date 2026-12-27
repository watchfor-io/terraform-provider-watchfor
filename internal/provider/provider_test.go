package provider_test

import (
	"context"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/acctest"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/provider"
)

// The framework validates every schema when Terraform asks for it. This
// catches an invalid schema (a bad attribute name, a write-only attribute in
// the wrong place, a missing description) without Terraform or the API.
func TestProviderSchemaIsValid(t *testing.T) {
	t.Parallel()
	server, err := providerserver.NewProtocol6WithError(provider.New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("schema diagnostic: %s: %s", d.Summary, d.Detail)
	}
	for _, name := range []string{
		"watchfor_alert_rule", "watchfor_contact", "watchfor_contact_group", "watchfor_home_alerting", "watchfor_home_settings", "watchfor_host", "watchfor_maintenance_window",
		"watchfor_http_monitor", "watchfor_heartbeat_monitor", "watchfor_ports_monitor", "watchfor_breach_monitor",
		"watchfor_notification_channel", "watchfor_report_schedule", "watchfor_variable",
		"watchfor_default_contact_group", "watchfor_default_notification_channel", "watchfor_escalation_policy",
		"watchfor_on_call_override", "watchfor_on_call_schedule", "watchfor_sandbox_group", "watchfor_sandbox_key",
		"watchfor_status_page", "watchfor_status_page_announcement", "watchfor_status_page_component", "watchfor_status_page_component_order",
	} {
		schema, ok := resp.ResourceSchemas[name]
		if !ok {
			t.Errorf("resource %s is not registered", name)
			continue
		}
		for _, attr := range schema.Block.Attributes {
			if attr.Description == "" {
				t.Errorf("%s.%s has no description", name, attr.Name)
			}
		}
	}
	for _, name := range []string{
		"watchfor_home", "watchfor_homes", "watchfor_locations", "watchfor_monitor", "watchfor_monitor_types", "watchfor_monitors", "watchfor_notification_channel", "watchfor_notification_channels",
		"watchfor_escalation_policies", "watchfor_escalation_policy", "watchfor_member", "watchfor_members",
		"watchfor_on_call_schedule", "watchfor_on_call_schedules", "watchfor_sandbox_group", "watchfor_sandbox_groups",
		"watchfor_status_page", "watchfor_status_pages", "watchfor_third_party_service", "watchfor_third_party_services",
	} {
		schema, ok := resp.DataSourceSchemas[name]
		if !ok {
			t.Errorf("data source %s is not registered", name)
			continue
		}
		for _, attr := range schema.Block.Attributes {
			if attr.Description == "" {
				t.Errorf("data source %s.%s has no description", name, attr.Name)
			}
		}
	}
	for _, name := range []string{
		"watchfor_alert_rule", "watchfor_contact", "watchfor_contact_group", "watchfor_escalation_policy", "watchfor_home_alerting", "watchfor_home_settings", "watchfor_maintenance_window",
		"watchfor_http_monitor", "watchfor_notification_channel", "watchfor_on_call_schedule", "watchfor_sandbox_group", "watchfor_status_page",
	} {
		schema, ok := resp.ListResourceSchemas[name]
		if !ok {
			t.Errorf("list resource %s is not registered", name)
			continue
		}
		if schema.Block.Description == "" {
			t.Errorf("list resource %s has no description", name)
		}
		for _, attr := range schema.Block.Attributes {
			if attr.Description == "" {
				t.Errorf("list resource %s.%s has no description", name, attr.Name)
			}
		}
	}
	identities, err := server.GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range identities.Diagnostics {
		t.Errorf("identity schema diagnostic: %s: %s", d.Summary, d.Detail)
	}
	for name := range resp.ResourceSchemas {
		identity, ok := identities.IdentitySchemas[name]
		if !ok {
			t.Errorf("resource %s has no identity", name)
			continue
		}
		hasOrganization := false
		for _, attr := range identity.IdentityAttributes {
			hasOrganization = hasOrganization || attr.Name == "organization_id"
			if attr.Description == "" {
				t.Errorf("identity %s.%s has no description", name, attr.Name)
			}
		}
		if !hasOrganization {
			t.Errorf("identity of %s has no organization_id", name)
		}
	}
	for _, name := range []string{
		"watchfor_check_now", "watchfor_complete_maintenance_window", "watchfor_pause_monitors", "watchfor_resume_monitors",
		"watchfor_send_test_notification",
	} {
		schema, ok := resp.ActionSchemas[name]
		if !ok {
			t.Errorf("action %s is not registered", name)
			continue
		}
		for _, attr := range schema.Schema.Block.Attributes {
			if attr.Description == "" {
				t.Errorf("action %s.%s has no description", name, attr.Name)
			}
		}
	}
	for _, attr := range resp.Provider.Block.Attributes {
		if attr.Description == "" {
			t.Errorf("provider attribute %s has no description", attr.Name)
		}
		if attr.Name == "api_key" && !attr.Sensitive {
			t.Error("api_key is not sensitive")
		}
	}
}

const locationsConfig = `
data "watchfor_locations" "test" {
  browser = false
}
`

func TestAccProvider_missingKey(t *testing.T) {
	skipUnlessAcc(t)
	t.Setenv(acctest.EnvAPIKey, "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      locationsConfig,
			ExpectError: regexp.MustCompile(`(?s)Missing WatchFor API key.*WATCHFOR_API_KEY`),
		}},
	})
}

func TestAccProvider_rejectedKey(t *testing.T) {
	skipUnlessAcc(t)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      "provider \"watchfor\" {\n  api_key = \"wf_live_0000000000000000000000000000000000000000\"\n}\n" + locationsConfig,
			ExpectError: regexp.MustCompile(`WatchFor API key rejected`),
		}},
	})
}

func TestAccProvider_invalidConfiguration(t *testing.T) {
	skipUnlessAcc(t)
	cases := map[string]string{
		`base_url = "http://api.example.com/v1"`: `must use https`,
		`base_url = "not a url"`:                 `Invalid WatchFor API URL`,
		`organization_id = "acme"`:               `must be a UUID`,
		`max_requests_per_minute = 0`:            `Invalid Attribute Value`,
		`max_retries = 50`:                       `Invalid Attribute Value`,
		`request_timeout = 0`:                    `Invalid Attribute Value`,
		`api_key = ""`:                           `Invalid Attribute Value Length`,
	}
	var steps []resource.TestStep
	for line, want := range cases {
		steps = append(steps, resource.TestStep{
			Config:      "provider \"watchfor\" {\n  " + line + "\n}\n" + locationsConfig,
			ExpectError: regexp.MustCompile(want),
		})
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps:                    steps,
	})
}

// A read-only key is enough for data sources and plans; a write fails with
// an error that says why, before any request is sent.
func TestAccProvider_readOnlyKey(t *testing.T) {
	skipUnlessAcc(t)
	readOnly := os.Getenv(acctest.EnvReadOnlyAPIKey)
	if readOnly == "" {
		t.Skipf("%s is not set", acctest.EnvReadOnlyAPIKey)
	}
	t.Setenv(acctest.EnvAPIKey, readOnly)
	loc := acctest.MonitoringLocationID(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: locationsConfig,
				Check:  resource.TestCheckResourceAttrSet("data.watchfor_locations.test", "ids.0"),
			},
			{
				Config:      monitorHCL("http", `name = `+quote(acctest.RandomName()), `target = "https://watchfor.io"`, `locations = [`+quote(loc)+`]`),
				ExpectError: regexp.MustCompile("(?s)Could not create the monitor.*`read` scope"),
			},
		},
	})
}

// The provider-level settings are accepted and do not change behavior that
// a test could see; this proves they reach the client without an error.
func TestAccProvider_clientSettings(t *testing.T) {
	skipUnlessAcc(t)
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: "provider \"watchfor\" {\n  max_requests_per_minute = 30\n  max_retries = 1\n  request_timeout = 30\n}\n" + locationsConfig,
			Check:  resource.TestCheckResourceAttrSet("data.watchfor_locations.test", "ids.#"),
		}},
	})
}

// Every value of bulk_read against the API: monitors and their rules are
// created, refreshed and planned empty without the organization-wide
// listing (by_id), with one request per object (off), with the listing
// (organization) and with the default (auto). The client's unit tests and
// the end-to-end test TestRefreshRequestCount count the requests.
func TestAccProvider_bulkRead(t *testing.T) {
	skipUnlessAcc(t)
	name := acctest.RandomName()
	config := func(mode string) string {
		return `
provider "watchfor" {
  bulk_read = ` + quote(mode) + `
}

resource "watchfor_heartbeat_monitor" "test" {
  name = ` + quote(name) + `
}

resource "watchfor_alert_rule" "late" {
  monitor_id        = watchfor_heartbeat_monitor.test.id
  name              = "Late"
  metric            = "heartbeat.missed"
  operator          = ">="
  value             = "1"
  severity          = "critical"
  adopt_system_rule = true
}
`
	}
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMonitorsDestroyed(t),
		// The refused value first: the destroy at the end runs with the
		// configuration of the last step.
		Steps: []resource.TestStep{
			{Config: config("everything"), PlanOnly: true, ExpectError: regexp.MustCompile(`auto|organization|by_id|off`)},
			{Config: config("by_id")},
			{Config: config("off"), PlanOnly: true},
			{Config: config("organization"), PlanOnly: true},
			{Config: config("auto"), PlanOnly: true},
		},
	})
}
