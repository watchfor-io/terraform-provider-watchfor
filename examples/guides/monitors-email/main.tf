data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "mailbox_password" {
  type      = string
  sensitive = true
}

# The submission port: connect, STARTTLS, log in.
resource "watchfor_smtp_monitor" "smtp" {
  name      = "Mail submission"
  target    = "smtp.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 587
    tls_mode            = "starttls"
    username            = "probe@example.com"
    password_wo         = var.mailbox_password
    password_wo_version = 1
  }
}

# The mailbox: log in over IMAP and look at the newest message.
resource "watchfor_imap_monitor" "imap" {
  name      = "Mailbox access"
  target    = "imap.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 993
    tls_mode            = "implicit"
    username            = "probe@example.com"
    password_wo         = var.mailbox_password
    password_wo_version = 1
    mailbox             = "INBOX"
    check_newest_age    = true
  }
}

# The whole path: send a message and wait for it to arrive.
resource "watchfor_email_roundtrip_monitor" "delivery" {
  name      = "Mail delivery round trip"
  target    = "smtp.example.com"
  interval  = 900
  locations = [data.watchfor_locations.europe.ids[0]]

  settings {
    smtp_port                = 587
    smtp_tls_mode            = "starttls"
    smtp_username            = "probe@example.com"
    smtp_password_wo         = var.mailbox_password
    smtp_password_wo_version = 1
    to_address               = "probe@example.com"
    receive_protocol         = "imap"
    receive_host             = "imap.example.com"
    receive_same_credentials = true
    delivery_timeout_seconds = 120
    delete_after             = true
  }
}
