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
