# Every WebSocket monitor whose name starts with "shop-".
list "watchfor_websocket_monitor" "shop" {
  provider = watchfor

  config {
    name_prefix = "shop-"
  }
}

# Every WebSocket monitor with the tag "production".
list "watchfor_websocket_monitor" "production" {
  provider = watchfor

  config {
    tag = "production"
  }
}
