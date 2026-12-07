data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "ftp_password" {
  description = "Password of the FTP account."
  type        = string
  sensitive   = true
}

# Log in over FTPS and list the directory.
resource "watchfor_ftp_monitor" "files" {
  name      = "File server"
  target    = "ftp.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 21
    secure              = true
    username            = "probe"
    password_wo         = var.ftp_password
    password_wo_version = 1
    check_list          = true
  }
}
