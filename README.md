# Terraform Provider for WatchFor

Manage [WatchFor](https://watchfor.io) uptime and infrastructure monitoring as code, with Terraform or OpenTofu.

- **`watchfor_http_monitor`**, **`watchfor_dns_monitor`**, **`watchfor_heartbeat_monitor`**, … — one resource per monitor type, 35 in all (HTTP, API, DNS, TLS certificate, heartbeat, browser check, …), each with a typed `settings` block of its own settings: a misspelled or wrong setting is an error at `terraform validate`.
- **`watchfor_alert_rule`** — the conditions that open incidents, including the default rules a monitor is created with.
- **`watchfor_notification_channel`** — where incidents are delivered: 16 channel types with typed settings, credentials that never enter the state.
- **`watchfor_contact`**, **`watchfor_contact_group`** — who is notified.
- **`watchfor_on_call_schedule`**, **`watchfor_escalation_policy`**, **`watchfor_on_call_override`** — who is on call, and who is paged in which order.
- **`watchfor_maintenance_window`** — planned work, once or recurring, during which alerts are muted.
- **`watchfor_variable`** — organization variables and secrets that checks read by name.
- **`watchfor_host`** — servers that run the WatchFor agent, with the agent's token.
- **`watchfor_home_settings`**, **`watchfor_home_alerting`** — the settings of a Home Assistant home, and who is told about what in it, how urgently and when.
- **`watchfor_sandbox_group`**, **`watchfor_sandbox_key`** — groups of short-lived sandboxes that report from inside, and the keys that let them report.
- **`watchfor_report_schedule`** — who gets the weekly and the monthly report.
- **`watchfor_status_page`**, **`watchfor_status_page_component`**, **`watchfor_status_page_component_order`**, **`watchfor_status_page_announcement`** — a status page built from monitors and from the status pages of the services you depend on.
- **`watchfor_locations`** — the probe locations monitors run from.
- Actions (Terraform 1.14+) **`watchfor_check_now`**, **`watchfor_pause_monitors`**, **`watchfor_resume_monitors`**, **`watchfor_complete_maintenance_window`** and **`watchfor_send_test_notification`** — operational steps in a pipeline: check now, pause for a procedure, end a window early, test a channel.
- **List resources** for `terraform query` (Terraform 1.14+) and a **resource identity** on every resource — find what an organization already has, generate its configuration, import it with an empty plan.
- Data sources **`watchfor_monitor`** and **`watchfor_monitors`** — one monitor of any type with its status, or the monitors of a type, tag or name prefix.
- Data sources **`watchfor_home`** and **`watchfor_homes`** — one Home Assistant home with its checks, or all homes.
- Data sources **`watchfor_sandbox_group`** and **`watchfor_sandbox_groups`** — one group of sandboxes with its keys and what its sandboxes report, or all groups.
- Data sources **`watchfor_contact_group`**, **`watchfor_contact_groups`**, **`watchfor_hosts`**, **`watchfor_organization`** and **`watchfor_plan`** — what exists in the organization, and the limits of its plan.

```terraform
terraform {
  required_providers {
    watchfor = {
      source  = "watchfor-io/watchfor"
      version = "~> 0.1"
    }
  }
}

provider "watchfor" {} # API key from WATCHFOR_API_KEY

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    timeout_seconds = 10
    keyword_value   = "Example Domain"
  }
}
```

## Requirements

- Terraform 1.11 or later, or OpenTofu 1.11 or later. Import by identity needs 1.12; actions and `terraform query` need Terraform 1.14.
- A WatchFor API key (Settings → API keys). The `write` scope is needed to manage resources.

## Documentation

The provider is on the [Terraform Registry](https://registry.terraform.io/providers/watchfor-io/watchfor/latest) and the [OpenTofu Registry](https://search.opentofu.org/provider/watchfor-io/watchfor/latest): `terraform init` and `tofu init` install it from the configuration above. The documentation is in [`docs/`](docs/index.md) and on both registries.

- [Provider configuration](docs/index.md)
- [Monitor types](docs/guides/monitor-types.md): target format, alert metrics and default rules of every type
- [Many monitors from one variable](docs/guides/monitors-from-a-map.md): `for_each` and `dynamic` settings blocks
- [Alert routing](docs/guides/alert-routing.md): rules, monitors, contact groups and notification channels
- [On-call](docs/guides/on-call.md): members, schedules, escalation policies
- [A status page as code](docs/guides/status-page.md): components by tag, their order, a third-party dependency
- [Homes](docs/guides/homes.md): Home Assistant homes, one set of rules for many
- [Sandboxes](docs/guides/sandboxes.md): groups, where their key belongs, their alert rules
- [State and secrets](docs/guides/state-and-secrets.md): what is stored in state, write-only attributes, organization variables
- [Actions](docs/guides/actions.md): checks, pauses and maintenance on demand
- [Importing existing objects](docs/guides/importing.md): import IDs and identities
- [Adopting existing WatchFor objects](docs/guides/adopting-existing-objects.md): `terraform query` → generated configuration → empty plan
- [Large organizations](docs/guides/large-organizations.md)
- [Rate limits](docs/guides/rate-limits.md)

## What to expect

- **The plan after an apply is empty.** State holds what your configuration says. Settings you leave out keep the server's default and are not tracked.
- **Credentials can stay out of the state**, with write-only attributes.
- **Everything can be imported**, by ID or by identity, with generated configuration; `terraform query` finds what exists.
- **The provider stays under the API's rate limit** and retries only what is safe to repeat.
- **No telemetry.** The provider talks to the WatchFor API and to nothing else.

## Development

```shell
make            # format, lint, unit tests, build
make testacc    # acceptance tests against a test system (see CONTRIBUTING.md)
make generate   # regenerate the typed settings and the documentation
```

[CONTRIBUTING.md](CONTRIBUTING.md) explains the setup. [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) explains how the provider is built and how to add a resource.

## Security

See [SECURITY.md](SECURITY.md) for how to report a vulnerability.

## License

[Mozilla Public License 2.0](LICENSE)
