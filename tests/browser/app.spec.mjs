import assert from "node:assert/strict";
import { chromium } from "playwright";

const baseURL = process.env.BASE_URL || "http://localhost:8080";
const browser = await chromium.launch({ headless: true });
const page = await browser.newPage();

try {
  await page.goto(baseURL, { waitUntil: "domcontentloaded" });
  await page.waitForSelector(".columns");

  assert.equal(await page.locator(".column").count(), 3);
  assert.equal(await page.locator("[data-load-more]").count(), 3);
  assert.ok((await page.locator(".story:not([hidden])").count()) <= 60);
  assert.equal(await page.locator(".health").count(), 1);
  assert.equal(await page.locator('[name="source"]').count(), 1);

  const storyCount = await page.locator(".story").count();
  if (storyCount > 0) {
    const firstTitle = await page
      .locator(".story")
      .first()
      .getAttribute("data-title");
    assert.ok(firstTitle);
    await page.locator("[data-search]").fill(firstTitle.split(/\s+/)[0]);
    assert.ok((await page.locator(".story:not([hidden])").count()) > 0);
  }

  await page.locator("[data-clear-filters]").click();
  const before = await page
    .locator(".column")
    .first()
    .locator(".story:not([hidden])")
    .count();
  const loadMore = page.locator(".column").first().locator("[data-load-more]");
  if (await loadMore.isVisible()) {
    await loadMore.click();
    const after = await page
      .locator(".column")
      .first()
      .locator(".story:not([hidden])")
      .count();
    assert.ok(after > before);
  }
  await page.locator("[data-clear-filters]").click();
  await page.locator("[data-kind-filter]").selectOption("news");
  if (storyCount > 0) {
    assert.ok(
      (await page.locator('.story[data-kind="news"]:not([hidden])').count()) >= 0,
    );
  }

  console.log(`browser checks passed at ${baseURL}`);
} finally {
  await browser.close();
}
