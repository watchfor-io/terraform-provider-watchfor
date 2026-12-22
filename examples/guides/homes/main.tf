data "watchfor_homes" "all" {}

locals {
  # Every home whose name starts with "Rental ".
  rentals = { for h in data.watchfor_homes.all.homes : h.id => h.name if startswith(h.name, "Rental ") }
}

resource "watchfor_contact_group" "caretakers" {
  name = "Caretakers"

  # The homes keep telling this group when their alerting is destroyed, and
  # a group that is in use is not deleted without this.
  force_destroy = true
}

resource "watchfor_home_settings" "rental" {
  for_each = local.rentals
  home_id  = each.key

  quiet_start = "21:00"
  quiet_end   = "08:00"
}

resource "watchfor_home_alerting" "rental" {
  for_each = local.rentals
  home_id  = each.key

  unreachable {
    contact_group_ids = [watchfor_contact_group.caretakers.id]
  }

  safety {
    urgency           = "critical"
    contact_group_ids = [watchfor_contact_group.caretakers.id]
  }

  batteries_low {
    urgency           = "digest"
    contact_group_ids = [watchfor_contact_group.caretakers.id]
  }

  # Guests switch lamps off at the wall: nobody is told.
  devices_offline {
    enabled = false
  }
}
