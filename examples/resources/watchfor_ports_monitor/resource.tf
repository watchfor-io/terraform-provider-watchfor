# Which ports of a host may be open. WatchFor runs this type from its own
# network, so it has no locations; you confirm that you may check the host.
resource "watchfor_ports_monitor" "web" {
  name   = "Web server port policy"
  target = "www.example.com"

  settings {
    open       = ["80", "443"]
    closed     = ["22", "3306", "5432"]
    authorized = true
  }
}
