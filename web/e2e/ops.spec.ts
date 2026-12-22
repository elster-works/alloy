import { expect, test } from "@playwright/test"

import type { GameIdentificationStatus } from "../src/api/schema.gen"

test.beforeEach(async ({ context, baseURL }) => {
  const session = process.env.FUNKBILD_E2E_SESSION
  if (!session || !baseURL)
    throw new Error("Run pnpm test:e2e from the repository root")
  await context.addCookies([
    { name: "funkbild_session", value: session, httpOnly: true, url: baseURL },
    { name: "funkbild_is_authenticated", value: "true", url: baseURL },
  ])
})

test("tell a classifier model on disk from one that is loaded or broken", async ({
  page,
}) => {
  const cachedStatus: GameIdentificationStatus = {
    state: "cached",
    model: "owner/name",
    serviceVersion: "1.4.2",
    message: null,
    modelInfo: { name: "bundle", classes: 73, trainedAt: null },
  }
  let status = cachedStatus
  await page.route("**/api/v1/admin/game-identification/status", (route) =>
    route.fulfill({ json: status }),
  )
  await page.goto("/settings/admin/game-suggestions")

  // Files on disk prove nothing about the model, so it is not shown as ready.
  const cached = page.getByText("Not loaded", { exact: true })
  await expect(cached).toBeVisible()
  await expect(page.getByText("funkbild-ml 1.4.2")).toHaveCount(0)
  await cached.hover()
  await expect(
    page.getByText(
      "owner/name · 73 games. On disk, not in memory. It loads when the next upload needs it.",
    ),
  ).toBeVisible()

  // An upload made the classifier load it, and that failed.
  const reason = "The bundle in /cache/name cannot be used: INVALID_PROTOBUF"
  status = {
    ...cachedStatus,
    state: "failed",
    message: reason,
    modelInfo: null,
  }
  const refresh = page.getByRole("button", { name: "Check again" })
  await refresh.click()
  await expect(page.getByText("Failed", { exact: true })).toBeVisible()
  await expect(page.getByText("Couldn't load owner/name")).toBeVisible()
  const explained = page.getByRole("paragraph").filter({ hasText: reason })
  await expect(explained).toBeVisible()

  status = { ...cachedStatus, state: "ready" }
  await refresh.click()
  await expect(page.getByText("funkbild-ml 1.4.2")).toBeVisible()
  await expect(cached).toHaveCount(0)
  await expect(explained).toHaveCount(0)
})
