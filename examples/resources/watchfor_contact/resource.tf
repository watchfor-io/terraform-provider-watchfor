resource "watchfor_contact" "jane" {
  name  = "Jane Doe"
  email = "jane.doe@example.com"
  phone = "+1 555 0100"
}

# A contact is notified through the groups it is in. Membership is set on
# the group.
resource "watchfor_contact_group" "support" {
  name        = "Support"
  contact_ids = [watchfor_contact.jane.id]
}
