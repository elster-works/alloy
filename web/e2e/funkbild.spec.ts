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
  const session = process.env.FUNKBILD_E2E_SESSION
  if (!session || !baseURL)
    throw new Error("Run pnpm test:e2e from the repository root")
  await context.addCookies([
    { name: "funkbild_session", value: session, httpOnly: true, url: baseURL },
    { name: "funkbild_is_authenticated", value: "true", url: baseURL },
  ])
})

test("keep primary navigation in the desktop header and phone bottom bar", async ({
  page,
}) => {
  await page.goto("/")
  const header = page.getByRole("banner")
  const nav = page.getByRole("navigation", { name: "Primary" })
  await expect(header.getByRole("navigation")).toBeVisible()
  const link = (name: string) => nav.getByRole("link", { name, exact: true })
  await expect(link("Clips")).toHaveAttribute("aria-current", "page")
  await link("Screenshots").click()
  await expect(link("Screenshots")).toHaveAttribute("aria-current", "page")

  await page.setViewportSize({ width: 360, height: 740 })
  await expect(header.getByRole("navigation")).toBeHidden()
  await expect(
    page.getByRole("button", { name: /^Upload center/ }),
  ).toHaveCount(0)
  await link("Games").click()
  await expect(link("Games")).toHaveAttribute("aria-current", "page")
  await link("Library").click()
  await expect(link("Library")).toHaveAttribute("aria-current", "page")
  await expect(
    nav.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
  await expect(
    header.getByRole("button", { name: /Open account menu/ }),
  ).toBeVisible()
})

test("open profile and settings from the desktop account menu", async ({
  page,
}) => {
  await page.goto("/")
  const account = page.getByRole("button", { name: /Open account menu/ })
  await account.click()
  await page.getByRole("menuitem", { name: "Profile" }).click()
  await expect(page).toHaveURL(/\/u\/alice(\/all)?$/)
  await account.press("Enter")
  await page.getByRole("menuitem", { name: "Settings" }).press("Enter")
  await expect(page.getByRole("dialog")).toBeVisible()
  await expect(page.getByRole("menu")).toHaveCount(0)
})

test("follow encoding progress while browsing and keep Upload available", async ({
  page,
}) => {
  const clip = {
    id: "encoding-clip",
    title: "Final round",
    status: "processing",
    encodeActive: true,
    encodeStage: "encoding",
    encodeProgress: 42,
  }
  await page.route("**/api/v1/me/clip-queue/events", (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: `event: snapshot\ndata: ${JSON.stringify([clip])}\n\n`,
    }),
  )
  await page.goto("/")
  const center = page.getByRole("button", {
    name: /^Upload center: Processing/,
  })
  await expect(center).toHaveAccessibleName(/42%/)
  await page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Games" })
    .click()
  await center.click()
  await expect(page.getByText("Final round", { exact: true })).toBeVisible()
  await expect(page.getByText("Encoding", { exact: true })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeEnabled()
})

test("open a profile from the search dialog with the keyboard", async ({
  page,
}) => {
  await page.goto("/")
  const trigger = page.getByRole("button", { name: "Search", exact: true })
  await expect(trigger).toBeVisible()
  await page.keyboard.press("ControlOrMeta+k")
  const dialog = page.getByRole("dialog", { name: "Search" })
  const field = dialog.getByRole("combobox", { name: "Search" })
  const result = dialog.getByRole("option", { name: /alice/ })
  await expect(field).toBeFocused()
  await field.fill("alic")
  await expect(result).toHaveAttribute("aria-selected", "true")
  await page.keyboard.press("Escape")
  await expect(dialog).toHaveCount(0)
  await expect(trigger).toBeFocused()

  await trigger.click()
  await expect(field).toHaveValue("")
  await field.fill("alic")
  await expect(result).toBeVisible()
  await page.keyboard.press("Enter")
  await expect(dialog).toHaveCount(0)
  await expect(page).toHaveURL(/\/u\/alice(\/all)?$/)
})

test("search the library and keep the query in the address", async ({
  page,
}) => {
  await page.goto("/library")
  const match = page.getByRole("button", { name: "Edit Victory screen" })
  const other = page.getByRole("button", { name: "Edit Overtime" })
  await expect(other).toBeVisible()
  const trigger = page.getByRole("button", { name: "Search library" })
  await trigger.click()
  await page.getByRole("textbox", { name: "Search library" }).fill("victory")
  await expect(match).toBeVisible()
  await expect(other).toHaveCount(0)
  await page.keyboard.press("Enter")
  await expect(trigger).toBeFocused()
  await page.reload()
  await expect(match).toBeVisible()
  await expect(other).toHaveCount(0)
})

test("jump between transcoding sections without scrolling the settings shell", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1042, height: 640 })
  await page.emulateMedia({ reducedMotion: "reduce" })
  await page.goto("/settings/admin/transcoding")
  const menu = page.getByRole("navigation", { name: "Settings" })
  const close = page.getByRole("button", { name: "Close settings" })
  const search = page.getByRole("searchbox", { name: "Search settings" })
  await expect(close).toBeInViewport({ ratio: 1 })
  const header = await close.boundingBox()
  for (const name of ["Rendition ladder", "Audio", "Codec & encoding"]) {
    const link = menu.getByRole("button", { name, exact: true })
    await link.click()
    await expect(link).toHaveAttribute("aria-current", "location")
    await expect(
      page.getByRole("heading", { name, exact: true }),
    ).toBeInViewport({ ratio: 1 })
    await expect(search).toBeInViewport({ ratio: 1 })
    expect(await close.boundingBox()).toEqual(header)
  }
})

test("save HDR independently for each rendition tier", async ({ page }) => {
  await page.goto("/settings/admin/transcoding")
  const top = page.getByRole("switch", { name: "HDR for 144p10" })
  const bottom = page.getByRole("switch", { name: "HDR for 144p5" })
  const save = page.getByRole("button", { name: "Save changes", exact: true })
  for (const enabled of [true, false]) {
    await top.click()
    await expect(top).toBeChecked({ checked: enabled })
    await expect(bottom).not.toBeChecked()
    await save.click()
    await expect(save).toBeHidden()
    await page.reload()
    await expect(top).toBeChecked({ checked: enabled })
    await expect(bottom).not.toBeChecked()
  }
})

test("keep a sign-in provider draft across immediate registration changes", async ({
  page,
}) => {
  await page.goto("/settings/admin/authentication")
  const name = page.getByRole("textbox", { name: "Display name" })
  const registrations = page.getByRole("switch", { name: "Open registrations" })
  const save = page.getByRole("button", { name: "Save changes", exact: true })
  const original = await name.inputValue()
  const open = await registrations.isChecked()

  await name.fill("Test provider")
  await expect(save).toBeEnabled()
  await expect(page.getByRole("contentinfo").getByRole("alert")).toHaveCount(0)
  for (const checked of [!open, open]) {
    await registrations.click()
    await expect(registrations).toBeChecked({ checked })
    await expect(name).toHaveValue("Test provider")
  }
  await page.getByRole("button", { name: "Cancel", exact: true }).click()
  await expect(name).toHaveValue(original)
  await expect(save).toBeHidden()
})

function badRequest(message: string) {
  return { status: 400, json: { error: { code: "bad_request", message } } }
}

test("keep a profile draft when saving with Enter fails", async ({ page }) => {
  await page.goto("/settings/profile")
  const name = page.getByRole("textbox", { name: "Display name" })
  const original = await name.inputValue()
  await page.route("**/api/v1/me", (route) =>
    route.request().method() === "PATCH"
      ? route.fulfill(badRequest("Name rejected"))
      : route.continue(),
  )
  await name.fill("New name")
  await name.press("Enter")
  await expect(page.getByText("Name rejected", { exact: true })).toBeVisible()
  const appearance = page.getByRole("button", { name: "Appearance" })
  await appearance.click()
  await expect(name).toHaveValue("New name")
  await page.getByRole("button", { name: "Cancel", exact: true }).click()
  await expect(name).toHaveValue(original)
  await appearance.click()
  await expect(page).toHaveURL(/\/settings\/appearance/)
})

test("a failed disable cannot turn Delete account into a retry", async ({
  page,
}) => {
  await page.route("**/api/v1/me/disable", (route) =>
    route.fulfill(badRequest("Disable failed")),
  )
  await page.goto("/settings/account")
  const dialog = page.getByRole("alertdialog")
  await page.getByRole("button", { name: "Disable", exact: true }).click()
  await dialog.getByRole("button", { name: "Disable account" }).click()
  await expect(dialog.getByRole("alert")).toHaveText("Disable failed")
  await dialog.getByRole("button", { name: "Cancel" }).click()
  await page.getByRole("button", { name: "Delete account" }).click()
  await expect(
    dialog.getByRole("button", { name: "Delete account" }),
  ).toBeEnabled()
  await expect(dialog.getByRole("alert")).toHaveCount(0)
})

test("create one game when the form is submitted twice", async ({ page }) => {
  await page.goto("/settings/admin/games")
  await page.getByRole("button", { name: "Add game" }).click()
  const name = page.getByRole("textbox", { name: "Name", exact: true })
  await name.fill("Firefly")
  const create = page.getByRole("button", { name: "Create", exact: true })
  await expect(create).toBeEnabled()
  // Trigger both submits before the first one finishes validating.
  await create.evaluate((button: HTMLButtonElement) => {
    button.click()
    button.click()
  })
  await expect(name).toBeHidden()
  await expect(page.getByText("Firefly", { exact: true })).toHaveCount(1)
})

test("show a usable invite only until the admin closes the dialog", async ({
  page,
  visitor,
}) => {
  await page.goto("/settings/admin/users")
  const invite = page.getByRole("button", { name: "Invite someone" })
  await invite.click()
  await page.getByRole("button", { name: "Create link" }).click()
  const result = page.getByRole("dialog", { name: "Invite link" })
  await expect(result).toBeVisible()
  const link = new URL(await result.locator("code").innerText())
  await result.getByRole("button", { name: "Done" }).click()
  await invite.click()
  await expect(page.getByRole("button", { name: "Create link" })).toBeVisible()
  await visitor.goto(link.pathname + link.hash)
  await expect(
    visitor.getByRole("button", { name: "Create account with passkey" }),
  ).toBeVisible()
})

async function addHashtag(page: Page) {
  await page.getByRole("button", { name: "Add hashtag" }).click()
  const tag = page.getByRole("combobox", { name: "Add hashtag" })
  await tag.fill("#Final_Round!")
  await tag.press("Enter")
  await expect(
    page.getByRole("button", { name: "Remove #final_round" }),
  ).toBeVisible()
  await tag.press("Escape")
}

test("save metadata on a private screenshot without publishing it", async ({
  page,
}) => {
  await page.goto("/library")
  await page
    .getByRole("button", { name: "Edit Practice 1", exact: true })
    .click()
  const description = page.getByPlaceholder("Add a description…")
  await description.fill("  First attempt  ")
  await addHashtag(page)
  const save = page.getByRole("button", { name: "Save", exact: true })
  const title = page.getByRole("textbox", { name: "Title" })
  await title.fill(" ")
  await expect(save).toBeDisabled()
  await title.fill("Practice 1")
  await save.click()
  const post = page.getByRole("button", { name: "Post", exact: true })
  await expect(post).toBeVisible()
  await page.reload()
  await expect(post).toBeVisible()
  await expect(description).toHaveValue("First attempt")
  await expect(
    page.getByRole("button", { name: "Remove #final_round" }),
  ).toBeVisible()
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

test("pick library clips on a phone, then clear the selection", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 640 })
  await page.goto("/library")
  const card = page.getByRole("button", { name: "Edit Victory screen" })
  await expect(card).toBeInViewport()
  await page.getByRole("button", { name: "Select", exact: true }).click()

  // Other specs add clips above this one; keep it clear of the bottom bar.
  await card.evaluate((node) => node.scrollIntoView({ block: "center" }))
  // Phone thumbnails bleed past the page padding; their edge picks too.
  const box = await card.boundingBox()
  if (!box) throw new Error("Missing thumbnail")
  await page.mouse.click(box.x + 4, box.y + box.height - 4)
  await expect(
    page.getByRole("checkbox", { name: "Select Victory screen" }),
  ).toBeChecked()
  await expect(page).toHaveURL(/\/library$/)

  const toolbar = page.getByRole("toolbar", { name: "Selected clips" })
  await expect(toolbar).toContainText("1 selected")
  const clear = toolbar.getByRole("button", { name: "Clear selection" })
  for (const control of [toolbar, clear])
    await expect(control).toBeInViewport({ ratio: 1 })
  await clear.click()
  await expect(toolbar).toBeHidden()
  await expect(
    page.getByRole("button", { name: "Select", exact: true }),
  ).toBeVisible()
})

test("open and close a clip on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 640 })
  await page.goto("/screenshots")
  await page
    .getByRole("link", { name: "Open screenshot: Victory screen" })
    .click()
  const viewer = page.getByRole("dialog")
  await expect(viewer.getByRole("button", { name: "Share" })).toBeVisible()
  // A clip's own link opens the same viewer.
  await page.reload()
  await expect(viewer.getByRole("button", { name: "Share" })).toBeVisible()
  await viewer.getByRole("button", { name: "Close" }).click()
  await expect(viewer).toBeHidden()
})

test("pick a game from the phone menu in place of the chip rail", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 640 })
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Edit Overtime" }),
  ).toBeVisible()
  await page.getByRole("button", { name: "All games" }).click()
  await page.getByRole("menuitem", { name: "Avalanche" }).click()
  await expect(page.getByRole("button", { name: "Edit Overtime" })).toHaveCount(
    0,
  )
  await expect(
    page.getByRole("button", { name: "Avalanche", exact: true }),
  ).toBeInViewport({ ratio: 1 })

  // Link rails stay links: the choice is a navigation.
  await page.goto("/u/alice/all")
  await page.getByRole("button", { name: "All games" }).click()
  await page.getByRole("menuitem", { name: "Avalanche" }).click()
  await expect(page).toHaveURL(/[?&]game=avalanche/)
  await expect(
    page.getByRole("button", { name: "Avalanche", exact: true }),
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

async function selectUpload(page: Page, file: string, title: string) {
  const inputs = process.env.FUNKBILD_E2E_INPUTS
  if (!inputs) throw new Error("Missing media fixtures")
  await page.goto("/library")
  const chooser = page.waitForEvent("filechooser")
  await page.getByRole("button", { name: "Upload", exact: true }).click()
  await (await chooser).setFiles(join(inputs, file))
  await page.getByRole("textbox", { name: "Title" }).fill(title)
}

test("save a private video draft and reopen it in the editor", async ({
  page,
}) => {
  await selectUpload(page, "video.mp4", "Practice draft")
  await page.getByRole("button", { name: "More post options" }).click()
  await page.getByRole("menuitem", { name: "Save as draft" }).click()
  await page.getByRole("button", { name: "Edit Practice draft" }).click()
  await expect(page.locator("video:visible")).toHaveJSProperty(
    "videoWidth",
    256,
  )
  await expect(
    page.getByRole("button", { name: "Post", exact: true }),
  ).toBeVisible()
  await page.getByRole("button", { name: "More clip options" }).click()
  await expect(
    page.getByRole("menuitem", { name: "Create Link" }),
  ).toBeVisible()
})

test("cancel an upload while the server is reserving its clip id", async ({
  page,
}) => {
  await selectUpload(page, "shot.png", "Interrupted upload")
  const reserving = page.getByText("Reserving slot…", { exact: true })
  // Hold creation until the local row is gone. An early delete would miss
  // the clip, leaving it on the server after the reservation succeeds.
  await page.route("**/api/v1/clips", async (route) => {
    if (route.request().method() === "POST") {
      await reserving.waitFor()
      await reserving.waitFor({ state: "hidden" })
    }
    await route.continue()
  })
  const removed = page.waitForResponse(
    (response) => response.request().method() === "DELETE",
  )
  await page.getByRole("button", { name: "Post", exact: true }).click()
  await page.getByRole("button", { name: /^Upload center/ }).click()
  await expect(reserving).toBeVisible()
  await page.getByRole("button", { name: "Cancel", exact: true }).click()
  expect((await removed).status()).toBe(204)
  await page.reload()
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
  await expect(
    page.getByText("Interrupted upload", { exact: true }),
  ).toHaveCount(0)
})

async function checkHoverPreview(page: Page, title: string) {
  const card = page.getByRole("link", {
    name: `Play clip: ${title}`,
    exact: true,
  })
  const preview = card.locator("video")
  await page.evaluate(() => {
    const play = HTMLMediaElement.prototype.play
    HTMLMediaElement.prototype.play = function () {
      HTMLMediaElement.prototype.play = play
      this.dataset.blocked = "true"
      return Promise.reject(
        new DOMException("Autoplay blocked", "NotAllowedError"),
      )
    }
  })
  await card.hover()
  await expect(preview).toHaveAttribute("data-blocked", "true")
  // Readiness events after a rejected play must wait for another hover.
  await preview.dispatchEvent("canplay")
  expect(await preview.evaluate((v: HTMLVideoElement) => v.paused)).toBe(true)
  await page.mouse.move(1, 1)
  const rangeRequests: string[] = []
  const onRequest = (req: {
    url(): string
    headers(): Record<string, string>
  }) => {
    if (req.url().includes("/media/")) {
      rangeRequests.push(req.headers().range ?? "")
    }
  }
  page.on("request", onRequest)
  await card.hover()
  await expect(preview).toHaveJSProperty("paused", false)
  await expect(preview).toHaveJSProperty("muted", true)
  await expect(preview).toHaveAttribute("src", /^blob:/)
  expect(rangeRequests.length).toBeGreaterThan(0)
  for (const range of rangeRequests) {
    expect(range).toMatch(/^bytes=\d+-\d+$/)
  }
  await page.mouse.move(1, 1)
  await expect(preview).toHaveCount(0)
  const countAfterLeave = rangeRequests.length
  await page.waitForTimeout(200)
  expect(rangeRequests.length).toBe(countAfterLeave)
  page.off("request", onRequest)

  // When MediaSource is unavailable, hover falls back to progressive playback.
  await page.evaluate(() => {
    const saved = window.MediaSource
    Object.defineProperty(window, "__savedMediaSource", {
      value: saved,
      configurable: true,
    })
    Object.defineProperty(window, "MediaSource", {
      value: undefined,
      configurable: true,
    })
  })
  try {
    await card.hover()
    await expect(preview).toHaveJSProperty("paused", false)
    await expect(preview).toHaveAttribute(
      "src",
      /\/api\/v1\/clips\/.+\/media\//,
    )
    await page.mouse.move(1, 1)
  } finally {
    await page.evaluate(() => {
      interface SavedWindow extends Window {
        __savedMediaSource?: typeof MediaSource
      }
      // SAFETY: __savedMediaSource was set by this test right above.
      const saved = (window as SavedWindow).__savedMediaSource
      if (saved) {
        Object.defineProperty(window, "MediaSource", {
          value: saved,
          configurable: true,
        })
      }
    })
  }
}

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
    await selectUpload(page, file, title)
    await addHashtag(page)
    await page.getByRole("button", { name: "Post", exact: true }).click()

    const post = visitor.getByRole("link", { name: `Open ${kind}: ${title}` })
    await expect(async () => {
      await visitor.goto(feed)
      await expect(post).toBeVisible({ timeout: 1000 })
    }).toPass({ timeout: 15000 })
    await expect(
      visitor.getByRole("link", { name: /Open screenshot: Practice / }),
    ).toHaveCount(0)
    if (kind === "clip") await checkHoverPreview(visitor, title)
    await post.click()
    await expect(visitor).toHaveURL(/\/games\/uncategorised\/clips\//)
    await expect(
      visitor.getByRole("link", { name: "#final_round" }),
    ).toHaveAttribute("href", "/tags/final_round")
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

test("close a shared clip onto its game page, then step through history", async ({
  visitor,
}) => {
  await visitor.goto("/screenshots")
  const link = await visitor
    .getByRole("link", { name: "Open screenshot: Opening round" })
    .getAttribute("href")
  if (!link) throw new Error("Missing screenshot permalink")

  // A link opened in a new tab: the permalink is its first and only entry,
  // and the game page waits under the viewer.
  const [shared] = await Promise.all([
    visitor.context().waitForEvent("page"),
    visitor.evaluate((url) => window.open(url, "_blank", "noopener"), link),
  ])
  const dialog = shared.getByRole("dialog")
  const screenshot = dialog.getByRole("img", {
    name: "Screenshot",
    exact: true,
  })
  await expect(screenshot).toHaveJSProperty("naturalWidth", 96)
  // The zoom controls show on hover.
  await screenshot.hover()
  await expect(dialog.getByRole("button", { name: "Zoom in" })).toBeVisible()
  const page = shared.getByRole("main")
  const victory = page.getByRole("link", {
    name: "Open screenshot: Victory screen",
  })
  await expect(page.getByRole("link")).toHaveCount(0)

  await shared.keyboard.press("Escape")
  await expect(dialog).toHaveCount(0)
  await expect(shared).toHaveURL(/\/games\/[^/]+$/)
  await expect(victory).toBeVisible()

  await victory.click()
  await expect(shared).toHaveURL(/\/clips\//)
  await expect(dialog).toBeVisible()
  await shared.goBack()
  await expect(dialog).toHaveCount(0)
  await expect(shared).toHaveURL(/\/games\/[^/]+$/)
  await shared.goForward()
  await expect(dialog).toBeVisible()
  await shared.close()
})

test("close a shared clip that has only later history entries", async ({
  visitor,
}) => {
  await visitor.goto("/screenshots")
  const link = await visitor
    .getByRole("link", { name: "Open screenshot: Opening round" })
    .getAttribute("href")
  if (!link) throw new Error("Missing screenshot permalink")
  const [shared] = await Promise.all([
    visitor.context().waitForEvent("page"),
    visitor.evaluate((url) => window.open(url, "_blank", "noopener"), link),
  ])
  const dialog = shared.getByRole("dialog")
  await expect(
    dialog.getByRole("img", { name: "Screenshot", exact: true }),
  ).toHaveJSProperty("naturalWidth", 96)

  // Leave and come back: the permalink is the first entry with one ahead of
  // it, so closing cannot go back and the address stays on the clip. The
  // game page must show all the same.
  await shared.goto("/screenshots")
  await shared.goBack()
  await expect(dialog).toBeVisible()
  await shared.keyboard.press("Escape")
  await expect(dialog).toHaveCount(0)
  await expect(
    shared
      .getByRole("main")
      .getByRole("link", { name: "Open screenshot: Victory screen" }),
  ).toBeVisible()
  await shared.close()
})

test("a session refresh arriving after sign-out cannot restore the account", async ({
  page,
}) => {
  await page.goto("/library")
  const old = await page.request.get("/api/v1/auth/session")
  let release!: () => void
  const hold = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route("**/api/v1/auth/session", async (route) => {
    // Keep the shared browser fixture signed in for the other tests.
    if (route.request().method() === "DELETE") {
      await page.context().clearCookies()
      return route.fulfill({ status: 204 })
    }
    await hold
    await route.fulfill({ json: await old.json() })
  })
  // The theme sync checks the session when a tab returns after 30 seconds.
  const started = page.waitForRequest("**/api/v1/auth/session")
  await page.clock.setFixedTime(new Date(Date.now() + 60_000))
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  )
  await started
  await page.getByRole("button", { name: /Open account menu/ }).click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
  await expect(page).toHaveURL(/\/login$/)
  const refreshed = page.waitForResponse(
    (response) =>
      response.url().endsWith("/auth/session") &&
      response.request().method() === "GET",
  )
  release()
  await (await refreshed).finished()
  await expect(
    page.getByRole("button", { name: /Open account menu/ }),
  ).toHaveCount(0)
  await expect(page).toHaveURL(/\/login$/)
})

test("play SDR and switch to the HDR companion only on the enabled tier", async ({
  page,
  visitor,
}) => {
  await page.goto("/settings/admin/transcoding")
  const ladder = page.locator("#settings-section-ladder")
  await ladder.getByRole("switch", { name: "HDR for 144p10" }).click()
  // Chromium supports AV1 Main 10 without a platform HEVC decoder.
  await ladder.getByRole("combobox").first().click()
  await page.getByRole("option", { name: "AV1", exact: true }).click()
  const save = page.getByRole("button", { name: "Save changes", exact: true })
  await save.click()
  await expect(save).toBeHidden()

  await selectUpload(page, "pq.mp4", "PQ test")
  await page.getByRole("button", { name: "Post", exact: true }).click()
  const post = visitor.getByRole("link", { name: "Open clip: PQ test" })
  await expect(async () => {
    await visitor.goto("/u/alice/all")
    await expect(post).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15000 })
  await post.click()
  const video = visitor.locator("video:visible")
  await expect(video).toHaveAttribute("src", /\/renditions\/144p10\?/)
  await video.hover()
  await visitor
    .getByRole("button", { name: "Settings", exact: true })
    .last()
    .click()
  await visitor.getByText("Quality", { exact: true }).click()
  await expect(
    visitor.getByText("144p10fps SDR", { exact: true }),
  ).toBeVisible()
  await expect(visitor.getByText("144p5fps HDR", { exact: true })).toHaveCount(
    0,
  )
  await visitor.getByText("144p10fps HDR", { exact: true }).click()
  await expect(video).toHaveAttribute("src", /144p10-av1-hdr/)
  await expect(video).toHaveJSProperty("videoWidth", 256)
})
