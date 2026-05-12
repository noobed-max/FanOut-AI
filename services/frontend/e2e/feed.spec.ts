import { test, expect } from "@playwright/test";

async function setAuthCookie(page: import("@playwright/test").Page) {
  await page.context().addCookies([
    {
      name: "access_token",
      value: "mock-jwt-token",
      domain: "localhost",
      path: "/",
      httpOnly: true,
    },
  ]);
}

const MOCK_POSTS = Array.from({ length: 20 }, (_, i) => ({
  post_id: `post-${i}`,
  title: `Test Post ${i}`,
  slug: `test-post-${i}`,
  excerpt: `Excerpt for post ${i}`,
  author_name: "Alice",
  author_id: "user-1",
  published_at: Date.now() - i * 1000,
  hashtags: "golang,kafka",
}));

const MOCK_PAGE2 = Array.from({ length: 5 }, (_, i) => ({
  post_id: `p2-post-${i}`,
  title: `Page 2 Post ${i}`,
  slug: `page2-post-${i}`,
  excerpt: `Page 2 excerpt ${i}`,
  author_name: "Bob",
  author_id: "user-2",
  published_at: Date.now() - (20 + i) * 1000,
  hashtags: "rust,wasm",
}));

// Register all mocks — called at the start of each test
async function mockFeedRoutes(page: import("@playwright/test").Page) {
  // Page 1 — initial load
  await page.route("**/feed?limit=20", (route) => {
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ posts: MOCK_POSTS, next_cursor: "cursor-page-2" }),
    });
  });

  // Page 2 — infinite scroll
  await page.route("**/feed?cursor=cursor-page-2&limit=20", (route) => {
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ posts: MOCK_PAGE2, next_cursor: null }),
    });
  });
}

test.describe("Feed page", () => {
  test("Feed loads and renders post cards", async ({ page }) => {
    await setAuthCookie(page);
    await mockFeedRoutes(page);

    await page.goto("/feed");

    // Feed list must be visible with posts inside (not empty div)
    await expect(page.locator("#feed-list article").first()).toBeVisible({ timeout: 10_000 });

    // Check first two cards — exact IDs
    await expect(page.locator("#post-card-post-0")).toBeVisible();
    await expect(page.locator("#post-card-post-1")).toBeVisible();
  });

  test("Feed shows loading state initially", async ({ page }) => {
    await setAuthCookie(page);

    // Register a SLOW feed response to catch the loading indicator
    await page.route("**/feed?limit=20", async (route) => {
      await new Promise((r) => setTimeout(r, 500));
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ posts: MOCK_POSTS, next_cursor: null }),
      });
    });

    await page.goto("/feed");

    // Loading indicator visible during the 500ms delay
    await expect(page.locator("#feed-loading")).toBeVisible({ timeout: 3_000 });

    // Posts appear after response
    await expect(page.locator("#post-card-post-0")).toBeVisible({ timeout: 8_000 });
  });

  test("Infinite scroll sentinel triggers next page load", async ({ page }) => {
    await setAuthCookie(page);
    await mockFeedRoutes(page);

    await page.goto("/feed");

    // Wait for first page
    await expect(page.locator("#post-card-post-0")).toBeVisible({ timeout: 10_000 });

    // Scroll to bottom to trigger IntersectionObserver on #feed-sentinel
    await page.evaluate(() => {
      const sentinel = document.querySelector("#feed-sentinel");
      sentinel?.scrollIntoView();
    });

    // Second page items appear — use the p2- prefix
    await expect(page.locator("#post-card-p2-post-0")).toBeVisible({ timeout: 10_000 });
  });
});
