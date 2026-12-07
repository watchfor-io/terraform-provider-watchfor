---
page_title: "A status page as code"
subcategory: ""
description: |-
  A complete status page: monitors grouped into components by tag, the components in order, one external dependency, and what stays outside Terraform.
---

# A status page as code

This guide builds a public status page from monitors. It uses four resources:

| Resource | What it is |
| --- | --- |
| [`watchfor_status_page`](../resources/status_page.md) | The page: its address, title, look and visibility. |
| [`watchfor_status_page_component`](../resources/status_page_component.md) | One line on the page, backed by monitors or by the status page of an external service. |
| [`watchfor_status_page_component_order`](../resources/status_page_component_order.md) | The order of the components. |
| [`watchfor_status_page_announcement`](../resources/status_page_announcement.md) | A notice on the page that follows a change you make with Terraform. Not used in the example; see [Announcements](#announcements). |

## The page

```terraform
data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The monitors. Their tags decide which component of the page they are on.
resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids
  tags      = ["website"]
}

resource "watchfor_api_monitor" "api" {
  name      = "API health"
  target    = "https://api.example.com/health"
  locations = data.watchfor_locations.europe.ids
  tags      = ["api"]
}

resource "watchfor_ssl_monitor" "api_certificate" {
  name      = "API certificate"
  target    = "api.example.com"
  locations = data.watchfor_locations.europe.ids
  tags      = ["api"]
}

resource "watchfor_heartbeat_monitor" "invoice_run" {
  name = "Nightly invoice run"
  tags = ["billing"]

  settings {
    schedule_mode   = "cron"
    cron_expression = "0 2 * * *"
    timezone        = "Europe/Berlin"
    grace_seconds   = 3600
  }
}

# The page.
resource "watchfor_status_page" "acme" {
  slug        = "acme"
  name        = "Acme status"
  description = "Current state of the Acme website, the API and billing."
}

# One component per thing a customer would name. A component takes every
# monitor that carries one of its tags, so a monitor added later only needs
# the tag.
resource "watchfor_status_page_component" "website" {
  status_page_id = watchfor_status_page.acme.id
  name           = "Website"
  monitor_tags   = ["website"]
}

resource "watchfor_status_page_component" "api" {
  status_page_id = watchfor_status_page.acme.id
  name           = "API"
  description    = "REST API and its certificate"
  monitor_tags   = ["api"]
  display_mode   = "collapsible_group"
  public_cause   = "cause"
}

resource "watchfor_status_page_component" "billing" {
  status_page_id = watchfor_status_page.acme.id
  name           = "Billing"
  monitor_tags   = ["billing"]
}

# A dependency: the parts of GitHub that Acme's deployments need.
data "watchfor_third_party_service" "github" {
  slug = "github"
}

locals {
  github_components = ["Git Operations", "Actions"]
}

resource "watchfor_status_page_component" "github" {
  status_page_id = watchfor_status_page.acme.id
  name           = "GitHub"

  third_party {
    service_slug = data.watchfor_third_party_service.github.slug
    components   = local.github_components
  }

  lifecycle {
    # WatchFor does not check component names: a name GitHub does not have
    # would match nothing. This fails the plan instead. When the names
    # could not be read, the list is empty and the check is skipped.
    precondition {
      condition = (
        length(data.watchfor_third_party_service.github.components) == 0 ||
        length(setsubtract(local.github_components, data.watchfor_third_party_service.github.components)) == 0
      )
      error_message = "GitHub's status page does not list all of: ${join(", ", local.github_components)}."
    }
  }
}

# The order on the page, top to bottom.
resource "watchfor_status_page_component_order" "acme" {
  status_page_id = watchfor_status_page.acme.id

  component_ids = [
    watchfor_status_page_component.website.id,
    watchfor_status_page_component.api.id,
    watchfor_status_page_component.billing.id,
    watchfor_status_page_component.github.id,
  ]
}

output "status_page_url" {
  value = watchfor_status_page.acme.url
}
```

After `terraform apply`, `status_page_url` is the address to give to your users. A second `terraform plan` shows no changes.

## How it fits together

**Tags connect monitors and components.** A component with `monitor_tags = ["api"]` shows every monitor of the organization that carries the tag `api`, now and later. Adding a monitor to the page is then one tag on the monitor; the component does not change, and neither does the page. Use `monitor_ids` for a monitor that should be on a component whatever its tags. A component can use both.

The state of a component is not set anywhere. It follows its monitors: a confirmed incident on one of them marks the component, and the page, as degraded or down, and the recovery clears it. With `auto_publish_incidents` (on unless the page says otherwise) the incident also appears on the page as a notice, worded according to the component's `public_cause`.

Every monitor of a component is visible by name to whoever can open the page. Keep monitors that are internal off a public page.

**The order is a resource of its own.** A component has no position that can be set, and Terraform creates the four components at the same time, so without `watchfor_status_page_component_order` their order is arbitrary. The order resource manages the relative order of the components it lists. A component that is on the page and not in the list keeps its place and never shows as a change, so someone adding a component in the dashboard does not break the plan.

**Third-party components** mirror the public status page of a provider you depend on. They show their own state and never change the overall status of your page. The `watchfor_third_party_services` data source lists what can be mirrored; `watchfor_third_party_service` gives the component names of one service. WatchFor does not check the names in `third_party.components`, which is why the example checks them in a `precondition`.

## Adding a component

One new resource and one new line:

```terraform
resource "watchfor_status_page_component" "docs" {
  status_page_id = watchfor_status_page.acme.id
  name           = "Documentation"
  monitor_tags   = ["docs"]
}

resource "watchfor_status_page_component_order" "acme" {
  status_page_id = watchfor_status_page.acme.id

  component_ids = [
    watchfor_status_page_component.website.id,
    watchfor_status_page_component.docs.id, # new
    watchfor_status_page_component.api.id,
    watchfor_status_page_component.billing.id,
    watchfor_status_page_component.github.id,
  ]
}
```

The plan is one component to add and the order to update. No other component shows a difference.

## A page that is not for everyone

```terraform
variable "status_page_password" {
  type      = string
  sensitive = true
}

resource "watchfor_status_page" "partners" {
  slug                = "acme-partners"
  name                = "Acme partner status"
  password_wo         = var.status_page_password
  password_wo_version = 1
}
```

Visitors of this page must enter the password. `password_wo` is write-only: it is sent to WatchFor and is not stored in the plan or the state; change `password_wo_version` to send a new password. `password` does the same and keeps the value in the state. See [State and secrets](state-and-secrets.md).

Some words cannot be part of a slug, among them `internal`, `admin`, `support`, `api` and `app`: `acme-internal` is refused, `acme-partners` is not.

`public = false` is something else: it makes the page a draft that answers "not found" to everyone but signed-in members of the organization. Use it to build a page before it is announced.

## Changing the slug

The slug is the address. Changing `slug` keeps the page, with its ID, components, announcements and history, and moves it to the new address at once. The old address then answers "not found", nothing redirects, and the old slug can be taken by any WatchFor organization. Links, embedded badges and feed readers have to be updated by hand. The plan shows a warning when the slug changes.

## Announcements

`watchfor_status_page_announcement` publishes an incident notice. Use it for a notice whose text you know in advance and whose life follows a change you roll out with Terraform, for example a known limitation while a migration runs. With `resolve_on_destroy`, destroying the resource closes the notice and keeps it in the history of the page.

Leave these out of Terraform:

- **Unplanned incidents.** Updates are written as the incident develops, by the people handling it. Post them in the dashboard, through the API, or let `auto_publish_incidents` do it.
- **Scheduled maintenance.** A maintenance notice comes from a maintenance window that is published to the page, and publishing a window to a status page is done in the dashboard. An announcement is not a substitute: while it is open the page reads as degraded.

## What is done in the dashboard

- Uploading the logo. `logo_position` then sets where it sits.
- Publishing a maintenance window to a status page.

The provider does not touch either, so both can be combined with a page that Terraform manages.

## Importing a page that exists

```terraform
import {
  to = watchfor_status_page.acme
  id = "5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35"
}

import {
  to = watchfor_status_page_component.api
  id = "5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35/1e9a4b7c-3d2f-4a68-b5c0-7f8e6d5c4b3a"
}

# The order is imported by the ID of the page.
import {
  to = watchfor_status_page_component_order.acme
  id = "5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35"
}
```

`terraform plan -generate-config-out=generated.tf` writes the resources. The `watchfor_status_page` data source finds the ID of a page by its slug and lists the IDs of its components. A password is not imported; the page keeps the one it has until the configuration sets one.

## API requests

A plan reads each resource once: one request per page, per component, per order resource and per announcement. A page with ten components is twelve requests. See [Rate limits](rate-limits.md).
