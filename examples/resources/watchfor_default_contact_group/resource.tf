resource "watchfor_contact_group" "platform" {
  name = "Platform team"
}

# New monitors and new channels that name no group use this one from now on.
# Declared once per organization. Destroying it leaves the default where it is.
resource "watchfor_default_contact_group" "this" {
  contact_group_id = watchfor_contact_group.platform.id
}
