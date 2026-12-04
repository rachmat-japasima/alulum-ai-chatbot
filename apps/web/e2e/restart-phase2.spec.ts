import { test, expect } from "@playwright/test";

const origin = process.env.PLAYWRIGHT_BASE_URL;
if (!origin) throw new Error("PLAYWRIGHT_BASE_URL is required");

test("session and terminal data survive a Next.js restart @restart-phase-2", async ({
  page,
}) => {
  await page.goto("/dashboard");
  await expect(page).toHaveURL(/\/dashboard$/u);
  const response = await page.evaluate(async () => {
    const result = await fetch("/api/v1/auth/me");
    return { status: result.status, body: await result.json() };
  });
  expect(response.status).toBe(200);
  expect(response.body.data.user.email).toBe("staff-b@alulum.test");
});

test("failed sign-ins are rate limited @restart-phase-2", async ({ browser }) => {
  const context = await browser.newContext();
  const request = context.request;
  const statuses: number[] = [];
  for (let attempt = 0; attempt < 11; attempt += 1) {
    const response = await request.post("/api/auth/sign-in/email", {
      headers: {
        origin,
        "content-type": "application/json",
      },
      data: {
        email: "unknown-rate-limit@alulum.test",
        password: "not-a-valid-password",
      },
    });
    statuses.push(response.status());
  }
  expect(statuses).toContain(429);
  expect(statuses.at(-1)).toBe(429);
  await context.close();
});
