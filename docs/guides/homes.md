---
page_title: "Homes"
subcategory: ""
description: |-
  Settings and alerting of Home Assistant homes as code: what Home Assistant decides, what Terraform manages, and one set of rules for many homes.
---

# Homes

A **home** is one Home Assistant install that reports to WatchFor. Three parties have a say in it, and each owns its part:

| Who | Decides |
| --- | --- |
| Home Assistant | That the home exists, what it checks, and what counts as a problem. The WatchFor integration registers the home and keeps its list of checks up to date. |
| Terraform | Whatever a configuration sets of the home's settings ([`watchfor_home_settings`](../resources/home_settings.md)) and of who is told about what ([`watchfor_home_alerting`](../resources/home_alerting.md)). |
| The dashboard | Everything else. A setting the configuration leaves out can be changed there, and the next plan does not mention it. |

So there is no resource that creates a home, adds a check or deletes either. Set the integration up in Home Assistant first. The home then appears in the data sources [`watchfor_home`](../data-sources/home.md) and [`watchfor_homes`](../data-sources/homes.md), and the resources take it over by its ID.

## One set of rules for many homes

This configuration gives every home whose name starts with `Rental ` the same quiet window and the same people to tell. A home that is set up later gets them with the next apply.

```terraform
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
```

The rows that have no block here (`batteries_critical`, `system`, `watches`) stay as each home has them.

Do not let such a configuration manage `name`: a home that is renamed out of the prefix leaves the `for_each`. The same goes for a home that is looked up by `name`; look it up by `id` when the configuration renames it.

## What a change does

| Change in the configuration | Effect in WatchFor |
| --- | --- |
| An argument is added or changed | The home gets the new value. |
| An argument is removed from `watchfor_home_settings` or from a row block | Nothing. The value stays and is no longer managed. |
| A row block is removed | Nothing. The plan shows the block as removed and says in a warning that the row stays as it is. To silence a row, keep the block with `enabled = false`. |
| A `check_override` block, or an argument in one, is removed | The check follows its row again in what was removed. |
| A key is added to `checks_without_override` | Every setting of its own that the check has is removed, wherever it was made. |
| A resource is destroyed | Nothing. A warning says so. |

## When Home Assistant changes something

- **A check is removed there.** A `check_override` for it then shows as a difference, and the apply fails with the list of the checks the home has. Remove the block.
- **The integration is removed there.** It deletes its home, unless its options say to pause or to keep it. A configuration with `paused = false` resumes a paused one with the next apply, although nothing reports for it any more; leave `paused` out unless Terraform should decide it.
- **Private mode is switched on there.** The home is renamed to `Home`. A configuration that sets `name` renames it back with the next apply.
- **The home is deleted**, there or in the dashboard. Both resources leave the state with the next refresh. The apply after that fails, because Terraform cannot create a home: remove the resources, or set the integration up again and use the ID of the new home.

After `paused = false`, the home waits for the next report of Home Assistant: the data sources show the state `waiting_first_report` until it arrives.

## Homes that exist

Nothing has to be imported: creating the resources takes the home over and changes only what the configuration sets. To start from what a home has, import it with generated configuration. Terraform 1.14 and later find the homes themselves, with the list resources [`watchfor_home_settings`](../list-resources/home_settings.md) and [`watchfor_home_alerting`](../list-resources/home_alerting.md); see [Adopting existing WatchFor objects](adopting-existing-objects.md). With any version:

```terraform
import {
  to = watchfor_home_alerting.cabin
  id = "2f6b8d1c-4e3a-4b7f-9c05-8a1d2e3f4b5c"
}
```

```shell
terraform plan -generate-config-out=generated.tf
```

The generated configuration has all seven rows and every check that differs from its row. Delete what you do not want to manage.
