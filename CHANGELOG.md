# Changelog

Versions follow [Semantic Versioning](https://semver.org) in terms of your configuration and state: a major version is needed to remove or rename an attribute, to change an import ID or a default. Entries are written by hand, newest first.

## 0.4.0 (2026-12-27)

ENHANCEMENTS:

* `watchfor_plan`: the limits and usage of homes (`max_homes`, `home_alive_seconds`, `usage.homes`) and sandboxes (`max_sandbox_groups`, `max_running_sandboxes`, `sandbox_report_interval_seconds`, `sandbox_keep_days`, `usage.sandbox_groups`, `usage.running_sandboxes`), `allow_city_selection`, and `ai_agent` with the credits left.
* `watchfor_sandbox_group`: a new group is made without a first key, and paused from the start when `paused = true`. Until now the first key worked for a moment before the provider revoked it, and a paused group accepted reports for a moment.
* `watchfor_sandbox_key`: a refresh reads one key instead of the list of the group's keys.

## 0.3.0 (2026-12-27)

Sandboxes: groups of sandboxes, their keys and their alert rules as code. The sandboxes themselves appear when they report and are not managed.

FEATURES:

* **New resource:** `watchfor_sandbox_group` — a group of sandboxes: `name`, `sandbox_provider` and `paused`. The key that WatchFor makes together with a group is revoked right after the create, so that only the keys in the configuration work. Changing `sandbox_provider` replaces the group and deletes its history. Destroying a group deletes its keys, sandboxes, alert rules and history.
* **New resource:** `watchfor_sandbox_key` — a key that signs the tokens of the sandboxes. WatchFor shows it once, so `key` is kept in the state (sensitive). Every argument, and a change in `rotation_triggers`, replaces it.
* **New data sources:** `watchfor_sandbox_group` — one group by ID or exact name, with its working keys and what its sandboxes report; `watchfor_sandbox_groups` — every group.
* **New list resource** for `terraform query` (Terraform 1.14 or later): `watchfor_sandbox_group`, filtered by the start of the name.
* `watchfor_alert_rule` manages the rules of a group with the group's `monitor_id`; `adopt_system_rule` takes over a default one.
* New guide: [Sandboxes](docs/guides/sandboxes.md).

## 0.2.0 (2026-12-22)

Homes: the settings and the alerting of Home Assistant installs as code. Home Assistant registers a home and decides what it checks; the provider manages what WatchFor decides about it.

FEATURES:

* **New resource:** `watchfor_home_settings` — name, silence before the home is unreachable, quiet window, digest time, severity of missing sensors and `paused` of a home that exists. Only what the configuration sets is managed; destroying it leaves the home as it is.
* **New resource:** `watchfor_home_alerting` — who is told about what in a home, how urgently and when: one block per alerting row (`unreachable`, `safety`, `devices_offline`, `batteries_low`, `batteries_critical`, `system`, `watches`), `check_override` blocks for checks that differ from their row, and `checks_without_override` for checks that must not. Only what the configuration sets is managed; destroying it leaves the alerting as it is.
* **New data sources:** `watchfor_home` — one home by ID or exact name, with its checks; `watchfor_homes` — every home.
* **New list resources** for `terraform query` (Terraform 1.14 or later): `watchfor_home_settings` and `watchfor_home_alerting`, filtered by the start of the home's name.
* New guide: [Homes](docs/guides/homes.md).

BUG FIXES:

* resource/watchfor_status_page_component, data source/watchfor_third_party_service: the slug of an external service (`third_party.service_slug`, `slug`) may have up to 200 characters, as in the API. The provider refused slugs longer than 60.

NOTES:

* Built with Go 1.27.5.

## 0.1.2 (2026-12-08)

* Documentation: the guides describe costs as formulas and no longer give time estimates.

## 0.1.1 (2026-12-07)

The first version on the Terraform Registry. The provider is the same as 0.1.0; the release no longer carries SBOM files, because the Registry accepts a checksum file that lists only the provider archives and the manifest, and refused 0.1.0 for it.

## 0.1.0 (2026-12-07)

First release: every monitor type as a resource of its own, alert rules, notification channels and their routing, contacts and groups, on-call schedules and escalation policies, maintenance windows, status pages, hosts, variables and report schedules; data sources for all of them; list resources, resource identity and actions for Terraform 1.14 and later.

FEATURES:

* **New resources:** one per monitor type, 35 in all: `watchfor_http_monitor`, `watchfor_api_monitor`, `watchfor_dns_monitor`, `watchfor_ssl_monitor`, `watchfor_heartbeat_monitor`, `watchfor_playwright_monitor`, … Each has the attributes every monitor has and a typed `settings` block with the settings of its type, generated from the API's monitor type catalog; Terraform rejects a misspelled setting at validate time. Credentials have write-only twins (`<name>_wo`, `<name>_wo_version`). `config_json` accepts keys the provider has no attribute for yet. Importing a monitor into the resource of another type fails with a message that names the right resource.
* **New resource:** `watchfor_alert_rule` — an alert rule of a monitor. `adopt_system_rule` takes over a default rule of the monitor instead of creating one.
* **New resource:** `watchfor_contact` — a person who can be notified.
* **New resource:** `watchfor_contact_group` — the contacts that are notified together. The group owns its member list (`contact_ids`); `force_destroy` deletes a group that is still in use.
* **New resources:** `watchfor_default_notification_channel` and `watchfor_default_contact_group` — which channel and which group are the organization's defaults. Each only points at an object; destroying it leaves the default where it is.
* **New resource:** `watchfor_escalation_policy` — who is paged about an incident, in ordered `step` blocks whose `target` blocks page a schedule, a member or a notification channel. A target that was deleted outside Terraform shows as drift.
* **New resource:** `watchfor_host` — a server that runs the WatchFor agent. The agent's `token` is kept in the state (sensitive); `rotation_triggers` rotates it in place.
* **New resource:** `watchfor_maintenance_window` — planned work on monitors, once or recurring. `on_destroy = "end"` ends a window instead of deleting it, which keeps the time of its runs out of the uptime figures.
* **New resource:** `watchfor_notification_channel` — a notification channel of any of the 16 types, with the settings of the type in a typed block (`slack { … }`). Credentials have write-only twins and are never read back; a changed setting sends them again, because the API does not deliver a stored credential to a new address. `contact_group_ids` and `severity_filter` route incidents.
* **New resource:** `watchfor_on_call_override` — one member on call for a period, whatever the rotation says. Every argument replaces it; an override that has ended stays in the state without a difference.
* **New resource:** `watchfor_on_call_schedule` — an on-call schedule: a time zone and one to five ordered `layer` blocks. The time zone is checked against the IANA names at plan time. `force_disable` and `force_destroy` are needed to switch off or delete a schedule that a policy outside the configuration pages.
* **New resource:** `watchfor_report_schedule` — who gets the weekly or the monthly report. A singleton per frequency: destroy switches it off.
* **New resource:** `watchfor_variable` — an organization variable or secret. Secrets have a write-only value (`value_wo`, `value_wo_version`).
* **New actions:** `watchfor_check_now` (one immediate check per monitor; `wait_for_result` fails the apply when a probe cannot reach the target), `watchfor_pause_monitors` and `watchfor_resume_monitors` (by ID or tag, up to 100 per request), `watchfor_complete_maintenance_window` (ends a running window; a window that is not running is a warning). Need Terraform 1.14 or later.
* **New list resources** for `terraform query` (Terraform 1.14 or later): one per monitor type (`watchfor_http_monitor`, …), `watchfor_alert_rule`, `watchfor_notification_channel`, `watchfor_contact`, `watchfor_contact_group`, `watchfor_maintenance_window`, `watchfor_status_page`, `watchfor_on_call_schedule`, `watchfor_escalation_policy`. With `-generate-config-out` each object is read as an import reads it, and the plan after the generated configuration has nothing but imports.
* **Resource identity** on every resource (Terraform 1.12 and later, OpenTofu 1.12 and later): the parts of the import ID and the organization. `import { identity = { … } }` imports by it; an identity of another organization is refused.
* **New action:** `watchfor_send_test_notification` — sends a test notification through a channel and fails when the receiving service refuses it. Needs Terraform 1.14 or later.
* **New data source:** `watchfor_contact_group` — one contact group by `id`, by `name`, or the default group (`default = true`).
* **New data source:** `watchfor_contact_groups` — every contact group.
* **New data sources:** `watchfor_escalation_policy` and `watchfor_escalation_policies` — one policy by ID or name with its steps, or all policies.
* **New data source:** `watchfor_hosts` — the hosts, filtered by `status`.
* **New data source:** `watchfor_locations` — probe locations, filtered by region, country, browser capability.
* **New data sources:** `watchfor_member` and `watchfor_members` — a member of the organization by email address, or all members. On-call refers to members by ID.
* **New data source:** `watchfor_monitor` — one monitor of any type by ID or exact name, with its type, its status and its full server-side config.
* `watchfor_http_monitor`, `watchfor_api_monitor`: `settings.accepted_status_codes`: the status codes that count as up (`2xx`, `401`, `200-399`). The API writes them into the monitor's default status rule when it creates the monitor and keeps the rule in step when they change, unless the rule was edited by hand. A configuration of many monitors needs no `watchfor_alert_rule` per monitor for its status codes (with `confirmation_threshold` and `duration_window` for the alerting numbers). 
* `watchfor_http_monitor`, `watchfor_api_monitor`, `watchfor_mcp_monitor`, `watchfor_websocket_monitor`, `watchfor_grpc_monitor`: `settings.tls_browser_mode` — complete a certificate chain that lacks its intermediate, as browsers do, and report the gap as `tls.chain_incomplete` instead of failing. Left out, the API's default applies: on for HTTP monitors, off for the others. The embedded monitor type catalog lists `metrics['tls.chain_incomplete']` for these five types and the HTTP default alert rule "Certificate chain incomplete".
* `request_headers` (HTTP, API, MCP) and gRPC `metadata`: `value_wo` and `value_wo_version`, a write-only value for an entry that is a credential.
* `watchfor_http_monitor`: `settings.bot_protection_as_warning` — a check that the site's bot protection answers instead of the site is a warning ("Blocked by bot protection", `metrics['http.bot_blocked']`), not an outage. Left out, the API turns it on for a new monitor unless `accepted_status_codes` accepts 403, 405 or 429; removing it from a configuration that had set it counts as `false`. The embedded monitor type catalog lists `metrics['http.bot_blocked']`, `metrics['http.bot_status_code']` and the default rule "Blocked by bot protection", which the API creates when the setting is on.
* `settings.accepted_status_codes` must have at least one entry: the API does not store an empty list (left out, the default rule accepts `2xx` and `3xx`).
* data source/watchfor_monitor_types: `resource`, the resource of each type; `config_keys[].argument` names the attribute in `settings` (`settings.timeout_seconds`); `default_alert_rules[].requires_config` is the setting a default rule depends on (null when every new monitor gets it).
* action/watchfor_pause_monitors, action/watchfor_resume_monitors: `max_monitors` (default 100) caps how many monitors a tag may select; more fails the action and changes nothing.
* New guide: [Large organizations](docs/guides/large-organizations.md).
* **New data source:** `watchfor_monitors` — the monitors of the organization, of every type or filtered by type, tag or name prefix: IDs, names, types, targets, tags, whether paused.
* **New data source:** `watchfor_monitor_types` — the monitor type catalog as the API serves it: target format, config keys, alert metrics and default alert rules of every type.
* **New data sources:** `watchfor_notification_channel` and `watchfor_notification_channels` — one channel by ID or name, or all channels, filtered by type or by the default flag.
* **New data sources:** `watchfor_on_call_schedule` and `watchfor_on_call_schedules` — a schedule with who is on call right now, its next shifts and its overrides; or all schedules.
* **New data source:** `watchfor_organization` — the organization the provider manages and the scope of its credential.
* **New data source:** `watchfor_plan` — the limits of the organization's plan and their usage, for `precondition` and `check` blocks.
* **New resource:** `watchfor_status_page` — a status page. The visitor password has a write-only twin (`password_wo`, `password_wo_version`); a password removed outside Terraform is set again. A slug change moves the page in place, and the plan warns about it.
* **New resource:** `watchfor_status_page_component` — a component of a status page: monitors by ID or by tag, or the status page of an external service (`third_party { … }`).
* **New resource:** `watchfor_status_page_component_order` — the order of the components of a page. It manages the relative order of the components it lists; adding a component changes no other resource.
* **New resource:** `watchfor_status_page_announcement` — an incident notice on a status page. `resolve_on_destroy { … }` closes the notice instead of removing it. Timeline updates and maintenance notices are not managed.
* **New data sources:** `watchfor_status_page` (by ID or slug, with its components in display order) and `watchfor_status_pages`.
* **New data sources:** `watchfor_third_party_service` (by slug or name, with its component names) and `watchfor_third_party_services` — the external services a status page component can mirror.
* provider: `api_key`, `base_url` and `organization_id`, each with an environment variable; `max_requests_per_minute`, `max_retries` and `request_timeout`; `bulk_read`, how a refresh reads monitors and their rules. The default, `auto`, reads the monitors of the plan by ID (up to 100 per request) and lists the whole organization only once that is cheaper: a `-target` of one monitor costs one request in any organization, a configuration of a small part of a large organization pays for its own monitors and a few requests more, and one of most of it pays the listing (⌈monitors/100⌉ requests) and at most a tenth on top. `organization` lists the organization on the first read, `by_id` never lists it, `off` reads one object per request.
* List resources read the monitors they found by ID, 100 per request, before reading each one as an import would.

NOTES:

* Works with Terraform 1.11 and later and OpenTofu 1.11 and later. Acceptance tests run on Terraform 1.11, the latest Terraform and the latest OpenTofu.
* The provider paces its requests under the API key's limit, reads the limit from the API's rate-limit headers, honors `Retry-After`, and retries only requests that are safe to repeat.
* Where the API supports reading monitors with their config and alert rules in one request, a refresh reads them in batches of up to 100 instead of one request per object (see `bulk_read`).
* The provider's debug log (`TF_LOG_PROVIDER=DEBUG`) has one line per API request with method, path, query, status and duration. Request and response bodies and the API key are never logged.
* Monitor resources: an import reads only the settings that differ from the server's defaults (and no empty lists). A configuration written by hand that leaves the defaults out has no difference after the import, and generated configuration lists only what was changed from the defaults.
* resource/watchfor_alert_rule: a `value` that is the same JSON in another spelling is the same value. Configuration generated for an imported default rule of an HTTP monitor (`jsonencode(["2xx","3xx"])`, stored by the API as `["2xx", "3xx"]`) plans no whitespace change.
* resource/watchfor_contact_group: `escalation_policy_id` starts an escalation policy for the group's incidents.
* Alert rules on the monitor of a host (`watchfor_host.monitor_id`) work with bulk reads: an ID that the monitor listing does not have is read by itself instead of being taken for deleted.
* A `409` that the API marks with `Retry-After` ("another change is being saved") is waited out and retried.
* An apply interrupted with Ctrl-C finishes the requests that are already on their way: a monitor (or any other object) whose create reached the API is in the state afterwards, instead of being created a second time by the next apply. A request still waiting for its turn under the rate limit is not sent, and the error says so.
* A new process does not spend more of the key's rate-limit window than the API reports as left: a plan right after another command does not start with a burst that ends in `429`.
* The provider sets Go's garbage collector to a 50 % target unless `GOGC` is set: a plan of thousands of monitors needs less memory in the provider, at the same speed. `GOGC=25` lowers the memory of the CLI and the provider further; see the Large organizations guide.
* The plugin framework's and the protocol's trace logs, which Terraform drops when `TF_LOG` is unset, are switched off unless a `TF_LOG` variable is set: a plan of many monitors spends its CPU on the plan, not on log lines nobody reads.
* Monitor resources: a plan warns when a changed `target` will receive the monitor's credentials.
* The request log leaves out an email address in a query (a member looked up by email).
* Sweepers refuse the production API, as the acceptance tests do.
* Dependencies: golang.org/x/net 0.60.0, google.golang.org/grpc 1.83.2, golang.org/x/text 0.42.0; built with Go 1.27.4. `make vulncheck` (govulncheck) runs in CI and every night.
* The provider does not follow HTTP redirects: the API key is sent to `base_url` and nowhere else. A redirect is an error that names the address the server pointed to.
* The debug log line of each request has `wait_ms`, the time it waited for the rate limiter.
* `ping_url` of a heartbeat monitor is sensitive. The state holds it: treat the state as secret (see the State and secrets guide).
