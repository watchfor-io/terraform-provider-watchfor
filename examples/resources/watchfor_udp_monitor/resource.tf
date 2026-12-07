data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A UDP service: send a request, expect an answer.
resource "watchfor_udp_monitor" "ntp" {
  name      = "NTP over UDP"
  target    = "ntp.example.com:123"
  locations = data.watchfor_locations.europe.ids

  settings {
    # An NTP client request.
    query_base64 = "GwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
    packet_loss  = true
  }
}
