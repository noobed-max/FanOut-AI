import { test, expect } from "@playwright/test";

// All tests mock the auth API endpoints — no backend required.

test.describe("Auth — Login flow", () => {
  test("Login form renders with correct fields", async ({ page }) => {
    await page.goto("/login");

    // Page title
    await expect(page).toHaveTitle(/QuillStack/);

    // Form elements present
    await expect(page.locator("#login-email")).toBeVisible();
    await expect(page.locator("#login-password")).toBeVisible();
    await expect(page.locator("#login-submit")).toBeVisible();
    await expect(page.locator("#register-link")).toBeVisible();
  });

  test("Successful login → redirect to /feed", async ({ page }) => {
    // Mock the login API endpoint
    await page.route("**/auth/login", (route) => {
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ access_token: "mock-jwt-token", user_id: "user-1" }),
        headers: {
          "Set-Cookie": "access_token=mock-jwt-token; Path=/; HttpOnly",
        },
      });
    });

    // Mock the feed API (needed after redirect)
    await page.route("**/feed*", (route) => {
      route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ posts: [], next_cursor: null }),
      });
    });

    await page.goto("/login");
    await page.fill("#login-email", "user@example.com");
    await page.fill("#login-password", "password123");
    await page.click("#login-submit");

    // Should redirect to /feed
    await expect(page).toHaveURL(/\/feed/);
  });

  test("Failed login → shows error message", async ({ page }) => {
    await page.route("**/auth/login", (route) => {
      route.fulfill({
        status: 401,
        contentType: "application/json",
        body: JSON.stringify({ error: "invalid credentials" }),
      });
    });

    await page.goto("/login");
    await page.fill("#login-email", "bad@example.com");
    await page.fill("#login-password", "wrongpassword");
    await page.click("#login-submit");

    await expect(page.locator("#login-error")).toBeVisible();
    await expect(page.locator("#login-error")).toContainText("Invalid email or password");
  });

  test("Protected route without cookie → redirects to /login", async ({ page }) => {
    // Clear all cookies to simulate unauthenticated state
    await page.context().clearCookies();

    await page.goto("/feed");

    // Middleware should redirect to /login
    await expect(page).toHaveURL(/\/login/);
  });
});
