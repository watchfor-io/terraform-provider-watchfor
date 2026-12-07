data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The certificate: validity, expiry and the TLS configuration's grade.
resource "watchfor_ssl_monitor" "site" {
  name      = "TLS certificate"
  target    = "example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    port                 = 443
    track_tls_grade      = true
    expiry_reminder_days = [30, 7, 1]
  }
}
