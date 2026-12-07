terraform {
  required_version = ">= 1.11"

  required_providers {
    watchfor = {
      source  = "watchfor-io/watchfor"
      version = "~> 0.1"
    }
  }
}

# The API key is read from the WATCHFOR_API_KEY environment variable, which
# keeps it out of the configuration and out of version control.
provider "watchfor" {}
