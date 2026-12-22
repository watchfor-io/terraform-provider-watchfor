data "watchfor_home" "cabin" {
  name = "Cabin"
}

resource "watchfor_contact_group" "family" {
  name = "Family"

  # The home keeps telling this group when watchfor_home_alerting is
  # destroyed, and a group that is in use is not deleted without this.
  force_destroy = true
}

resource "watchfor_home_alerting" "cabin" {
  home_id = data.watchfor_home.cabin.id

  unreachable {
    contact_group_ids = [watchfor_contact_group.family.id]
  }

  safety {
    urgency           = "critical"
    contact_group_ids = [watchfor_contact_group.family.id]
  }

  # Nobody is told about batteries that are getting low.
  batteries_low {
    enabled = false
  }

  # The Zigbee coordinator is in the row devices_offline, but matters more
  # than a single device.
  check_override {
    key     = "zigbee"
    urgency = "critical"
  }
}
