data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A TCP port that must accept TLS connections.
resource "watchfor_tcp_monitor" "postgres" {
  name      = "Database port"
  target    = "db.example.com:5432"
  locations = data.watchfor_locations.europe.ids

  settings {
    timeout_seconds = 5
  }
}

# DNS: the record must exist and resolve to the expected addresses.
resource "watchfor_dns_monitor" "dns" {
  name      = "DNS A record"
  target    = "example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    query_type      = "A"
    resolver        = "1.1.1.1"
    expected_values = ["93.184.215.14"]
    match_mode      = "any_exact"
  }
}

# Ping, with packet loss and latency measured from every location at once.
resource "watchfor_icmp_monitor" "gateway" {
  name                = "Edge gateway"
  target              = "gateway.example.com"
  locations           = data.watchfor_locations.europe.ids
  scheduling_strategy = "roundrobin"

  settings {
    count = 5
  }
}

# Which ports of a host may be open. WatchFor chooses the locations of this
# type itself; you confirm that you may check the host.
resource "watchfor_ports_monitor" "exposed_ports" {
  name   = "Web server port policy"
  target = "www.example.com"

  settings {
    open       = ["80", "443"]
    closed     = ["22", "3306", "5432"]
    authorized = true
  }
}
