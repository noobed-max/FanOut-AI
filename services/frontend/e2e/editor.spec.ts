import { test, expect } from "@playwright/test";

// Slow filesystem detected (212ms benchmark) — Tiptap dynamic import takes extra time.
// Use 30s timeout for editor-related assertions on all tests in this suite.
test.use({ actionTimeout: 30_000 });

async function setAuthCookie(page: import("@playwright/test").Page) {
  await page.context().addCookies([
    { name: "access_token", value: "mock-jwt", domain: "localhost", path: "/", httpOnly: true },
  ]);
}

test.describe("Dashboard editor", () => {
  test.beforeEach(async ({ page }) => {
    await setAuthCookie(page);
    // Abort WebSocket — not relevant to editor tests
    await page.route("**/*", (route) => {
      if (route.request().url().includes("/ws")) {
        route.abort();
      } else {
        route.continue();
      }
    });
  });

  test("Dashboard page renders Tiptap editor container", async ({ page }) => {
    await page.goto("/dashboard");

    await expect(page.locator("#post-title")).toBeVisible({ timeout: 10_000 });

    // Dynamic import — waits for Tiptap to load (longer timeout for network drive)
    await expect(page.locator("#editor-container")).toBeVisible({ timeout: 30_000 });
    await expect(page.locator("#ai-toolbar")).toBeVisible({ timeout: 30_000 });
  });

  test("AI generate button is present and enabled", async ({ page }) => {
    await page.goto("/dashboard");

    // Wait for editor to fully load (slow filesystem)
    await expect(page.locator("#ai-generate-btn")).toBeVisible({ timeout: 30_000 });

    // Empty prompt → button disabled
    await expect(page.locator("#ai-generate-btn")).toBeDisabled();

    // Type a prompt → button enabled
    await page.fill("#ai-prompt-input", "Write a Kafka tutorial");
    await expect(page.locator("#ai-generate-btn")).toBeEnabled();
  });

  test("AI generate success → content inserted into editor", async ({ page }) => {
    // Delay response slightly so we can assert the "Generating…" state
    await page.route("**/posts/ai/generate", async (route) => {
      await new Promise((r) => setTimeout(r, 600));
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          output: "# Kafka Tutorial\n\nKafka is a distributed event streaming platform.",
        }),
      });
    });

    await page.goto("/dashboard");
    await expect(page.locator("#ai-prompt-input")).toBeVisible({ timeout: 30_000 });

    await page.fill("#ai-prompt-input", "Write a Kafka tutorial");

    // Click generate — intercept fires after 600ms delay
    await page.click("#ai-generate-btn");

    // Button enters "Generating…" state during the 600ms delay
    await expect(page.locator("#ai-generate-btn")).toContainText("Generating", {
      timeout: 2_000,
    });

    // After response arrives, content is inserted into editor
    await expect(page.locator("#tiptap-editor")).toContainText("Kafka", {
      timeout: 8_000,
    });
  });

  test("AI generate error → error message shown", async ({ page }) => {
    await page.route("**/posts/ai/generate", (route) => {
      route.fulfill({
        status: 503,
        contentType: "application/json",
        body: JSON.stringify({ error: "AI service unavailable" }),
      });
    });

    await page.goto("/dashboard");
    await expect(page.locator("#ai-prompt-input")).toBeVisible({ timeout: 30_000 });

    await page.fill("#ai-prompt-input", "Write something");
    await page.click("#ai-generate-btn");

    await expect(page.locator("#ai-error")).toBeVisible({ timeout: 8_000 });
  });

  test("Save draft button calls POST /posts with status=draft", async ({ page }) => {
    let savedPayload: Record<string, unknown> = {};
    await page.route("**/posts", (route) => {
      // Only intercept POST requests (not GET /posts for feed)
      if (route.request().method() === "POST") {
        const body = route.request().postData();
        savedPayload = JSON.parse(body ?? "{}") as Record<string, unknown>;
        route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ post_id: "p-1", slug: "my-post" }),
        });
      } else {
        route.continue();
      }
    });

    await page.goto("/dashboard");
    await page.fill("#post-title", "My Test Post");

    await page.click("#save-draft-btn");

    await expect(page.locator("#dashboard-message")).toContainText("Draft saved", {
      timeout: 8_000,
    });
    expect(savedPayload["status"]).toBe("draft");
    expect(savedPayload["title"]).toBe("My Test Post");
  });
});
