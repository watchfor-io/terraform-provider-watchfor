data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "mcp_token" {
  description = "Bearer token of the MCP server."
  type        = string
  sensitive   = true
}

# An MCP server: the handshake, the tool list, and changes to it.
resource "watchfor_mcp_monitor" "server" {
  name      = "MCP server"
  target    = "https://mcp.example.com/mcp"
  locations = data.watchfor_locations.europe.ids

  settings {
    bearer_token_wo         = var.mcp_token
    bearer_token_wo_version = 1
    track_inventory         = true
  }
}
