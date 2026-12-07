data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A WebSocket endpoint: the handshake, a ping, and an answer to a message.
resource "watchfor_websocket_monitor" "socket" {
  name      = "Live updates socket"
  target    = "wss://ws.example.com/socket"
  locations = data.watchfor_locations.europe.ids

  settings {
    check_ping     = true
    send_message   = "ping"
    expect_pattern = "pong"
  }
}
