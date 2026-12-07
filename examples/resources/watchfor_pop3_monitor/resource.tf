data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "pop3_password" {
  description = "Password of the probe mailbox."
  type        = string
  sensitive   = true
}

# Log in over POP3 with TLS.
resource "watchfor_pop3_monitor" "mailbox" {
  name      = "POP3 login"
  target    = "pop.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 995
    tls_mode            = "implicit"
    username            = "probe@example.com"
    password_wo         = var.pop3_password
    password_wo_version = 1
  }
}
