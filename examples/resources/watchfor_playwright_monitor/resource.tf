data "watchfor_locations" "browsers" {
  browser    = true
  capability = "playwright"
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
