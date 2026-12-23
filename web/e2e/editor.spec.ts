import { copyFile, readFile, appendFile, truncate } from "node:fs/promises"

import { expect, test, type Page, type Request } from "@playwright/test"

import type { GameRef } from "../src/api/schema.gen"
import { fixturePath, mockPermissions, signIn } from "./helpers"

// These run before funkbild.spec.ts on the same library, so every test puts
// back what it changes on a seeded clip and deletes what it uploads.

test.beforeEach(({ page }) => signIn(page))

const unavailable = {
  status: 503,
  json: { error: { code: "internal", message: "Try later" } },
}

const isClipPath = (url: URL) => /^\/api\/v1\/clips\/[^/]+$/.test(url.pathname)
const isBatch = (action: "update" | "delete") => (url: URL) =>
  url.pathname === `/api/v1/clips/batch-${action}`

async function pickUpload(
  page: Page,
  file: string | { name: string; mimeType: string; buffer: Buffer },
) {
  await page.goto("/library")
  const chooser = page.waitForEvent("filechooser")
  await page.getByRole("button", { name: "Upload", exact: true }).click()
  await (await chooser).setFiles(file)
  await expect(page.getByRole("textbox", { name: "Title" })).toBeVisible()
}

async function openEditor(page: Page, title: string) {
  await page.goto("/library")
  await page.getByRole("button", { name: `Edit ${title}`, exact: true }).click()
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(title)
  return page.url().split("/").at(-1) ?? ""
}

/** Calls the API past the page and its routes, like another tab would. */
async function sendElsewhere(
  page: Page,
  method: string,
  path: string,
  data?: Partial<Record<string, string | null>>,
) {
  const { origin } = new URL(page.url())
  const response = await page.request.fetch(`${origin}/api/v1${path}`, {
    method,
    data,
  })
  expect(response.ok()).toBe(true)
  return response
}

const clipCard = (page: Page, title: string) =>
  page.getByRole("button", { name: `Edit ${title}`, exact: true })

async function removeUpload(page: Page, title: string) {
  const response = await sendElsewhere(
    page,
    "GET",
    "/users/alice/clips?media=all&limit=50",
  )
  const { items }: { items: { id: string; title: string }[] } =
    await response.json()
  const clip = items.find((item) => item.title === title)
  if (!clip) throw new Error(`No clip titled ${title}`)
  await sendElsewhere(page, "DELETE", `/clips/${clip.id}`)
}

/** Records the metadata saves, and fails the first `failures` of them. */
async function recordSaves(page: Page, failures = 0) {
  const bodies: unknown[] = []
  await page.route(isClipPath, async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback()
    bodies.push(route.request().postDataJSON())
    return bodies.length <= failures
      ? route.fulfill(unavailable)
      : route.fallback()
  })
  return bodies
}

const option = (page: Page, name: string) =>
  page.getByRole("menuitem", { name, exact: true })
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true })
const visibility = (page: Page, name: "Public" | "Unlisted" | "Private") =>
  page.getByRole("radio", { name, exact: true })

test("move and reset the desktop trim window", async ({ page }) => {
  await page.setViewportSize({ width: 2100, height: 1040 })
  await pickUpload(page, fixturePath("video.mp4"))
  const slider = (name: string) => page.getByRole("slider", { name })
  const move = slider("Move trim window")
  await expect(
    page.locator('img[src^="data:image/jpeg"]').first(),
  ).toBeVisible()
  await slider("Trim start").press("PageUp")
  await move.press("ArrowLeft")
  await expect(move).toHaveAttribute("aria-valuetext", /^0:00\.9 - /)
  await expect(move).toBeFocused()
  await expect(move).toHaveCSS("outline-style", "solid")
  const box = await move.boundingBox()
  if (!box) throw new Error("Missing trim window")
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  await page.mouse.down()
  await page.mouse.move(box.x, box.y + box.height / 2)
  await page.mouse.up()
  await expect(move).toHaveAttribute("aria-valuetext", /^0:00\.0 - 0:02\./)
  await button(page, "Reset trim").click()
  await expect(button(page, "Reset trim")).toBeHidden()
})

test("use the whole trim bar for frames when the library waveform fails", async ({
  page,
}) => {
  await pickUpload(page, fixturePath("video.mp4"))
  const title = "Frames without waveform"
  await page.getByRole("textbox", { name: "Title" }).fill(title)
  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  await page.route("**/media/waveform?*", (route) => route.fulfill(unavailable))
  await clipCard(page, title).click()
  await expect(button(page, "Use frame as poster")).toBeVisible({
    timeout: 30000,
  })
  const frame = page.locator('img[src^="data:image/jpeg"]').first()
  await expect(frame).toHaveCSS("height", "80px")
  await expect(page.getByText("Unavailable", { exact: true })).toBeHidden()
  await removeUpload(page, title)
})

test("preview a large upload with audio peaks, volume and mute", async ({
  page,
}, testInfo) => {
  // A sparse MP4 free box takes the file past the whole-file decode limit.
  const path = testInfo.outputPath("large.mp4")
  await copyFile(fixturePath("video.mp4"), path)
  const padding = Buffer.alloc(8)
  padding.write("free", 4)
  await appendFile(path, padding)
  await truncate(path, 513 * 1024 * 1024)
  await pickUpload(page, path)
  const video = page.locator("video:visible").first()
  await page.getByRole("slider", { name: "Volume" }).press("ArrowDown")
  await expect(video).toHaveJSProperty("volume", 0.9)
  await button(page, "Mute").click()
  await expect(video).toHaveJSProperty("muted", true)
  await button(page, "Unmute").click()
  await expect(video).toHaveJSProperty("muted", false)
  await expect
    .poll(() =>
      page.locator("canvas").evaluateAll((canvases) =>
        canvases.some((canvas) => {
          if (!(canvas instanceof HTMLCanvasElement)) return false
          const pixels = canvas
            .getContext("2d")
            ?.getImageData(0, Math.floor(canvas.height / 4), canvas.width, 1)
          return pixels?.data.some((value) => value > 0)
        }),
      ),
    )
    .toBe(true)
})

test("repeat a failed Create Link without ever posting the clip", async ({
  page,
  context,
}) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  const clipId = await openEditor(page, "Practice 2")
  const saves = await recordSaves(page, 1)
  await button(page, "More clip options").click()
  await option(page, "Create Link").click()
  await button(page, "Try again").click()
  await expect(button(page, "Link created")).toBeVisible()
  expect(saves).toEqual([{ privacy: "unlisted" }, { privacy: "unlisted" }])
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(
    clipId,
  )

  await button(page, "More clip options").click()
  await option(page, "Disable Link").click()
  await expect(button(page, "Clip link disabled")).toBeVisible()
})

test("retry only the copy once the link exists", async ({ page }) => {
  await page.addInitScript(() => {
    const copies: string[] = []
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (text: string) => {
          copies.push(text)
          if (copies.length === 1) throw new Error("Not allowed")
          document.title = text
        },
      },
    })
  })
  const clipId = await openEditor(page, "Practice 3")
  const saves = await recordSaves(page)
  await button(page, "More clip options").click()
  await option(page, "Create Link").click()
  await expect(
    page.getByText("Link created, but couldn't copy it"),
  ).toBeVisible()
  await button(page, "Try again").click()
  await expect(page).toHaveTitle(new RegExp(clipId))
  expect(saves).toEqual([{ privacy: "unlisted" }])

  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, { privacy: "private" })
})

test("drop a failed action once another one succeeds", async ({ page }) => {
  const clipId = await openEditor(page, "Practice 4")
  const saves = await recordSaves(page, 1)
  const failure = page.getByText("Try later", { exact: true })
  await button(page, "More clip options").click()
  await option(page, "Create Link").click()
  await expect(button(page, "Try again")).toBeVisible()
  // The button repeats the failed action, so posting is in the menu.
  await button(page, "More clip options").click()
  await expect(option(page, "Post")).toBeVisible()
  await page.keyboard.press("Escape")
  await page.getByPlaceholder("Add a description…").fill("Warm-up")
  await button(page, "Save").click()
  await expect(button(page, "Post")).toBeVisible()
  await expect(button(page, "Try again")).toHaveCount(0)
  await expect(failure).toHaveCount(0)
  expect(saves).toEqual([{ privacy: "unlisted" }, { description: "Warm-up" }])

  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, { description: null })
})

test("offer a failed save again only while its edits are unchanged", async ({
  page,
}) => {
  await openEditor(page, "Practice 5")
  const saves = await recordSaves(page, 2)
  const description = page.getByPlaceholder("Add a description…")
  await description.fill("First")
  await button(page, "Save").click()
  await button(page, "Try again").click()
  await expect.poll(() => saves.length).toBe(2)
  await expect(button(page, "Try again")).toBeVisible()
  await description.fill("Second")
  await expect(button(page, "Save")).toBeVisible()
  await expect(button(page, "Try again")).toHaveCount(0)
  expect(saves).toEqual([{ description: "First" }, { description: "First" }])
})

/** Picks every clip of the library and returns how many there are. */
async function selectWholeLibrary(page: Page) {
  await page.goto("/library")
  const oldest = clipCard(page, "Opening round")
  await expect(async () => {
    await page
      .getByRole("button", { name: /^Edit / })
      .last()
      .hover()
    await expect(oldest).toBeVisible({ timeout: 500 })
  }).toPass()
  await button(page, "Select").click()
  await page
    .getByRole("toolbar", { name: "Selected clips" })
    .getByRole("button", { name: "Select all" })
    .click()
  return page.getByRole("checkbox", { name: /^Select / }).count()
}

const batchIds = (request: Request): string[] => request.postDataJSON().clipIds

test("keep unresolved clips selected when a later batch fails ambiguously", async ({
  page,
}) => {
  const total = await selectWholeLibrary(page)
  expect(total).toBeGreaterThan(101)
  const toolbar = page.getByRole("toolbar", { name: "Selected clips" })
  await expect(toolbar).toContainText(`${total} selected`)

  const batches: string[][] = []
  await page.route(isBatch("update"), (route) => {
    const clipIds = batchIds(route.request())
    batches.push(clipIds)
    return batches.length === 2
      ? route.fulfill(unavailable)
      : route.fulfill({ json: { updatedIds: clipIds, failed: [] } })
  })
  await toolbar.getByRole("button", { name: "Visibility" }).click()
  await option(page, "Public").click()

  const left = total - 100
  const notice = page.locator(".funkbild-toast").filter({
    hasText:
      left === 1
        ? "Couldn't confirm the result for 1 clip"
        : `Couldn't confirm the result for ${left} clips`,
  })
  await expect(notice).toBeVisible()
  await expect(notice).toContainText("100 clips set to Public")
  await expect(toolbar).toContainText(`${left} selected`)
  await expect(
    page.getByRole("checkbox", { name: "Select Practice 100", exact: true }),
  ).toBeChecked()

  await toolbar.getByRole("button", { name: "Visibility" }).click()
  await option(page, "Public").click()
  await expect(toolbar).toBeHidden()
  expect(batches.map((batch) => batch.length)).toEqual([100, left, left])
  expect(batches[2]).toEqual(batches[1])
})

test("keep unresolved clips selected after a lost delete response", async ({
  page,
}) => {
  const total = await selectWholeLibrary(page)
  const toolbar = page.getByRole("toolbar", { name: "Selected clips" })
  const batches: string[][] = []
  await page.route(isBatch("delete"), (route) => {
    const clipIds = batchIds(route.request())
    batches.push(clipIds)
    return batches.length === 1
      ? route.fulfill({ json: { deletedIds: clipIds, failed: [] } })
      : route.abort()
  })
  await toolbar.getByRole("button", { name: "Delete" }).click()
  await button(page, "Delete clips").click()

  const left = total - 100
  const notice = page.locator(".funkbild-toast").filter({
    hasText:
      left === 1
        ? "Couldn't confirm the result for 1 clip"
        : `Couldn't confirm the result for ${left} clips`,
  })
  await expect(notice).toBeVisible()
  await expect(notice).toContainText("100 clips deleted")
  await expect(toolbar).toContainText(`${left} selected`)
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  await expect(page.getByRole("checkbox", { name: /^Select / })).toHaveCount(
    left,
  )
})

test("keep unsaved metadata while a phone trim processes and hide trim without write permission", async ({
  page,
}) => {
  await pickUpload(page, fixturePath("video.mp4"))
  const title = page.getByRole("textbox", { name: "Title" })
  await title.fill("Ranked draft")
  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  await page.setViewportSize({ width: 360, height: 740 })
  await clipCard(page, "Ranked draft").click()
  await expect(button(page, "Trim clip")).toBeVisible({ timeout: 30_000 })
  const clipId = page.url().split("/").at(-1) ?? ""

  // An owner who only has clips:read cannot edit or trim.
  await mockPermissions(page, ["clips:read"])
  await page.reload()
  await expect(title).toBeDisabled()
  await expect(button(page, "Trim clip")).toHaveCount(0)
  await page.unroute("**/api/v1/auth/session")
  await page.reload()
  await expect(button(page, "Trim clip")).toBeVisible()

  const library = page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Library" })
  await title.fill("Ranked final")
  await button(page, "Trim clip").click()
  const end = page.getByRole("slider", { name: "Trim end" })
  for (let i = 0; i < 10; i++) await end.press("ArrowLeft")
  // An edit from elsewhere reaches the fields nobody touched here.
  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, {
    title: "Renamed elsewhere",
    description: "From another tab",
  })
  // A read of the clip and one of the library fail on the way.
  const failOnce = (path: (url: URL) => boolean) => {
    let failed = false
    return page.route(path, (route) => {
      if (failed || route.request().method() !== "GET") return route.fallback()
      failed = true
      return route.fulfill(unavailable)
    })
  }
  await failOnce(isClipPath)
  await failOnce((url) => url.pathname === "/api/v1/users/alice/clips")
  await button(page, "Save trim").click()

  await expect(button(page, "Trim clip")).toBeVisible({ timeout: 20_000 })
  await expect(page.getByPlaceholder("Add a description…")).toHaveValue(
    "From another tab",
  )
  await expect(title).toHaveValue("Ranked final")
  await library.click()
  await button(page, "Keep editing").click()
  await button(page, "Save").click()
  await expect(button(page, "Post")).toBeVisible()
  // The saved field follows the server again, so nothing reads as unsaved.
  await library.click()
  await expect(page).toHaveURL(/\/library$/)
  await removeUpload(page, "Ranked final")
})

test("cut a long file name to a title that can be posted", async ({ page }) => {
  const name = `Ranked match ${"x".repeat(120)}`
  const cut = name.slice(0, 100)
  await pickUpload(page, {
    name: `${name}.png`,
    mimeType: "image/png",
    buffer: await readFile(fixturePath("shot.png")),
  })
  const title = page.getByRole("textbox", { name: "Title" })
  await expect(title).toHaveValue(cut)

  await title.fill(name)
  await expect(title).toHaveAttribute("aria-invalid", "true")
  await expect(
    page.getByText("Title can be at most 100 characters"),
  ).toBeVisible()
  await expect(button(page, "Post")).toBeDisabled()
  await page.getByPlaceholder("Add a description…").fill("y".repeat(2001))
  await title.fill(cut)
  await expect(
    page.getByText("Description can be at most 2000 characters"),
  ).toBeVisible()
  await expect(button(page, "Post")).toBeDisabled()
  await page.getByPlaceholder("Add a description…").fill("")

  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  await expect(clipCard(page, cut)).toBeVisible()
  await removeUpload(page, cut)
})

test("a list read before an edit shows it after going back", async ({
  page,
}) => {
  await page.goto("/library")
  await clipCard(page, "Practice 5").click()
  const title = page.getByRole("textbox", { name: "Title" })
  await expect(title).toHaveValue("Practice 5")
  const clipId = page.url().split("/").at(-1) ?? ""
  await title.fill("Practice five")
  await button(page, "Save").click()
  await expect(button(page, "Post")).toBeVisible()
  // The library was read before the edit and isn't read again.
  await page.goBack()
  await expect(clipCard(page, "Practice five")).toBeVisible()
  await expect(clipCard(page, "Practice 5")).toHaveCount(0)

  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, {
    title: "Practice 5",
  })
})

test("a detected game is only the clip's once it is used", async ({ page }) => {
  const clipId = await openEditor(page, "Practice 6")
  const clip = await sendElsewhere(page, "GET", `/clips/${clipId}`)
  const { gameRef }: { gameRef: GameRef } = await clip.json()
  await page.route("**/api/v1/instance", async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    json.gameIdentificationEnabled = true
    await route.fulfill({ response, json })
  })
  const suggest = (game: GameRef, confidence: number) => ({
    name: game.name,
    slug: game.slug,
    confidence,
    steamAppId: null,
    game,
    catalogMatch: null,
  })
  const other = { ...gameRef, id: "other", slug: "other", name: "Snowfall" }
  await page.route("**/api/v1/games/identify", (route) =>
    route.fulfill({
      json: {
        modelName: "test",
        isOutOfDistribution: false,
        items: [suggest(gameRef, 0.91), suggest(other, 0.06)],
      },
    }),
  )
  const uploads = recordUploads(page)
  const suggested = button(page, "Suggested game: Avalanche, 91% match")
  const save = async (title: string) => {
    await page.getByRole("textbox", { name: "Title" }).fill(title)
    await visibility(page, "Private").check()
    await button(page, "Save as draft").click()
    await expect(clipCard(page, title)).toBeVisible()
    await removeUpload(page, title)
  }

  await pickUpload(page, fixturePath("shot.png"))
  await expect(suggested).toBeVisible()
  await save("Only suggested")

  await pickUpload(page, fixturePath("shot.png"))
  // The other matches are in the list, before anything is typed.
  await suggested.click()
  await expect(page.getByRole("option")).toHaveText([/Avalanche/, /Snowfall/])
  await page.keyboard.press("Escape")
  await page.getByRole("textbox", { name: "Title" }).click()
  await button(page, "Use Avalanche").press("Enter")
  await expect(button(page, "Avalanche")).toBeFocused()
  await save("Suggestion used")

  expect(uploads).toMatchObject([{ gameId: null }, { gameId: gameRef.id }])
})

test("picking a game leaves the focus on it", async ({ page }) => {
  const clipId = await openEditor(page, "Practice 6")
  const clip = await sendElsewhere(page, "GET", `/clips/${clipId}`)
  const { gameId }: { gameId: string } = await clip.json()
  await button(page, "Remove game").click()
  await button(page, "Add game").click()
  await page.getByRole("combobox", { name: "Game" }).fill("Avalanche")
  const choice = page.getByRole("option", { name: /^Avalanche/ }).first()
  await expect(choice).toBeVisible()
  await page.keyboard.press("ArrowDown")
  await page.keyboard.press("Enter")
  await expect(
    page.getByRole("button", { name: "Avalanche", exact: true }),
  ).toBeFocused()
  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, { gameId })
})

test("remove a clip's game, but keep it when only its name is cleared", async ({
  page,
}) => {
  const clipId = await openEditor(page, "Practice 6")
  const clip = await sendElsewhere(page, "GET", `/clips/${clipId}`)
  const { gameId }: { gameId: string } = await clip.json()
  const saves = await recordSaves(page)
  const game = page.getByRole("button", { name: "Avalanche", exact: true })
  const search = page.getByRole("combobox", { name: "Game" })
  for (const leave of ["Tab", "Escape"]) {
    await game.click()
    await search.fill("")
    await search.press(leave)
    if (leave === "Escape")
      await page.getByRole("textbox", { name: "Title" }).click()
    await expect(game).toBeVisible()
    await expect(button(page, "Post")).toBeVisible()
  }

  const remove = button(page, "Remove game")
  await remove.focus()
  await remove.press("Enter")
  await expect(button(page, "Add game")).toBeFocused()
  await expect(remove).toHaveCount(0)
  await button(page, "Save").click()
  await expect(button(page, "Post")).toBeVisible()
  expect(saves).toEqual([{ gameId: null }])
  await page.reload()
  await expect(button(page, "Add game")).toBeVisible()

  await sendElsewhere(page, "PATCH", `/clips/${clipId}`, { gameId })
})

/** Noise: small as a JPEG, several times that once exported as a PNG. */
async function noiseJpeg(page: Page) {
  const bytes = await page.evaluate(async () => {
    const canvas = document.createElement("canvas")
    canvas.width = 96
    canvas.height = 64
    const image = new ImageData(96, 64)
    let seed = 1
    for (let i = 0; i < image.data.length; i++) {
      seed = (seed * 16807) % 2147483647
      image.data[i] = i % 4 === 3 ? 255 : seed % 256
    }
    canvas.getContext("2d")?.putImageData(image, 0, 0)
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/jpeg"),
    )
    return blob ? Array.from(new Uint8Array(await blob.arrayBuffer())) : []
  })
  return Buffer.from(bytes)
}

test("upload an unedited screenshot as the file that was picked", async ({
  page,
}) => {
  await page.goto("/library")
  const buffer = await noiseJpeg(page)
  await pickUpload(page, {
    name: "Untouched.jpg",
    mimeType: "image/jpeg",
    buffer,
  })
  // An edit that is taken back leaves nothing to export.
  await button(page, "Flip horizontal").click()
  await button(page, "Flip horizontal").click()
  const create = page.waitForRequest(
    (request) =>
      request.method() === "POST" && request.url().endsWith("/api/v1/clips"),
  )
  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  expect((await create).postDataJSON()).toMatchObject({
    contentType: "image/jpeg",
    sizeBytes: buffer.length,
  })
  await expect(clipCard(page, "Untouched")).toBeVisible()
  await removeUpload(page, "Untouched")
})

/** An animated WebP with a single, partly transparent frame. */
async function animatedWebp(page: Page) {
  const bytes = await page.evaluate(async () => {
    const canvas = document.createElement("canvas")
    canvas.width = 96
    canvas.height = 64
    canvas.getContext("2d")?.fillRect(8, 8, 40, 40)
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/webp", 0.8),
    )
    return blob ? Array.from(new Uint8Array(await blob.arrayBuffer())) : []
  })
  const still = Buffer.from(bytes)
  const chunk = (name: string, data: Buffer) => {
    const head = Buffer.alloc(8)
    head.write(name, "latin1")
    head.writeUInt32LE(data.length, 4)
    return Buffer.concat([head, data, Buffer.alloc(data.length % 2)])
  }
  const size = Buffer.from([95, 0, 0, 63, 0, 0])
  // A frame holds the picture alone, without the header and colour profile.
  const picture: Buffer[] = []
  for (let at = 12; at < still.length;) {
    const length = still.readUInt32LE(at + 4)
    const end = at + 8 + length + (length % 2)
    if (/^(ALPH|VP8 |VP8L)$/.test(still.toString("latin1", at, at + 4)))
      picture.push(still.subarray(at, end))
    at = end
  }
  const frame = Buffer.concat([
    Buffer.alloc(6),
    size,
    Buffer.from([100, 0, 0, 0]),
    ...picture,
  ])
  const body = Buffer.concat([
    Buffer.from("WEBP"),
    chunk("VP8X", Buffer.concat([Buffer.from([0x12, 0, 0, 0]), size])),
    chunk("ANIM", Buffer.alloc(6)),
    chunk("ANMF", frame),
  ])
  return chunk("RIFF", body)
}

test("upload an image the server would refuse as a PNG of it", async ({
  page,
}) => {
  await page.goto("/library")
  const jpeg = await noiseJpeg(page)
  const uploads = recordUploads(page)
  const files = [
    { name: "Mislabelled.png", mimeType: "image/png", buffer: jpeg },
    {
      name: "Animated.webp",
      mimeType: "image/webp",
      buffer: await animatedWebp(page),
    },
  ]
  for (const [index, file] of files.entries()) {
    await pickUpload(page, file)
    await visibility(page, "Private").check()
    await button(page, "Save as draft").click()
    const title = file.name.split(".")[0] ?? ""
    await expect(clipCard(page, title)).toBeVisible({ timeout: 20_000 })
    expect(uploads[index]).toMatchObject({ contentType: "image/png" })
    expect(uploads[index]).not.toMatchObject({ sizeBytes: file.buffer.length })
    await removeUpload(page, title)
  }
})

/** The bodies of the uploads the page creates from here on. */
function recordUploads(page: Page) {
  const bodies: unknown[] = []
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/api/v1/clips"))
      bodies.push(request.postDataJSON())
  })
  return bodies
}

test("keep the editor open when an edited screenshot is too large", async ({
  page,
}) => {
  await page.goto("/library")
  const buffer = await noiseJpeg(page)
  await page.route("**/api/v1/instance", async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    json.uploadLimits.screenshotMaxBytes = buffer.length + 1
    await route.fulfill({ response, json })
  })
  const uploads = recordUploads(page)
  await pickUpload(page, { name: "Noise.jpg", mimeType: "image/jpeg", buffer })
  await button(page, "Flip horizontal").click()
  await button(page, "Post").click()
  const failure = page.getByText(/^Screenshot exceeds /)
  await expect(failure).toBeVisible()
  await expect(button(page, "Try again")).toBeVisible()
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(
    "Noise",
  )
  // Changing the edit answers the error.
  await button(page, "Undo").click()
  await expect(failure).toHaveCount(0)
  await expect(button(page, "Post")).toBeEnabled()
  expect(uploads).toEqual([])
})

test("repeat a failed draft upload as a draft", async ({ page }) => {
  await page.addInitScript(() => {
    const toBlob = HTMLCanvasElement.prototype.toBlob
    let failed = false
    HTMLCanvasElement.prototype.toBlob = function (callback, type, quality) {
      if (failed || type !== "image/png")
        return toBlob.call(this, callback, type, quality)
      failed = true
      callback(null)
    }
  })
  const uploads = recordUploads(page)
  await pickUpload(page, fixturePath("shot.png"))
  await page.getByRole("textbox", { name: "Title" }).fill("Flipped draft")
  await button(page, "Flip horizontal").click()
  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  await expect(page.getByText("Could not export screenshot")).toBeVisible()
  await button(page, "Try again").click()
  await expect(clipCard(page, "Flipped draft")).toBeVisible()
  expect(uploads).toMatchObject([{ privacy: "private" }])
  await removeUpload(page, "Flipped draft")
})

test("retry the poster frame that failed, not the one on screen", async ({
  page,
}) => {
  await pickUpload(page, fixturePath("video.mp4"))
  await page.getByRole("textbox", { name: "Title" }).fill("Poster draft")
  await visibility(page, "Private").check()
  await button(page, "Save as draft").click()
  await clipCard(page, "Poster draft").click()
  const poster = button(page, "Use frame as poster")
  await expect(poster).toBeVisible({ timeout: 30_000 })
  const frames: unknown[] = []
  await page.route("**/api/v1/clips/*/poster", (route) => {
    frames.push(route.request().postDataJSON())
    return route.fulfill(unavailable)
  })
  await poster.click()
  await button(page, "Try again").click()
  await expect.poll(() => frames.length).toBe(2)
  expect(frames[1]).toEqual(frames[0])
  await expect(button(page, "Try again")).toBeVisible()

  const start = page.getByRole("slider", { name: "Trim start" })
  for (let i = 0; i < 5; i++) await start.press("ArrowRight")
  await poster.click()
  await expect.poll(() => frames.length).toBe(3)
  expect(frames[2]).not.toEqual(frames[0])
  await removeUpload(page, "Poster draft")
})
