import { expect, test } from "@playwright/test"

test.beforeEach(async ({ context, baseURL }) => {
  const session = process.env.FUNKBILD_E2E_SESSION
  if (!session || !baseURL)
    throw new Error("Run pnpm test:e2e from the repository root")
  await context.addCookies([
    { name: "funkbild_session", value: session, httpOnly: true, url: baseURL },
    { name: "funkbild_is_authenticated", value: "true", url: baseURL },
  ])
})

test("a tier's bitrate is the only setting for the size of its renditions", async ({
  page,
}) => {
  await page.goto("/settings/admin/transcoding")
  const save = page.getByRole("button", { name: "Save changes", exact: true })
  const bitrate = page.getByRole("spinbutton", { name: /^Bitrate/ }).first()
  await expect(bitrate).toBeVisible()
  await expect(page.getByText("Quality", { exact: true })).toHaveCount(0)

  const initial = await bitrate.inputValue()
  for (const value of [String(Number(initial) + 100), initial]) {
    await bitrate.fill(value)
    const request = page.waitForRequest(
      (sent) =>
        sent.method() === "PATCH" &&
        sent.url().endsWith("/admin/config/transcoding"),
    )
    await save.click()
    const body = (await request).postDataJSON()
    expect(body).not.toHaveProperty("quality")
    expect(
      body.tiers.map((tier: { maxrateKbps: number }) => tier.maxrateKbps),
    ).toContain(Number(value))
    // A value typed before the answer arrives is replaced by the saved ones.
    // The message stays in the page after it fades out.
    await expect(page.getByText("Changes saved.")).toBeAttached()
  }
})
