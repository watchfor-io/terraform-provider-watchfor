data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "api_token" {
  description = "Bearer token of the API."
  type        = string
  sensitive   = true
}

# An API endpoint that needs a token. The token is write-only: it is sent to
# WatchFor and never stored in the plan or the state.
resource "watchfor_api_monitor" "orders" {
  name      = "Orders API"
  target    = "https://api.example.com/health"
  locations = data.watchfor_locations.europe.ids

  settings {
    auth_type               = "bearer"
    bearer_token_wo         = var.api_token
    bearer_token_wo_version = 1

    request_headers = [
      { key = "Accept", value = "application/json" },
    ]
    assertions = [
      { source = "status_code", operator = "eq", value = "200" },
      { source = "json_body", property = "$.status", operator = "eq", value = "ok" },
      { source = "response_time_ms", operator = "lt", value = "800" },
    ]
    extractions = [
      { name = "queue_depth", path = "$.queue.depth" },
    ]
  }
}
