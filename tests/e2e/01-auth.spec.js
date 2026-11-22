const { test, expect } = require("@playwright/test");
const {
  PASSWORD,
  uniqueEmail,
  register,
  login,
  logout,
  trackErrors,
} = require("./helpers");

test.describe("authentication and navigation", () => {
  test("landing page renders and links to the auth pages", async ({ page }) => {
    const errors = trackErrors(page);
    await page.goto("/landing.html");
    await expect(page.getByRole("heading", { name: /Edit and process video/i })).toBeVisible();
    await page.getByRole("link", { name: "Log in" }).first().click();
    await page.waitForURL("**/login.html");
    await expect(page.locator("#loginForm")).toBeVisible();
    await page.getByRole("link", { name: /Create account|Sign up/i }).first().click();
    await page.waitForURL("**/register.html");
    await expect(page.locator("#registerForm")).toBeVisible();
    expect(errors).toEqual([]);
  });

  test("registration validates mismatched passwords", async ({ page }) => {
    await page.goto("/register.html");
    await page.fill("#email", uniqueEmail("mismatch"));
    await page.fill("#password", PASSWORD);
    await page.fill("#passwordConfirm", PASSWORD + "x");
    await page.click('#registerForm button[type="submit"]');
    await expect(page.locator("#error")).toHaveText("Passwords do not match");
    await expect(page).toHaveURL(/register\.html/);
  });

  test("registration rejects an invalid email and a weak password", async ({ page }) => {
    await page.goto("/register.html");
    await page.fill("#email", "not-an-email");
    await page.fill("#password", PASSWORD);
    await page.fill("#passwordConfirm", PASSWORD);
    await page.click('#registerForm button[type="submit"]');
    await expect(page.locator("#error")).toContainText(/invalid email/i);

    await page.fill("#email", uniqueEmail("weak"));
    await page.fill("#password", "short");
    await page.fill("#passwordConfirm", "short");
    await page.click('#registerForm button[type="submit"]');
    await expect(page.locator("#error")).toContainText(/password does not meet policy/i);
  });

  test("register, persist session across reload and navigation, then logout", async ({ page }) => {
    const errors = trackErrors(page);
    const { email } = await register(page);

    await page.reload();
    await expect(page.locator("#userInfo")).toHaveText(email);
    await page.goto("/account.html");
    await expect(page.locator("#changePassForm")).toBeVisible();
    await page.goto("/app.html");
    await expect(page.locator("#toolsHeading")).toBeVisible();

    await logout(page);
    await expect(page).toHaveURL(/landing\.html/);
    await page.goto("/app.html");
    await page.waitForURL("**/login.html");
    expect(errors).toEqual([]);
  });

  test("invalid login shows an error; valid login succeeds", async ({ page }) => {
    const email = uniqueEmail("login");
    await register(page, { email });
    await logout(page);

    await page.goto("/login.html");
    await page.fill("#email", email);
    await page.fill("#password", "WrongPassword1");
    await page.click('#loginForm button[type="submit"]');
    await expect(page.locator("#error")).toContainText(/invalid email or password/i);
    await expect(page).toHaveURL(/login\.html/);

    await login(page, email);
    await expect(page.locator("#toolsHeading")).toBeVisible();
  });

  test("protected pages redirect unauthenticated visitors to login", async ({ browser }) => {
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto("/app.html");
    await page.waitForURL("**/login.html");
    await page.goto("/editor.html");
    await page.waitForURL("**/login.html");
    await page.goto("/account.html");
    await page.waitForURL("**/login.html");
    await context.close();
  });

  test("theme toggle changes the theme and persists across reload", async ({ page }) => {
    await register(page);
    const initial = await page.evaluate(() => document.documentElement.dataset.theme);
    await page.click("#themeToggle");
    const changed = await page.evaluate(() => document.documentElement.dataset.theme);
    expect(changed).not.toBe(initial);
    await page.reload();
    await expect(page.locator("#toolsHeading")).toBeVisible();
    const persisted = await page.evaluate(() => document.documentElement.dataset.theme);
    expect(persisted).toBe(changed);
  });
});
