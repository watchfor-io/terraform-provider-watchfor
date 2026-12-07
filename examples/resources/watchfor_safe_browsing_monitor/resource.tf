# Whether Google Safe Browsing lists the site. WatchFor runs this type from
# its own network, and it has no settings.
resource "watchfor_safe_browsing_monitor" "site" {
  name   = "Safe Browsing"
  target = "https://example.com"
}
