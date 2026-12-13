import { join } from "node:path"

import { expect, test as base, type Page } from "@playwright/test"

const test = base.extend<{ visitor: Page }>({
  visitor: async ({ browser, baseURL }, use) => {
    const visitor = await browser.newPage({ baseURL })
    try {
      await use(visitor)
    } finally {
      await visitor.close()
    }
  },
})

test.beforeEach(async ({ context, baseURL }) => {
  const session = process.env.ALLOY_E2E_SESSION
  if (!session || !baseURL)
    throw new Error("Run pnpm test:e2e from the repository root")
  await context.addCookies([
    { name: "alloy_session", value: session, httpOnly: true, url: baseURL },
    { name: "alloy_is_authenticated", value: "true", url: baseURL },
  ])
})

test("browse filtered screenshots across pages without losing an edit", async ({
  page,
}) => {
  await page.goto("/library")
  await page.getByRole("button", { name: "Avalanche", exact: true }).click()
  await page.getByRole("button", { name: "Visibility" }).click()
  await page.getByRole("menuitem", { name: "Public" }).click()

  const cards = page.getByRole("button", { name: /^Edit / })
  await expect(cards).toHaveCount(2)
  await page.getByRole("button", { name: "Edit Victory screen" }).click()
  const title = page.getByRole("textbox", { name: "Title" })
  await expect(title).toHaveValue("Victory screen")
  await page.setViewportSize({ width: 375, height: 812 })
  await page.getByRole("button", { name: "Flip horizontal" }).click()
  const next = page.getByRole("button", { name: "Next library item" })
  await next.click()
  await page.getByRole("button", { name: "Keep editing" }).click()
  await expect(title).toHaveValue("Victory screen")
  await next.click()
  await page.getByRole("button", { name: "Discard changes" }).click()
  await expect(title).toHaveValue("Opening round")
  await page.getByRole("button", { name: "Previous library item" }).click()
  await expect(title).toHaveValue("Victory screen")
  await page.getByRole("link", { name: "Back to library" }).click()
  await expect(cards).toHaveCount(2)
  await page.reload()
  await expect(cards).toHaveCount(2)
  await expect(
    page.getByRole("button", { name: "Edit Opening round" }),
  ).toBeVisible()
})

const profile = "/u/alice/all?game=avalanche"
const continuation = /\/api\/v1\/users\/alice\/clips\?.*cursor=/

test("retry an interrupted profile page without losing the first page", async ({
  page,
}) => {
  await page.goto(profile)
  const first = page.getByRole("link", {
    name: "Open screenshot: Victory screen",
  })
  await expect(first).toBeVisible()
  const posts = page.getByRole("link", { name: /^Open screenshot:/ })
  const pageSize = await posts.count()
  await page.route(continuation, (route) => route.abort(), { times: 1 })
  await page.getByRole("button", { name: "Load more" }).click()
  await expect(page.getByText("Couldn't load more posts")).toBeVisible()
  await expect(first).toBeVisible()
  await page.getByRole("button", { name: "Retry", exact: true }).click()
  await expect(posts.nth(pageSize)).toBeVisible()
  await expect(first).toBeVisible()
})

test("change sort while the previous page is still loading", async ({
  page,
}) => {
  await page.goto(profile)
  const load = page.getByRole("button", { name: "Load more" })
  const oldest = page.getByText("Opening round", { exact: true })
  await expect(load).toBeVisible()
  const posts = page.getByRole("link", { name: /^Open screenshot:/ })
  const pageSize = await posts.count()
  const secondPage = posts.nth(pageSize)
  // Hold the original request until the new sort has paged independently.
  const pending = page.waitForRequest(continuation)
  const interrupted = page.waitForEvent("requestfailed", (request) =>
    continuation.test(request.url()),
  )
  await page.route(
    continuation,
    async (route) => {
      await secondPage.waitFor()
      await route.abort()
    },
    { times: 1 },
  )
  await load.click()
  await pending
  await page.getByRole("button", { name: "Newest" }).click()
  await page.getByRole("menuitem", { name: "Oldest" }).click()
  await expect(oldest).toBeVisible()
  await load.click()
  await expect(secondPage).toBeVisible()
  await interrupted
  await load.click()
  await expect(posts.nth(pageSize * 2)).toBeVisible()
  await expect(oldest).toBeVisible()
})

test("unpost a screenshot, then revoke its shared link", async ({
  page,
  visitor,
}) => {
  await visitor.goto("/screenshots")
  const post = visitor.getByRole("link", { name: "Open screenshot: Overtime" })
  await expect(post).toBeVisible()
  const link = await post.getAttribute("href")
  if (!link) throw new Error("Missing screenshot permalink")

  await page.goto("/library")
  await page.getByRole("button", { name: "Edit Overtime" }).click()
  await page.getByRole("button", { name: "Unpost" }).click()
  await expect(
    page.getByRole("button", { name: "Post", exact: true }),
  ).toBeVisible()
  await visitor.reload()
  await expect(
    visitor.getByRole("link", { name: "Open screenshot: Victory screen" }),
  ).toBeVisible()
  await expect(post).toHaveCount(0)
  await visitor.goto(link)
  const screenshot = visitor.getByRole("img", {
    name: "Screenshot",
    exact: true,
  })
  await expect(screenshot).toHaveJSProperty("naturalWidth", 96)

  const options = page.getByRole("button", { name: "More clip options" })
  await options.click()
  await page.getByRole("menuitem", { name: "Disable Link" }).click()
  await options.click()
  await expect(
    page.getByRole("menuitem", { name: "Create Link" }),
  ).toBeVisible()
  await visitor.reload()
  await expect(
    visitor.getByText("This clip is no longer available."),
  ).toBeVisible()
  await expect(screenshot).toHaveCount(0)
})

for (const { kind, file, title, feed } of [
  {
    kind: "screenshot",
    file: "shot.png",
    title: "Last checkpoint",
    feed: "/screenshots",
  },
  {
    kind: "clip",
    file: "video.mp4",
    title: "On the podium",
    feed: "/u/alice/all",
  },
]) {
  test(`post a ${kind} and open it as a visitor`, async ({ page, visitor }) => {
    const inputs = process.env.ALLOY_E2E_INPUTS
    if (!inputs) throw new Error("Missing media fixtures")
    await page.goto("/library")
    const chooser = page.waitForEvent("filechooser")
    await page.getByRole("button", { name: "Upload", exact: true }).click()
    await (await chooser).setFiles(join(inputs, file))
    await page.getByRole("textbox", { name: "Title" }).fill(title)
    await page.getByRole("button", { name: "Post", exact: true }).click()

    const post = visitor.getByRole("link", { name: `Open ${kind}: ${title}` })
    await expect(async () => {
      await visitor.goto(feed)
      await expect(post).toBeVisible({ timeout: 1000 })
    }).toPass({ timeout: 15000 })
    await expect(
      visitor.getByRole("link", { name: /Open screenshot: Practice / }),
    ).toHaveCount(0)
    await post.click()
    await expect(visitor).toHaveURL(/\/games\/uncategorised\/clips\//)
    if (kind === "screenshot") {
      await expect(
        visitor.getByRole("img", { name: "Screenshot", exact: true }),
      ).toHaveJSProperty("naturalWidth", 96)
      // Uncategorised screenshots fall back to all recent screenshots.
      const more = visitor.getByRole("region", { name: "More screenshots" })
      await expect(
        more.getByRole("link", { name: "Open screenshot: Victory screen" }),
      ).toBeVisible()
      await expect(
        more.getByRole("link", { name: `Open screenshot: ${title}` }),
      ).toHaveCount(0)
    } else {
      const video = visitor.locator("video:visible")
      await expect(video).toHaveJSProperty("videoWidth", 256)
      await expect
        .poll(() => video.evaluate((el: HTMLVideoElement) => el.currentTime))
        .toBeGreaterThan(0)
    }
  })
}

test("show same-game clips in the viewer sidebar and navigate between them", async ({
  visitor,
}) => {
  await visitor.goto("/screenshots")
  await visitor
    .getByRole("link", { name: "Open screenshot: Victory screen" })
    .click()
  const more = visitor.getByRole("region", { name: "More screenshots" })
  const openingRound = more.getByRole("link", {
    name: "Open screenshot: Opening round",
  })
  await expect(openingRound).toBeVisible()
  await expect(
    more.getByRole("link", { name: "Open screenshot: Victory screen" }),
  ).toHaveCount(0)
  await openingRound.click()
  await expect(
    more.getByRole("link", { name: "Open screenshot: Victory screen" }),
  ).toBeVisible()
  await expect(openingRound).toHaveCount(0)
})
