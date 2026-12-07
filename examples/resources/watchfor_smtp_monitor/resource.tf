data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# The mail server must answer on the submission port, and its address must
# have a matching reverse-DNS (PTR) record. tls_mode and verify_tls apply to
# a login (username and password): see the "Email monitors" guide.
resource "watchfor_smtp_monitor" "mail" {
  name      = "SMTP"
  target    = "smtp.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port      = 587
    check_ptr = true
  }
}
