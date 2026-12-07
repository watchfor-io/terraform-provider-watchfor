data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# SPF, DMARC and DKIM records of the mail domain.
resource "watchfor_email_policy_monitor" "domain" {
  name      = "Email authentication"
  target    = "example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    check_spf      = true
    check_dmarc    = true
    check_dkim     = true
    dkim_selectors = "google, selector1"
  }
}
