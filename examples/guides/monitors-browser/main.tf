data "watchfor_locations" "browsers" {
  browser    = true
  capability = "playwright"
}

data "watchfor_locations" "europe" {
  region  = "Europe"
  browser = false
}

# A scripted journey in a real browser. The script is a Playwright test.
resource "watchfor_playwright_monitor" "checkout" {
  name      = "Checkout journey"
  target    = "https://shop.example.com"
  interval  = 900
  locations = [data.watchfor_locations.browsers.ids[0]]

  settings {
    timeout_seconds = 60
    retry           = true
    script          = <<-EOT
      import { test, expect } from "@playwright/test";

      test("a visitor can reach the cart", async ({ page }) => {
        await page.goto("https://shop.example.com");
        await page.getByRole("link", { name: "Cart" }).click();
        await expect(page).toHaveURL(/cart/);
      });
    EOT
  }
}

# Core Web Vitals of the landing page, as a phone sees it.
resource "watchfor_browser_monitor" "vitals" {
  name      = "Landing page vitals"
  target    = "https://example.com"
  interval  = 3600
  locations = [data.watchfor_locations.browsers.ids[0]]

  settings {
    preset = "mobile"
  }
}

# Alert when the visible content, scripts or forms of key pages change.
resource "watchfor_integrity_monitor" "integrity" {
  name      = "Shop page integrity"
  target    = "https://shop.example.com"
  interval  = 900
  locations = data.watchfor_locations.europe.ids

  settings {
    pages                 = ["https://shop.example.com/", "https://shop.example.com/checkout"]
    text_change_threshold = 25
    ignore_selectors      = [".cookie-banner"]
    check_script_content  = true
  }
}
