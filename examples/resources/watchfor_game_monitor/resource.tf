data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A game server: up, players online, packet loss.
resource "watchfor_game_monitor" "server" {
  name      = "CS2 server"
  target    = "play.example.com:27015"
  locations = data.watchfor_locations.europe.ids

  settings {
    preset       = "cs2"
    players      = true
    packet_loss  = true
    packet_count = 5
  }
}
