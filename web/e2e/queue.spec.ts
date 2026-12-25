import { expect, test, type Page } from "@playwright/test"

import type { Clip, QueueClip } from "../src/api/schema.gen"
import {
  createClip,
  deleteClipQuietly,
  fixturePath,
  mockPermissions,
  refuse,
  signIn,
} from "./helpers"

const EVENTS = "**/api/v1/me/clip-queue/events"
const CREATE = /\/api\/v1\/clips$/

test.beforeEach(({ page }) => signIn(page))

async function pickFile(page: Page, file: string) {
  const chooser = page.waitForEvent("filechooser")
  await page.getByRole("button", { name: "Upload", exact: true }).click()
  await (await chooser).setFiles(fixturePath(file))
}

async function selectUpload(page: Page, file: string, title: string) {
  await page.goto("/library")
  await pickFile(page, file)
  await page.getByRole("textbox", { name: "Title" }).fill(title)
}

async function choose(page: Page, option: "Create Link" | "Save as draft") {
  const privacy = option === "Create Link" ? "Unlisted" : "Private"
  await page.getByRole("radio", { name: privacy, exact: true }).check()
  await page.getByRole("button", { name: option, exact: true }).click()
  // On a phone, a toast lands under the pointer, which would keep it open.
  await page.mouse.move(0, 0)
}

const center = (page: Page) =>
  page.getByRole("button", { name: /^Upload center/ })
const row = (page: Page, title: string) =>
  page.getByRole("article", { name: title, exact: true })
const action = (page: Page, title: string, name: string) =>
  row(page, title).getByRole("button", { name, exact: true })
/** Toasts live in their own region, apart from the queue's rows. */
const toast = (page: Page, text: string | RegExp) =>
  page.locator(".funkbild-toast").filter({ hasText: text })

/** Reads the id createClip answers for the next upload the server accepts. */
async function nextClipId(page: Page): Promise<string> {
  const response = await page.waitForResponse(
    (candidate) =>
      candidate.request().method() === "POST" &&
      CREATE.test(new URL(candidate.url()).pathname) &&
      candidate.ok(),
  )
  const { clipId }: { clipId: string } = await response.json()
  return clipId
}

async function readClip(page: Page, id: string): Promise<Clip> {
  const response = await page.request.get(`/api/v1/clips/${id}`)
  expect(response.status()).toBe(200)
  return response.json()
}

async function uploadDraft(page: Page, title: string): Promise<string> {
  await selectUpload(page, "video.mp4", title)
  const id = nextClipId(page)
  await choose(page, "Save as draft")
  const clipId = await id
  await expect
    .poll(async () => (await readClip(page, clipId)).status)
    .toBe("ready")
  return clipId
}

function queueClip(clip: Partial<QueueClip> & { id: string }): QueueClip {
  return {
    mediaKind: "video",
    title: clip.id,
    privacy: "public",
    status: "ready",
    encodeActive: false,
    encodeProgress: 0,
    encodeStage: null,
    encodeTier: null,
    encodeTierIndex: null,
    encodeTierCount: null,
    failureReason: null,
    hasThumb: false,
    thumbVersion: null,
    thumbBlurHash: null,
    sourceVersion: null,
    renditionCount: 0,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    gameId: null,
    gameSlug: null,
    ...clip,
  }
}

/** Replaces the queue stream with one snapshot, sent again on reconnects. */
async function mockQueue(page: Page, clips: QueueClip[]) {
  await page.route(EVENTS, (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: `event: snapshot\ndata: ${JSON.stringify(clips)}\n\n`,
    }),
  )
}

test("cancelling can't remove a trimmed clip, deleting it asks first", async ({
  page,
}) => {
  const id = await uploadDraft(page, "Trimmed ace")
  const clip = { id, title: "Trimmed ace", privacy: "private" } as const
  const trimmed = await page.request.post(`/api/v1/clips/${id}/trim`, {
    data: { startMs: 0, endMs: 1000 },
  })
  expect(trimmed.ok()).toBe(true)

  // While the trim runs, the clip looks like an upload that is processing.
  await mockQueue(page, [
    queueClip({ ...clip, status: "processing", encodeActive: true }),
  ])
  await page.reload()
  await center(page).click()
  await expect(row(page, "Trimmed ace")).toContainText("Processing")
  await expect(row(page, "Trimmed ace").getByRole("button")).toHaveCount(0)

  // A queue that lags behind the server still offers to cancel. The server
  // refuses, and the clip comes back into view.
  await page.unroute(EVENTS)
  await mockQueue(page, [queueClip({ ...clip, status: "pending" })])
  await page.reload()
  await center(page).click()
  await action(page, "Trimmed ace", "Cancel").click()
  await expect(
    toast(page, "The upload had already finished, so the clip was kept."),
  ).toBeVisible()
  // The queue closed with its only row.
  await center(page).click()
  await expect(row(page, "Trimmed ace")).toBeVisible()
  await readClip(page, id)

  // Deleting is its own action, and only the confirmation runs it.
  await page.unroute(EVENTS)
  await expect
    .poll(async () => (await readClip(page, id)).encodeActive)
    .toBe(false)
  await expect(row(page, "Trimmed ace")).toContainText("Private")
  await action(page, "Trimmed ace", "Delete clip").click()
  const dialog = page.getByRole("alertdialog", { name: "Delete this clip?" })
  await dialog.getByRole("button", { name: "Cancel" }).click()
  await expect(dialog).toBeHidden()
  await readClip(page, id)
  await center(page).click()
  await action(page, "Trimmed ace", "Delete clip").click()
  await dialog.getByRole("button", { name: "Delete clip" }).click()
  await expect(dialog).toBeHidden()
  await center(page).click()
  await expect(row(page, "Trimmed ace")).toHaveCount(0)
  expect((await page.request.get(`/api/v1/clips/${id}`)).status()).toBe(404)
})

test("a phone shows a refused reservation, retries it and then has the link", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  await page.setViewportSize({ width: 360, height: 740 })
  await selectUpload(page, "shot.png", "Pocket clutch")
  await expect(center(page)).toHaveCount(0)
  await page.evaluate(() => navigator.clipboard.writeText("before"))
  const clipboard = () => page.evaluate(() => navigator.clipboard.readText())

  const full = refuse(
    507,
    "insufficient_storage",
    "The server is out of storage space",
  )
  await page.route(CREATE, full)
  await choose(page, "Create Link")
  await expect(toast(page, 'Couldn\'t upload "Pocket clutch"')).toContainText(
    "The server is out of storage space",
  )
  // No link leads to a clip the server never accepted.
  expect(await clipboard()).toBe("before")

  await expect(center(page)).toHaveAccessibleName("Upload center: 1 failed")
  await expect(center(page)).toBeInViewport({ ratio: 1 })
  await center(page).click()
  await expect(row(page, "Pocket clutch")).toContainText(
    "The server is out of storage space",
  )
  for (const name of ["Retry", "Remove from queue"])
    await expect(action(page, "Pocket clutch", name)).toBeInViewport({
      ratio: 1,
    })

  await page.unroute(CREATE, full)
  const id = nextClipId(page)
  await action(page, "Pocket clutch", "Retry").click()
  const link = new RegExp(`/clips/${await id}$`)
  // The first click's clipboard access is spent, so the link is offered.
  const ready = toast(page, "Your clip link is ready")
  await expect(ready).toContainText(await id)
  await ready.getByRole("button", { name: "Copy link" }).click()
  await expect.poll(clipboard).toMatch(link)

  // The finished clip stays in reach until the queue was looked at.
  await center(page).click()
  await expect(action(page, "Pocket clutch", "Copy link")).toBeVisible()
  await expect(row(page, "Pocket clutch")).toContainText("Unlisted")
  await page.keyboard.press("Escape")
  await expect(center(page)).toBeVisible()
  await page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Games" })
    .click()
  await expect(center(page)).toHaveCount(0)
})

test("copy a link in the click that creates it, once the server has the clip", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  await selectUpload(page, "shot.png", "Link please")
  await page.evaluate(() => navigator.clipboard.writeText("before"))
  const clipboard = () => page.evaluate(() => navigator.clipboard.readText())
  let accept = () => {}
  const held = new Promise<void>((resolve) => (accept = resolve))
  await page.route(CREATE, async (route) => {
    await held
    await route.continue()
  })
  const id = nextClipId(page)
  await choose(page, "Create Link")
  await center(page).click()
  await expect(row(page, "Link please")).toContainText("Reserving slot…")
  expect(await clipboard()).toBe("before")
  accept()
  await expect(toast(page, "Link copied")).toBeVisible()
  expect(await clipboard()).toMatch(new RegExp(`/clips/${await id}$`))
})

test("an upload the server failed starts over under a new link", async ({
  page,
}) => {
  await selectUpload(page, "shot.png", "Second attempt")
  // What a quota lowered during the transfer does: the finalize is refused,
  // and the clip row fails for good.
  const finalize = "**/api/v1/clips/*/finalize"
  await page.route(finalize, async (route) => {
    const failed = await page.request.post(
      route
        .request()
        .url()
        .replace(/finalize$/, "fail"),
    )
    expect(failed.status()).toBe(204)
    await refuse(413, "storage_quota_exceeded", "Storage quota exceeded")(route)
  })
  const first = nextClipId(page)
  await choose(page, "Create Link")
  await center(page).click()
  await expect(row(page, "Second attempt")).toContainText(
    "Storage quota exceeded",
  )
  await expect(row(page, "Second attempt")).toHaveCount(1)

  await page.unroute(finalize)
  const second = nextClipId(page)
  await action(page, "Second attempt", "Retry").click()
  expect(await second).not.toBe(await first)
  const changed = toast(page, "The clip link changed")
  await expect(changed).toBeVisible()
  await expect(changed.getByRole("button", { name: "Copy link" })).toBeVisible()
  await expect(row(page, "Second attempt")).toContainText("Unlisted")
  await expect(row(page, "Second attempt")).toHaveCount(1)
  // The failed clip the upload replaced is gone.
  await expect
    .poll(async () =>
      (await page.request.get(`/api/v1/clips/${await first}`)).status(),
    )
    .toBe(404)
  expect((await readClip(page, await second)).status).toBe("ready")
})

test("an interrupted transfer resumes under the same id", async ({ page }) => {
  await selectUpload(page, "shot.png", "Picked up again")
  const complete = "**/api/v1/clips/*/upload/complete"
  await page.route(complete, refuse(403, "forbidden", "Forbidden"))
  const first = nextClipId(page)
  await choose(page, "Save as draft")
  await center(page).click()
  await expect(row(page, "Picked up again")).toContainText("Failed")
  await page.unroute(complete)
  const second = nextClipId(page)
  await action(page, "Picked up again", "Retry").click()
  expect(await second).toBe(await first)
  await expect(row(page, "Picked up again")).toContainText("Private")
})

test("an upload is done once its clip is saved, even if the answer got lost", async ({
  page,
}) => {
  await page.route("**/api/v1/clips/*/finalize", async (route) => {
    const headers = await route.request().allHeaders()
    const response = await route.fetch({
      headers: { ...headers, "sec-fetch-site": "same-origin" },
    })
    expect(response.status()).toBe(200)
    await route.abort()
  })
  await selectUpload(page, "shot.png", "Lost answer")
  const lost = page.waitForEvent("requestfailed", (request) =>
    request.url().endsWith("/finalize"),
  )
  await choose(page, "Save as draft")
  await lost
  await center(page).click()
  await expect(row(page, "Lost answer")).toContainText("Private")
  await expect(toast(page, 'Couldn\'t upload "Lost answer"')).toHaveCount(0)
  // No failed upload is left behind the finished clip.
  await action(page, "Lost answer", "Remove from queue").click()
  await expect(row(page, "Lost answer")).toHaveCount(0)
})

test("leaving asks first while an edited screenshot is exported", async ({
  page,
}) => {
  await page.addInitScript(() => {
    const toBlob = HTMLCanvasElement.prototype.toBlob
    HTMLCanvasElement.prototype.toBlob = function (...args) {
      window.addEventListener("export", () => toBlob.apply(this, args), {
        once: true,
      })
    }
  })
  await selectUpload(page, "shot.png", "Mirrored")
  await page.getByRole("button", { name: "Flip horizontal" }).click()
  await choose(page, "Save as draft")
  const question = page.waitForEvent("dialog")
  await page.close({ runBeforeUnload: true })
  const dialog = await question
  expect(dialog.type()).toBe("beforeunload")
  await dialog.dismiss()
  const id = nextClipId(page)
  await page.evaluate(() => window.dispatchEvent(new Event("export")))
  await readClip(page, await id)
})

test("a draft-only account saves drafts and gets no other action", async ({
  page,
}) => {
  await mockPermissions(page, ["clips:upload_draft"])
  await mockQueue(page, [
    queueClip({ id: "public-clip", privacy: "public" }),
    queueClip({ id: "private-clip", privacy: "private" }),
    queueClip({ id: "failed-clip", privacy: "private", status: "failed" }),
  ])
  await page.goto("/")
  await pickFile(page, "shot.png")
  await expect(page.getByRole("textbox", { name: "Title" })).toBeVisible()
  await expect(
    page.getByRole("button", { name: "Post", exact: true }),
  ).toHaveCount(0)
  await expect(page.getByRole("radio")).toHaveCount(0)
  await page.getByRole("textbox", { name: "Title" }).fill("Only a draft")
  const id = nextClipId(page)
  await page.getByRole("button", { name: "Save as draft" }).click()
  const draft = await id
  await expect
    .poll(async () => (await readClip(page, draft)).status)
    .toBe("ready")
  expect((await readClip(page, draft)).privacy).toBe("private")

  await center(page).click()
  // Anybody can open a public clip. Its owner needs a grant for the rest.
  await expect(row(page, "public-clip").getByRole("button")).toHaveCount(2)
  await expect(action(page, "public-clip", "Open")).toBeVisible()
  await expect(action(page, "public-clip", "Copy link")).toBeVisible()
  await expect(row(page, "private-clip").getByRole("button")).toHaveCount(0)
  await expect(row(page, "failed-clip").getByRole("button")).toHaveCount(0)
})

test("a failure nobody can act on leaves a phone's screen once it was seen", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await mockPermissions(page, ["clips:read", "clips:upload_draft"])
  await mockQueue(page, [queueClip({ id: "clutch", status: "processing" })])
  await page.goto("/")
  await expect(center(page)).toBeVisible()
  await page.unroute(EVENTS)
  await mockQueue(page, [queueClip({ id: "clutch", status: "failed" })])
  await expect(center(page)).toHaveAccessibleName("Upload center: 1 failed")
  await center(page).click()
  await expect(row(page, "clutch")).toContainText("Failed")
  await page.keyboard.press("Escape")
  await page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Games" })
    .click()
  await expect(center(page)).toHaveCount(0)

  // It may have failed while the app was closed, so a new visit shows it.
  await page.reload()
  await expect(center(page)).toHaveAccessibleName("Upload center: 1 failed")
})

test("the queue joins the Upload button only while there is something to follow", async ({
  page,
}) => {
  const clip = { id: "ace", title: "Ace on Ascent" }
  const upload = page.getByRole("button", { name: "Upload", exact: true })
  // Clips that were done before the visit are the library's business.
  await mockQueue(page, [queueClip(clip)])
  await page.goto("/")
  await expect(upload).toBeVisible()
  await expect(center(page)).toHaveCount(0)

  await page.unroute(EVENTS)
  await mockQueue(page, [
    queueClip({
      ...clip,
      status: "processing",
      encodeActive: true,
      encodeStage: "encoding",
      encodeProgress: 64,
    }),
    queueClip({ id: "clutch", status: "processing", encodeActive: true }),
  ])
  await expect(center(page)).toContainText("Ace on Ascent")
  await expect(center(page)).toContainText("64%")
  await expect(center(page)).toContainText("+1")

  // Opening it lists the clips and leaves focus on the button.
  await center(page).click()
  await expect(row(page, "Ace on Ascent")).toBeVisible()
  await expect(row(page, "clutch")).toBeVisible()
  await expect(center(page)).toBeFocused()
  await expect(upload).toBeInViewport({ ratio: 1 })
  await page.getByRole("banner").click({ position: { x: 2, y: 2 } })
  await expect(row(page, "Ace on Ascent")).toHaveCount(0)

  await page.unroute(EVENTS)
  await mockQueue(page, [queueClip(clip), queueClip({ id: "clutch" })])
  await expect(center(page)).toHaveAccessibleName(
    "Upload center: No active jobs",
  )
  await center(page).click()
  await page.keyboard.press("Escape")
  await expect(center(page)).toHaveAttribute("aria-expanded", "false")
  await page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Games" })
    .click()
  await expect(center(page)).toHaveCount(0)
  await expect(upload).toBeVisible()
})

test("a background re-encode refreshes its clip and leaves the page alone", async ({
  page,
}) => {
  const queued = await createClip(page, "First in line", { video: true })
  const dismissed = await createClip(page, "Second in line", { video: true })
  try {
    // An older clip isn't in the queue until its turn comes, and leaves it
    // once it is done.
    const dismissal = `/api/v1/clips/${dismissed.id}/queue-dismissal`
    expect((await page.request.post(dismissal)).status()).toBe(204)
    const stream = page.waitForResponse(EVENTS)
    await page.goto("/")
    await stream
    const card = page.getByRole("link", { name: "First in line" }).first()
    await expect(card).toBeVisible()
    await expect(
      page.getByRole("link", { name: "Second in line" }).first(),
    ).toBeVisible()

    const reads: string[] = []
    page.on("request", (request) => {
      const { pathname } = new URL(request.url())
      // The account's theme may still be loading.
      if (
        request.resourceType() === "fetch" &&
        !pathname.startsWith("/api/v1/me/")
      )
        reads.push(pathname)
    })
    // A list dims while it is read again.
    await page.evaluate(() => {
      new MutationObserver(() => {
        if (document.querySelector("main [aria-busy=true]"))
          document.documentElement.dataset.dimmed = "true"
      }).observe(document.body, { attributes: true, subtree: true })
    })

    const expected: string[] = []
    for (const { id, title } of [queued, dismissed]) {
      const encode = await page.request.post(`/api/v1/clips/${id}/re-encode`)
      expect(encode.status()).toBe(200)
      await expect(center(page)).toContainText(title)
      expected.push(`/api/v1/clips/${id}`)
      await expect.poll(() => reads).toEqual(expected)
    }
    await expect(page.locator("html")).not.toHaveAttribute("data-dimmed")

    // The card previews the new file, not the one the encode replaced.
    const { renditions } = await readClip(page, queued.id)
    const version = renditions.at(-1)?.version
    expect(version).not.toBe(queued.renditions.at(-1)?.version)
    const preview = page.waitForRequest((request) =>
      request.url().includes(`/renditions/144p5?v=${version}`),
    )
    await card.hover()
    await preview
  } finally {
    await deleteClipQuietly(page, queued.id)
    await deleteClipQuietly(page, dismissed.id)
  }
})

test("finished clips say who can see them, and a refused removal undoes itself", async ({
  page,
}) => {
  const finished = [
    queueClip({ id: "for-everyone", privacy: "public" }),
    queueClip({ id: "by-link", privacy: "unlisted" }),
  ]
  const last = { id: "just-me", privacy: "private" } as const
  await mockQueue(page, [
    queueClip({ ...last, status: "processing" }),
    ...finished,
  ])
  await page.goto("/")
  await center(page).click()
  await page.unroute(EVENTS)
  await mockQueue(page, [...finished, queueClip(last)])
  await expect(row(page, "for-everyone")).toContainText("Public")
  await expect(row(page, "by-link")).toContainText("Unlisted")
  await expect(row(page, "just-me")).toContainText("Private")
  await expect(action(page, "by-link", "Copy link")).toBeVisible()
  await expect(action(page, "just-me", "Open")).toBeVisible()
  await expect(action(page, "just-me", "Copy link")).toHaveCount(0)

  let answer = () => {}
  const held = new Promise<void>((resolve) => (answer = resolve))
  await page.route("**/api/v1/clips/*/queue-dismissal", async (route) => {
    await held
    await refuse(500, "internal", "Internal Server Error")(route)
  })
  await action(page, "by-link", "Remove from queue").click()
  await expect(row(page, "by-link")).toHaveCount(0)
  answer()
  await expect(toast(page, "Internal Server Error")).toBeVisible()
  await expect(row(page, "by-link")).toBeVisible()
})

test("an editor removed by a server update keeps the page and offers a reload", async ({
  page,
}) => {
  await page.route(/library-editor-page[^/]*\.js/, (route) =>
    route.fulfill({ status: 404 }),
  )
  await page.goto("/library")
  const card = page.getByRole("button", { name: "Edit Victory screen" })
  // The page is read again to look for a newer build.
  await page.route("**/library", async (route) => {
    const response = await route.fetch()
    const html = await response.text()
    await route.fulfill({
      response,
      body: html.replace(/\/assets\/index-[^"]+\.js/, "/assets/index-new.js"),
    })
  })
  const updated = toast(page, "Funkbild was updated")
  await pickFile(page, "shot.png")
  await expect(updated.getByRole("button", { name: "Reload" })).toBeVisible()
  await expect(card).toBeVisible()
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeEnabled()
})
