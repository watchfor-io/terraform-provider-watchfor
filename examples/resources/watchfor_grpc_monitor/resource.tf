data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "grpc_token" {
  description = "Token of the gRPC service."
  type        = string
  sensitive   = true
}

# Calls one method of a gRPC service and checks the answer. The token goes in
# a metadata entry's write-only value: it is not stored in the state.
resource "watchfor_grpc_monitor" "inventory" {
  name      = "Inventory service"
  target    = "grpc.example.com:443"
  locations = data.watchfor_locations.europe.ids

  settings {
    mode         = "call"
    tls          = true
    method       = "acme.inventory.v1.Inventory/GetItem"
    request_json = jsonencode({ id = "probe" })
    accept_codes = ["OK", "NOT_FOUND"]
    metadata = [
      { key = "x-tenant", value = "acme" },
      { key = "authorization", value_wo = "Bearer ${var.grpc_token}", value_wo_version = 1, secret = true },
    ]
    assertions = [
      { path = "$.id", op = "eq", value = "probe" },
    ]
  }
}
