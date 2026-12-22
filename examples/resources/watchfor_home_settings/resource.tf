# The home exists: Home Assistant registered it when the WatchFor
# integration was set up there.
data "watchfor_home" "cabin" {
  name = "Cabin"
}

resource "watchfor_home_settings" "cabin" {
  home_id = data.watchfor_home.cabin.id

  # The internet connection there drops now and then: wait longer than usual
  # before the home counts as unreachable.
  silence_seconds = 900

  # Warnings wait until the morning. Critical alerts never wait.
  quiet_start = "22:00"
  quiet_end   = "07:00"
  digest_time = "08:30"
}
