import { createHash, randomBytes } from "node:crypto"
import { once } from "node:events"
import { readFileSync } from "node:fs"
import { createServer } from "node:http"
import { join } from "node:path"

import { expect, test as base, type Page } from "@playwright/test"

import type { DesktopSession } from "../src/api/schema.gen"
import type { RecordingStatus } from "../src/lib/desktop/recording"
import { installBridge } from "./desktop-bridge"

const test = base.extend<{ loopback: string; desktop: Page }>({
  loopback: async ({ baseURL }, use) => {
    const dir = process.env.ALLOY_E2E_INPUTS
    if (!dir || !baseURL)
      throw new Error("Run pnpm test:e2e at the repository root")
    const shot = readFileSync(join(dir, "shot.png"))
    const clip = readFileSync(join(dir, "video.mp4"))
    const listener = createServer((req, res) => {
      const url = new URL(req.url ?? "/", "http://127.0.0.1")
      if (url.pathname === "/callback") {
        res.end("Return to Alloy Desktop")
        return
      }
      // Require CORS for local content, even on image and video elements.
      // Same host, different ports: an accidental cookie would reach us.
      if (
        req.headers.cookie ||
        req.headers.origin !== new URL(baseURL).origin ||
        url.searchParams.get("token") !== "local-only"
      ) {
        res.writeHead(403).end()
        return
      }
      const video =
        !url.pathname.startsWith("/thumbnail/") &&
        !url.pathname.includes("still")
      const body = video ? clip : shot
      const start = Number(
        /^bytes=(\d+)-/.exec(req.headers.range ?? "")?.[1] ?? 0,
      )
      if (req.headers.range)
        res.setHeader(
          "Content-Range",
          "bytes " + start + "-" + (body.length - 1) + "/" + body.length,
        )
      res.writeHead(req.headers.range ? 206 : 200, {
        "Content-Type": video ? "video/mp4" : "image/png",
        "Access-Control-Allow-Origin": req.headers.origin,
        "Content-Length": body.length - start,
        "Accept-Ranges": "bytes",
      })
      res.end(body.subarray(start))
    })
    listener.listen(0, "127.0.0.1")
    await once(listener, "listening")
    try {
      const address = listener.address()
      if (!address || typeof address === "string")
        throw new Error("Missing port")
      await use("http://127.0.0.1:" + address.port)
    } finally {
      listener.close()
      listener.closeAllConnections()
    }
  },
  desktop: async ({ browser, page, request, baseURL, loopback }, use) => {
    if (!baseURL) throw new Error("Missing server")
    const instance = await request.get("/api/v1/instance")
    expect(await instance.json()).toMatchObject({
      product: "alloy",
      features: { desktopSignIn: true },
    })
    expect(
      await (await request.get("/api/v1/instance/auth")).json(),
    ).toMatchObject({ setupRequired: false })
    const { path, redirectUri, codeVerifier, state } = handoff(loopback)
    await signIn(page)
    await page.goto(path)
    await expect(page.getByText(/as alice\?/)).toBeVisible()
    await page.getByRole("button", { name: "Authorize desktop app" }).click()
    await page.waitForURL(redirectUri + "?**")
    const callback = new URL(page.url()).searchParams
    expect(callback.get("state")).toBe(state)
    expect(callback.get("locale")).toBe("en")
    const data = {
      code: callback.get("code"),
      codeVerifier,
      redirectUri,
      deviceName: "Test laptop",
    }
    const token = await request.post("/api/v1/auth/desktop/token", { data })
    expect(token.status()).toBe(200)
    expect(token.headers()["set-cookie"]).toBeUndefined()
    const credentials: DesktopSession = await token.json()
    expect(
      (await request.post("/api/v1/auth/desktop/token", { data })).status(),
    ).toBe(400)

    // A separate cookie store with only the native HttpOnly cookie.
    const native = await browser.newContext({ baseURL })
    const desktop = await native.newPage()
    try {
      await desktop.context().addCookies([
        {
          name: "alloy_session",
          value: credentials.sessionToken,
          url: baseURL,
          httpOnly: true,
        },
      ])
      await installBridge(desktop, loopback)
      await desktop.goto("/library")
      await expect(
        desktop.getByRole("link", { name: "Local captures" }),
      ).toBeVisible()

      await use(desktop)
    } finally {
      await desktop.request.delete("/api/v1/auth/session")
      await native.close()
    }
  },
})

async function signIn(page: Page) {
  const value = process.env.ALLOY_E2E_SESSION
  const url = process.env.ALLOY_E2E_URL
  if (!value || !url) throw new Error("Missing browser fixtures")
  await page.context().addCookies([
    { name: "alloy_session", value, httpOnly: true, url },
    { name: "alloy_is_authenticated", value: "true", url },
  ])
}

function handoff(loopback: string) {
  const redirectUri = loopback + "/callback"
  const state = randomBytes(32).toString("base64url")
  const codeVerifier = randomBytes(32).toString("base64url")
  const params = new URLSearchParams({
    redirect_uri: redirectUri,
    state,
    code_challenge_method: "S256",
    code_challenge: createHash("sha256")
      .update(codeVerifier)
      .digest("base64url"),
  })
  return {
    path: "/api/v1/auth/desktop/authorize?" + params,
    redirectUri,
    state,
    codeVerifier,
  }
}

test("desktop consent survives login and Cancel only sends the denial and state", async ({
  page,
  loopback,
}) => {
  const { path, redirectUri, state } = handoff(loopback)
  await page.goto(path)
  await expect(page).toHaveURL(/\/login\?redirect=/)
  await signIn(page)
  await page.reload()
  await expect(
    page.getByRole("heading", { name: "Connect Alloy Desktop" }),
  ).toBeVisible()
  await expect(page.getByText(/as alice\?/)).toBeVisible()
  await page.getByRole("button", { name: "Cancel" }).click()
  await expect(page).toHaveURL(
    redirectUri + "?error=access_denied&state=" + state,
  )
})

test("desktop signs in through a browser and the device can be revoked independently", async ({
  page,
  desktop,
}) => {
  await page.goto("/settings/account")
  const device = page.getByText("Alloy Desktop on Test laptop")
  await expect(device).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page.getByRole("button", { name: "Sign out", exact: true }).click()
  await expect(device).toHaveCount(0)
  await desktop.reload()
  await expect(
    desktop.getByRole("button", { name: "Choose a server" }),
  ).toBeVisible()
  await desktop.getByRole("button", { name: "Choose a server" }).click()
  await expect(desktop.locator("html")).toHaveAttribute(
    "data-connected",
    "true",
  )
  await expect(
    desktop.getByRole("link", { name: "Local captures" }),
  ).toHaveCount(0)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
})

test("the sidebar shows the live recording target and opens Capture settings", async ({
  desktop: page,
}) => {
  await page.setViewportSize({ width: 800, height: 600 })
  const sidebar = page.getByRole("complementary")
  const activity = sidebar.getByRole("button", { name: /^Recording settings/ })
  await expect(activity).toBeInViewport({ ratio: 1 })
  await expect(activity).toHaveText("Avalanche")
  await expect(activity).toHaveAccessibleName(/Recording · Avalanche/)
  const icon = activity.locator("img")
  await expect(icon).toHaveJSProperty("naturalWidth", 32)
  await expect(
    page.getByRole("button", { name: /^Recording settings/ }),
  ).toHaveCount(1)
  const update = (changes: Partial<RecordingStatus>) =>
    page.evaluate((detail) => {
      window.dispatchEvent(new CustomEvent("alloy:test-status", { detail }))
    }, changes)
  const display = {
    id: "display1",
    name: "Monitor 1",
    primary: true,
    width: 1920,
    height: 1080,
  }
  await update({ activeDisplay: display })
  await expect(activity).toHaveText("Avalanche")
  await expect(activity).toHaveAccessibleName(
    /Recording · Avalanche · Monitor 1/,
  )
  await expect(icon).toHaveJSProperty("naturalWidth", 32)
  await activity.click()
  await expect(page).toHaveURL(/\/settings\/desktop$/)
  await expect(
    page.getByText("Recording · Avalanche · Monitor 1"),
  ).toBeVisible()
  await expect(
    page.getByRole("switch", { name: "Replay buffer", exact: true }),
  ).toBeVisible()
  await page.getByRole("button", { name: "Close settings" }).click()
  await expect(page.getByRole("dialog")).toBeHidden()

  const longGame = "Avalanche Championship International Edition"
  await update({
    activeGame: longGame,
    activeGameDetail: null,
    activeDisplay: null,
  })
  await expect(icon).toHaveCount(0)
  await expect(activity).toHaveAccessibleName(new RegExp(longGame))
  await expect(activity).toHaveAttribute("title", new RegExp(longGame))
  await update({
    activeGame: "Local game",
    activeGameDetail: { name: "Local game", iconUrl: "/private/game.png" },
  })
  await expect(activity).toHaveText("Local game")
  await expect(icon).toHaveCount(0)
  await update({
    activeGame: null,
    activeGameDetail: null,
    activeDisplay: display,
  })
  await expect(activity.getByText("Monitor 1")).toBeVisible()
  await update({ replayActive: false, activeDisplay: null })
  await expect(activity).toHaveText("Waiting for game")
  await update({ backend: "error" })
  await expect(activity).toHaveText("Recorder unavailable")
})

test("desktop window controls, tray and recorder preferences", async ({
  desktop: page,
}) => {
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true })
  const html = page.locator("html")
  await button("Minimize window").click()
  await expect(html).toHaveAttribute("data-minimized", "true")
  await page.evaluate(() =>
    window.dispatchEvent(new Event("alloy:open-settings")),
  )
  await expect(page).toHaveURL(/\/settings\/desktop$/)
  const enabled = page.getByRole("switch", {
    name: "Replay buffer",
    exact: true,
  })
  await expect(enabled).toBeChecked()
  await button("Restart recorder").click()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Cancel" })
    .click()
  await expect(page.getByRole("alertdialog")).toBeHidden()
  await expect(html).not.toHaveAttribute("data-restarted")
  await button("Restart recorder").click()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Restart recorder" })
    .click()
  await expect(html).toHaveAttribute("data-restarted", "true")
  await enabled.click()
  await button("Choose app").click()
  await button("Include").click()
  await expect(page.getByText("Included", { exact: true })).toBeVisible()
  await button("Save replay").click()
  await page.keyboard.press("Control+Shift+F7")
  await button("Choose folder").click()
  await button("Save changes").click()
  await expect(html).toHaveAttribute("data-saved", /"enabled":false/)
  const search = page.getByLabel("Search settings")
  await search.fill("fps")
  await expect(button("Audio")).toHaveCount(0)
  await page.getByRole("button", { name: "Quality Frame rate" }).click()
  await expect(page).toHaveURL(/\/settings\/desktop\/quality$/)
  await search.clear()
  const high = page.getByRole("radio", { name: "High" })
  await expect(page.getByRole("radio", { name: "Standard" })).toBeChecked()
  await page.getByText("High", { exact: true }).click()
  await expect(high).toBeChecked()
  const resolution = page.getByRole("combobox", { name: "Resolution" })
  await expect(resolution).toHaveText("1440p")
  await resolution.click()
  await page.getByRole("option", { name: "1080p", exact: true }).click()
  await expect(page.getByRole("radio", { name: "Custom" })).toBeChecked()
  await button("Cancel").click()
  await expect(page.getByRole("radio", { name: "Standard" })).toBeChecked()
  await page.getByText("High", { exact: true }).click()
  const length = page.getByRole("slider", { name: "Replay length" })
  await length.press("ArrowRight")
  await expect(page.getByText("0:45", { exact: true })).toBeVisible()
  await button("Save changes").click()
  await expect(html).toHaveAttribute("data-saved", /"qualityProfile":"high"/)
  await button("Audio").click()
  await page.getByRole("switch", { name: "Microphone" }).click()
  await page.getByRole("combobox", { name: "Clip saved · Sound file" }).click()
  await page.getByRole("option", { name: "Bell" }).click()
  await button("Save changes").click()
  await expect(html).toHaveAttribute("data-saved", /"path":"Bell.wav"/)
  await button("Preview Clip saved").click()
  await expect(html).toHaveAttribute("data-previewed", "clipSaved")
  await expect(html).toHaveAttribute("data-saved", /"extraSetting":"retained"/)
  expect(
    JSON.parse((await html.getAttribute("data-saved")) ?? "null"),
  ).toMatchObject({
    allowedGames: [{ name: "Avalanche", executable: "av.exe" }],
    qualityProfile: "high",
    resolution: "1440p",
    bitrate: "30",
    hotkeys: { clip: "Ctrl+Shift+F7", screenshot: "F9" },
    replayBufferSeconds: 45,
    audioDevices: [
      { id: "output", enabled: true },
      { id: "mic", enabled: true },
    ],
  })
  await expect(html).toHaveAttribute(
    "data-saved",
    /"outputFolder":"\/home\/alice\/Captures"/,
  )
  await button("App").click()
  await page.getByRole("switch", { name: "Start Alloy when I sign in" }).click()
  await expect(html).toHaveAttribute("data-autostart", "true")
  await button("Open logs").click()
  await expect(html).toHaveAttribute("data-logs", "true")
  await button("Switch server").click()
  await expect(html).toHaveAttribute("data-connected", "true")
  await button("Close settings").click()
  await expect(
    page.getByRole("button", { name: /^Recording settings/ }),
  ).toHaveText("Capture off")
})

test("desktop settings fit the minimum window with German labels", async ({
  desktop: page,
}) => {
  await page.setViewportSize({ width: 800, height: 600 })
  await page.evaluate(() => localStorage.setItem("alloy.locale", "de"))
  await page.goto("/settings/desktop")
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true })
  await expect(button("Ordner auswählen")).toBeInViewport({ ratio: 1 })
  await button("Qualität").click()
  const standard = page.getByRole("radio", { name: "Standard" })
  await expect(standard).toBeChecked()
  await expect(
    page.getByRole("combobox", { name: "Pufferspeicher" }),
  ).toBeInViewport({ ratio: 1 })
  await standard.press("ArrowRight")
  await expect(page.getByRole("radio", { name: "Hoch" })).toBeChecked()
  await button("Abbrechen").click()
  await button("Audio").click()
  await expect(
    page.getByRole("switch", { name: "Clip gespeichert" }),
  ).toBeInViewport({ ratio: 1 })
  await button("App").click()
  await expect(button("Protokolle öffnen")).toBeInViewport({ ratio: 1 })
})

test("desktop local captures stay local until posted and can be downloaded again", async ({
  desktop: page,
  page: viewer,
  baseURL,
}) => {
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true })
  const html = page.locator("html")
  const leaks: string[] = []
  page.on("request", (request) => {
    if (!request.url().startsWith(baseURL + "/")) return
    const sent = request.url() + (request.postData() ?? "")
    if (
      /local-only|summit|desktop_still|desktop_replay|Avalanche|home.alice/i.test(
        sent,
      )
    )
      leaks.push(request.url())
  })
  await page.getByRole("link", { name: "Local captures" }).click()
  const preview = button("Preview At the summit")
  await expect(preview).toBeVisible()
  await expect(
    page.getByRole("img", { name: "At the summit" }),
  ).toHaveJSProperty("naturalWidth", 96)
  await expect(
    page.getByRole("link", { name: "Library", exact: true }),
  ).not.toHaveAttribute("data-active")
  const search = page.getByPlaceholder("Search local captures")
  await search.fill("summit")
  await expect(button("Preview Downhill run")).toHaveCount(0)
  await expect(preview).toBeVisible()
  expect(page.url()).not.toContain("summit")
  await search.clear()
  await page.evaluate(() =>
    window.dispatchEvent(new Event("alloy:test-capture")),
  )
  await expect(button("Preview New capture")).toBeVisible()
  await preview.click()
  const dialog = page.getByRole("dialog")
  await dialog.getByRole("button", { name: "Show in folder" }).click()
  await expect(html).toHaveAttribute("data-revealed", "desktop_still")
  await button("Rename").click()
  await dialog.getByRole("textbox", { name: "Title" }).fill("Sunrise")
  await button("Save").click()
  await expect(dialog.getByText("Sunrise")).toBeVisible()
  await button("Move to trash").click()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Move to trash" })
    .click()
  await expect(dialog).toHaveCount(0)
  await expect(button("Preview Sunrise")).toHaveCount(0)
  await button("Import").click()
  await dialog.getByRole("button", { name: "Cancel" }).click()
  await expect(html).toHaveAttribute("data-discarded", "stage")
  await expect(dialog).toHaveCount(0)
  await button("Import").click()
  await dialog.getByRole("button", { name: "Import", exact: true }).click()
  await expect(button("Preview New screenshot")).toBeVisible()
  await button("Preview Downhill run").click()
  await expect(dialog.locator("video")).toHaveJSProperty("videoWidth", 256)
  await button("Edit for upload").click()
  await expect(html).toHaveAttribute("data-released", "exported_clip")
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(
    "Downhill run",
  )
  expect(
    JSON.parse((await html.getAttribute("data-exported")) ?? "null"),
  ).toEqual({
    id: "desktop_replay",
    segments: [{ startMs: 500, endMs: 2500 }],
    allowServerTrim: false,
  })
  await button("Cancel").click()
  await button("Preview New screenshot").click()
  await button("Edit for upload").click()
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(
    "New screenshot",
  )
  expect(leaks).toEqual([])

  // Publish through the normal editor. The native host gets an ID to
  // download from the selected server, never a renderer-supplied URL.
  await button("Post").click()
  const posted = viewer.getByRole("link", {
    name: "Open screenshot: New screenshot",
  })
  await expect(async () => {
    await viewer.goto("/screenshots")
    await expect(posted).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15000 })
  const href = await posted.getAttribute("href")
  if (!href) throw new Error("Missing screenshot URL")
  await page.goto(href)
  await button("Clip actions").click()
  await page.getByRole("menuitem", { name: "Save to local captures" }).click()
  const id = href.split("/").at(-1)
  await expect(html).toHaveAttribute("data-download", String(id))
  await expect(page.getByText("Saved to local captures")).toBeVisible()
  const download = await page.request.get(
    "/api/v1/clips/" + id + "/media/download",
  )
  expect(download.status()).toBe(200)
  expect(download.headers()["content-type"]).toBe("image/png")
  expect(download.headers().etag).toMatch(/^"src-[a-zA-Z0-9]+"$/)
  expect((await download.body()).length).toBeGreaterThan(0)
})

test("desktop releases a pending export when the preview closes", async ({
  desktop: page,
}) => {
  await page.getByRole("link", { name: "Local captures" }).click()
  await page.getByRole("button", { name: "Preview Downhill run" }).click()
  await page.evaluate(() => {
    const recording = window.alloyDesktop?.recording
    if (!recording) throw new Error("Missing recorder")
    const render = recording.exportLibraryCapture.bind(recording)
    recording.exportLibraryCapture = async (request) => {
      await new Promise<void>((ready) => {
        window.addEventListener("alloy:test-rendered", () => ready(), {
          once: true,
        })
      })
      return render(request)
    }
  })
  await page.getByRole("button", { name: "Edit for upload" }).click()
  await expect(page.getByRole("button", { name: "Preparing…" })).toBeVisible()
  await page.getByRole("button", { name: "Close", exact: true }).click()
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await page.evaluate(() =>
    window.dispatchEvent(new Event("alloy:test-rendered")),
  )
  await expect(page.locator("html")).toHaveAttribute(
    "data-released",
    "exported_clip",
  )
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveCount(0)
})

test("desktop with only a library reader hides other controls and rejects non-local media", async ({
  desktop,
}) => {
  const page = await desktop.context().newPage()
  await page.addInitScript(() => {
    Object.defineProperty(window, "alloyDesktop", {
      value: {
        recording: {
          async getLibrary() {
            return {
              outputFolder: "Videos",
              items: [
                {
                  id: "offline_still",
                  kind: "screenshot",
                  title: "Unavailable",
                  createdAt: new Date().toISOString(),
                  sizeBytes: 512,
                  thumbnailUrl: "/not-a-thumbnail",
                  mediaUrl:
                    "https://example.invalid/media/offline_still?token=local-only",
                },
              ],
            }
          },
        },
      },
    })
  })
  const unexpected: string[] = []
  page.on("request", (req) => {
    if (/example[.]invalid|not-a-thumbnail/.test(req.url()))
      unexpected.push(req.url())
  })
  await page.goto("/captures")
  await page.getByRole("button", { name: "Preview Unavailable" }).click()
  await expect(page.getByText("Preview unavailable")).toBeVisible()
  for (const name of [
    "Import",
    "Edit for upload",
    "Recording settings",
    "Move to trash",
    "Hide window",
  ]) {
    await expect(page.getByRole("button", { name })).toHaveCount(0)
  }
  expect(unexpected).toEqual([])
})

test("a regular browser cannot open desktop settings or local captures", async ({
  page,
}) => {
  await signIn(page)
  await page.goto("/captures")
  await expect(page).toHaveURL(/\/library$/)
  await expect(page.getByRole("link", { name: "Local captures" })).toHaveCount(
    0,
  )
  await expect(
    page.getByRole("button", { name: /^Recording settings/ }),
  ).toHaveCount(0)
  await page.goto("/settings/desktop")
  await expect(page.getByRole("dialog")).toBeVisible()
  await expect(page.getByText("Replay buffer", { exact: true })).toHaveCount(0)
  await page.goto("/settings/desktop/quality")
  await expect(page.getByRole("dialog")).toBeVisible()
  await expect(page.getByRole("radio", { name: "High" })).toHaveCount(0)
  await expect(
    page.getByRole("button", { name: "Capture", exact: true }),
  ).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Hide window" })).toHaveCount(0)
})
