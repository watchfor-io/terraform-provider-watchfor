# Every MCP Server monitor whose name starts with "shop-".
list "watchfor_mcp_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every MCP Server monitor with the tag "production".
list "watchfor_mcp_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
