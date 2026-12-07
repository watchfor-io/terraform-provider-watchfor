data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A website: every minute, from every European location in turn.
resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  interval  = 60
  locations = data.watchfor_locations.europe.ids
  tags      = ["prod", "team:web"]

  settings {
    timeout_seconds = 10
    keyword_value   = "Example Domain"
    keyword_mode    = "contains"
  }
}

variable "status_token" {
  description = "Token of the status endpoint."
  type        = string
  sensitive   = true
}

# A page behind a header token. The header's value is write-only: it is sent
# to WatchFor and never stored in the plan or the state.
resource "watchfor_http_monitor" "status" {
  name      = "Status endpoint"
  target    = "https://example.com/status"
  locations = data.watchfor_locations.europe.ids

  settings {
    request_headers = [
      { key = "Accept", value = "text/html" },
      { key = "X-Status-Token", value_wo = var.status_token, value_wo_version = 1 },
    ]
  }
}
