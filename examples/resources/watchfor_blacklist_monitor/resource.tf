data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The mail server's address on the usual blocklists.
resource "watchfor_blacklist_monitor" "mail" {
  name      = "Mail server reputation"
  target    = "mail.example.com"
  interval  = 3600
  locations = data.watchfor_locations.europe.ids

  settings {
    rbls_text = "bl.spamcop.net\nb.barracudacentral.org"
  }
}
