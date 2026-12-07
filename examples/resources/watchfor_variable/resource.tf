# A plain variable. Checks read it as {{STAGING_URL}} or process.env.STAGING_URL.
resource "watchfor_variable" "staging_url" {
  name  = "STAGING_URL"
  value = "https://staging.example.com"
}

# A secret. The value is write-only: it is sent to WatchFor and is stored
# neither in the plan nor in the state.
variable "login_password" {
  type      = string
  sensitive = true
}

resource "watchfor_variable" "login_password" {
  name             = "LOGIN_PASSWORD"
  secret           = true
  value_wo         = var.login_password
  value_wo_version = 1 # change the number to send a new value
}
