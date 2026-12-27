resource "watchfor_sandbox_group" "agents" {
  name = "Coding agents"
}

resource "watchfor_sandbox_key" "backend" {
  group_id = watchfor_sandbox_group.agents.id
  name     = "Production backend"

  # Changing a value here replaces the key.
  rotation_triggers = {
    version = "1"
  }

  # The new key is made before the old one is revoked.
  lifecycle {
    create_before_destroy = true
  }
}

# The key belongs on the backend that starts the sandboxes, as WATCHFOR_KEY.
# It is sensitive and stored in the state; hand it to a secret store.
output "watchfor_key" {
  value     = watchfor_sandbox_key.backend.key
  sensitive = true
}
