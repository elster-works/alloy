import { expect, test } from "@playwright/test"

import { signIn } from "./helpers"

test.beforeEach(({ page }) => signIn(page))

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
    // The message stays in the page after it fades out.
    await expect(page.getByText("Changes saved.")).toBeAttached()
  }
})

test("a bitrate edited during a save can be saved again", async ({ page }) => {
  await page.goto("/settings/admin/transcoding")
  const bitrate = page.getByRole("spinbutton", { name: /^Bitrate/ }).first()
  const save = page.getByRole("button", { name: "Save changes", exact: true })
  const original = await bitrate.inputValue()
  await bitrate.fill(String(Number(original) + 100))
  await page.route(
    "**/api/v1/admin/config/transcoding",
    async (route) => {
      await bitrate.fill(original)
      await route.continue()
    },
    { times: 1 },
  )
  await save.click()
  await expect(bitrate).toHaveValue(original)
  await expect(save).toBeEnabled()
  await expect(page.getByText("You have unsaved changes.")).toBeVisible()
  await save.click()
  await expect(page.getByText("Changes saved.")).toBeAttached()
  await page.reload()
  await expect(bitrate).toHaveValue(original)
})
