data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A page that must answer and contain a text.
resource "watchfor_http_monitor" "website" {
  name      = "Website"
  target    = "https://example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    timeout_seconds      = 10
    keyword_value        = "Example Domain"
    keyword_mode         = "contains"
    expiry_reminder_days = [14, 3]
  }
}

# An API call with assertions on the answer and a value charted over time.
variable "api_token" {
  type      = string
  sensitive = true
}

resource "watchfor_api_monitor" "orders_api" {
  name      = "Orders API"
  target    = "https://api.example.com/v1/orders/health"
  locations = data.watchfor_locations.europe.ids

  settings {
    method                  = "GET"
    auth_type               = "bearer"
    bearer_token_wo         = var.api_token
    bearer_token_wo_version = 1

    request_headers = [
      { key = "Accept", value = "application/json" },
    ]
    assertions = [
      { source = "status_code", operator = "eq", value = "200" },
      { source = "json_body", property = "$.status", operator = "eq", value = "ok" },
    ]
    extractions = [
      { name = "queue_depth", path = "$.queue.depth" },
    ]
  }
}

# A gRPC service, by its standard health check.
resource "watchfor_grpc_monitor" "inventory_grpc" {
  name      = "Inventory gRPC"
  target    = "grpc.example.com:443"
  locations = data.watchfor_locations.europe.ids

  settings {
    mode          = "health"
    tls           = true
    service       = "acme.inventory.v1.Inventory"
    expect_health = "SERVING"
  }
}
