---
page_title: "Many monitors from one variable"
subcategory: ""
description: |-
  Create monitors of different types from one map: a resource per type with for_each, and dynamic settings blocks.
---

# Many monitors from one variable

A team with dozens of monitors usually keeps them as data: a map in a variable, a YAML file read with `yamldecode`, the output of another module. Each monitor type is its own resource (`watchfor_http_monitor`, `watchfor_tcp_monitor`, …), so the configuration has one resource per type the data can contain, and each takes the entries of its type with a filtered `for_each`.

The settings are a block (`settings { … }`), and a block cannot be assigned from a value. A `dynamic "settings"` block writes it from the entry's settings object, or leaves it out:

```terraform
# Many monitors from one variable. Each entry names its type and target and,
# when it needs them, the settings of that type.

variable "monitors" {
  description = "Monitors by name."
  type = map(object({
    type     = string
    target   = string
    interval = optional(number)
    tags     = optional(set(string))

    http = optional(object({
      timeout_seconds  = optional(number)
      keyword_value    = optional(string)
      follow_redirects = optional(bool)
    }))
    tcp = optional(object({
      tls             = optional(bool)
      timeout_seconds = optional(number)
    }))
    dns = optional(object({
      query_type      = optional(string)
      expected_values = optional(set(string))
    }))
  }))

  default = {
    "Website" = {
      type   = "http"
      target = "https://example.com"
      tags   = ["prod"]
      http   = { keyword_value = "Example Domain" }
    }
    "Documentation" = {
      type     = "http"
      target   = "https://docs.example.com"
      interval = 300
    }
    "Database port" = {
      type   = "tcp"
      target = "db.example.com:5432"
      tcp    = { timeout_seconds = 5 }
    }
    "DNS" = {
      type   = "dns"
      target = "example.com"
      dns    = { query_type = "A" }
    }
  }

  validation {
    condition     = alltrue([for m in values(var.monitors) : contains(["http", "tcp", "dns"], m.type)])
    error_message = "Each monitor's type must be http, tcp or dns: the types this configuration has a resource for."
  }
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# One resource per monitor type, each taking the entries of its type.
resource "watchfor_http_monitor" "this" {
  for_each = { for name, m in var.monitors : name => m if m.type == "http" }

  name      = each.key
  target    = each.value.target
  interval  = each.value.interval
  tags      = each.value.tags
  locations = data.watchfor_locations.europe.ids

  # The settings block is written only for the entries that have settings:
  # `each.value.http[*]` is an empty list when `http` is null and a list of
  # one object when it is set.
  dynamic "settings" {
    for_each = each.value.http[*]
    content {
      timeout_seconds  = settings.value.timeout_seconds
      keyword_value    = settings.value.keyword_value
      follow_redirects = settings.value.follow_redirects
    }
  }
}

resource "watchfor_tcp_monitor" "this" {
  for_each = { for name, m in var.monitors : name => m if m.type == "tcp" }

  name      = each.key
  target    = each.value.target
  interval  = each.value.interval
  tags      = each.value.tags
  locations = data.watchfor_locations.europe.ids

  dynamic "settings" {
    for_each = each.value.tcp[*]
    content {
      tls             = settings.value.tls
      timeout_seconds = settings.value.timeout_seconds
    }
  }
}

resource "watchfor_dns_monitor" "this" {
  for_each = { for name, m in var.monitors : name => m if m.type == "dns" }

  name      = each.key
  target    = each.value.target
  interval  = each.value.interval
  tags      = each.value.tags
  locations = data.watchfor_locations.europe.ids

  dynamic "settings" {
    for_each = each.value.dns[*]
    content {
      query_type      = settings.value.query_type
      expected_values = settings.value.expected_values
    }
  }
}

output "monitor_ids" {
  value = merge(
    { for name, m in watchfor_http_monitor.this : name => m.id },
    { for name, m in watchfor_tcp_monitor.this : name => m.id },
    { for name, m in watchfor_dns_monitor.this : name => m.id },
  )
}
```

## How it works

- `{ for name, m in var.monitors : name => m if m.type == "http" }` is the part of the map one resource manages. An entry moves to another resource when its `type` changes: Terraform deletes the old monitor and creates the new one, as the API cannot change a monitor's type.
- The `validation` block catches a type the configuration has no resource for; without it such an entry would be silently ignored.
- `each.value.http[*]` turns a single object into a list: empty when `http` is null, one element when it is set. The block is generated zero or one times.
- Inside `content`, list the arguments the data may carry. An argument whose value is null is the same as leaving it out: the server's default applies and Terraform does not track it.
- Terraform checks the argument names in `content` against the provider's schema. A misspelled name is an error at `terraform validate`.

## Credentials

Do not put credentials into the map. Pass them separately and reference them by key, using the write-only arguments:

```terraform
variable "api_tokens" {
  type      = map(string)
  sensitive = true
}

  # in resource "watchfor_api_monitor" "this"
  dynamic "settings" {
    for_each = each.value.api[*]
    content {
      auth_type               = "bearer"
      bearer_token_wo         = var.api_tokens[each.key]
      bearer_token_wo_version = settings.value.token_version
    }
  }
```

See [State and secrets](state-and-secrets.md).

## Alert rules for all of them

Alert rules follow the same pattern, keyed by the monitors:

```terraform
resource "watchfor_alert_rule" "slow" {
  for_each = { for name, m in var.monitors : name => m if m.type == "http" }

  monitor_id = watchfor_http_monitor.this[each.key].id
  name       = "Slow response"
  metric     = "response_time"
  operator   = ">"
  value      = "2000"
  severity   = "warning"
}
```

## Request budget

Every monitor is one API request per plan (see [Rate limits](rate-limits.md)). A map with a few hundred entries works; plan time is what grows.
