data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "mail_password" {
  description = "Password of the probe mailbox."
  type        = string
  sensitive   = true
}

# Sends a message through the mail server and waits for it in the mailbox.
resource "watchfor_email_roundtrip_monitor" "mail" {
  name      = "Mail delivery"
  target    = "smtp.example.com"
  interval  = 600
  locations = data.watchfor_locations.europe.ids

  settings {
    smtp_port                = 587
    smtp_tls_mode            = "starttls"
    smtp_username            = "probe@example.com"
    smtp_password_wo         = var.mail_password
    smtp_password_wo_version = 1
    from_address             = "probe@example.com"
    to_address               = "probe@example.com"
    receive_protocol         = "imap"
    receive_host             = "imap.example.com"
    receive_port             = 993
    receive_tls_mode         = "implicit"
    receive_same_credentials = true
    delivery_timeout_seconds = 120
    delete_after             = true
  }
}
