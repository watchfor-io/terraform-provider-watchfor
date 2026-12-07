data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "imap_password" {
  description = "Password of the probe mailbox."
  type        = string
  sensitive   = true
}

# Log in to the mailbox and check how old the newest message is.
resource "watchfor_imap_monitor" "mailbox" {
  name      = "IMAP login"
  target    = "imap.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 993
    tls_mode            = "implicit"
    username            = "probe@example.com"
    password_wo         = var.imap_password
    password_wo_version = 1
    mailbox             = "INBOX"
    check_newest_age    = true
  }
}
