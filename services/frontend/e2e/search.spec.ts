import { test, expect } from "@playwright/test";

async function setAuthCookie(page: import("@playwright/test").Page) {
  await page.context().addCookies([
    { name: "access_token", value: "mock-jwt", domain: "localhost", path: "/", httpOnly: true },
  ]);
}

const MOCK_RESULTS = [
  { PostID: "p1", Title: "Kafka Quickstart", Slug: "kafka-quickstart", AuthorName: "Alice", FinalScore: 0.95, PublishedAt: Date.now() },
  { PostID: "p2", Title: "Milvus Vector DB Guide", Slug: "milvus-guide", AuthorName: "Bob", FinalScore: 0.87, PublishedAt: Date.now() },
];

test.describe("Search page", () => {
  test.beforeEach(async ({ page }) => {
    await setAuthCookie(page);
  });

  test("Search page renders input fields", async ({ page }) => {
    // IMPORTANT: Do NOT mock **/search* here — that intercepts the page navigation to /search
    // and returns JSON instead of HTML, causing #search-input to not exist.
    // Only mock routes with query params (actual API calls).

    await page.goto("/search");

    // These elements are in the initial render — no API call needed
    await expect(page.locator("#search-input")).toBeVisible({ timeout: 10_000 });
    await expect(page.locator("#hashtag-input")).toBeVisible({ timeout: 5_000 });
  });

  test("Typing triggers search after 400ms debounce", async ({ page }) => {
    let callCount = 0;

    // Mock only requests that include a query string (?q=...) — not page navigation
    await page.route("**/search?*", (route) => {
      callCount++;
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ results: MOCK_RESULTS }),
      });
    });

    await page.goto("/search");
    await expect(page.locator("#search-input")).toBeVisible({ timeout: 10_000 });

    // Type the search query
    await page.fill("#search-input", "kafka");

    // Wait for debounce (400ms) + API response + React state update
    await expect(page.locator("#search-results")).toContainText("Kafka", { timeout: 3_000 });

    // Debounce ensures ≤ 2 API calls regardless of typing speed
    expect(callCount).toBeLessThanOrEqual(2);
  });

  test("Search results render with correct content", async ({ page }) => {
    await page.route("**/search?*", (route) => {
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ results: MOCK_RESULTS }),
      });
    });

    await page.goto("/search");
    await expect(page.locator("#search-input")).toBeVisible({ timeout: 10_000 });

    await page.fill("#search-input", "kafka");

    await expect(page.locator("#search-results")).toContainText("Kafka Quickstart", { timeout: 3_000 });
    await expect(page.locator("#search-results")).toContainText("Milvus Vector DB Guide");
  });

  test("Search API error → shows error message", async ({ page }) => {
    await page.route("**/search?*", (route) => {
      route.fulfill({
        status: 500,
        contentType: "application/json",
        body: JSON.stringify({ error: "internal error" }),
      });
    });

    await page.goto("/search");
    await expect(page.locator("#search-input")).toBeVisible({ timeout: 10_000 });

    await page.fill("#search-input", "trigger error");

    await expect(page.locator("#search-error")).toBeVisible({ timeout: 3_000 });
    await expect(page.locator("#search-error")).toContainText("Search failed");
  });

  test("Health endpoint returns 200", async ({ page }) => {
    const res = await page.request.get("/api/health");
    expect(res.status()).toBe(200);
    const body = await res.json() as { status: string };
    expect(body.status).toBe("ok");
  });
});
