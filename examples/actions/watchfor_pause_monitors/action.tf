# A database migration takes the shop down on purpose. The pipeline pauses
# its monitors before and resumes them afterwards:
#
#   terraform apply -invoke=action.watchfor_pause_monitors.shop
#   ... the migration ...
#   terraform apply -invoke=action.watchfor_resume_monitors.shop
#
# The monitors leave `paused` out of their configuration, so a pause is not
# drift and the next apply does not undo it.
data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

resource "watchfor_http_monitor" "checkout" {
  name      = "Checkout"
  target    = "https://example.com/checkout"
  locations = data.watchfor_locations.europe.ids
  tags      = ["shop"]
}

action "watchfor_pause_monitors" "shop" {
  config {
    tag = "shop"
  }
}

action "watchfor_resume_monitors" "shop" {
  config {
    tag = "shop"
  }
}
