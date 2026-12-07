data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

variable "sftp_password" {
  description = "Password of the SFTP account."
  type        = string
  sensitive   = true
}

# Log in over SSH and list the directory.
resource "watchfor_sftp_monitor" "files" {
  name      = "SFTP server"
  target    = "sftp.example.com"
  locations = data.watchfor_locations.europe.ids

  settings {
    port                = 22
    username            = "probe"
    password_wo         = var.sftp_password
    password_wo_version = 1
    check_list          = true
  }
}
