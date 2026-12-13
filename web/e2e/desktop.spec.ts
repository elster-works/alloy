import { createHash, randomBytes } from "node:crypto"
import { once } from "node:events"
import { readFileSync } from "node:fs"
import { createServer } from "node:http"
import { join } from "node:path"

import { expect, test as base, type Page } from "@playwright/test"

import type { ClipPage, DeviceSession } from "../src/api/schema.gen"

const test = base.extend<{ loopback: string; desktop: Page; slots: string }>({
  slots: "window-controls recording settings library library-search reconnect",
  loopback: async ({ baseURL }, use) => {
    const dir = process.env.ALLOY_E2E_INPUTS
    if (!dir || !baseURL) throw new Error("Missing browser fixtures")
    const listener = createServer((req, res) => {
      const url = new URL(req.url ?? "/", baseURL)
      if (url.pathname === "/callback") {
        res.end("Return to Alloy Desktop")
        return
      }
      if (
        req.headers.cookie ||
        req.headers.origin ||
        req.headers.referer ||
        req.headers.authorization ||
        req.headers["x-alloy-preview"] !== "fixture" ||
        url.search
      ) {
        res.writeHead(403).end()
        return
      }
      if (url.pathname === "/thumbnail/still") {
        res.writeHead(200, { "Content-Type": "image/png" })
        res.end(readFileSync(join(dir, "shot.png")))
      } else if (url.pathname === "/media/replay") {
        res.writeHead(200, { "Content-Type": "video/mp4" })
        res.end(readFileSync(join(dir, "video.mp4")))
      } else {
        res.writeHead(404).end()
      }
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
  desktop: async (
    { browser, page, request, baseURL, loopback, slots },
    use,
  ) => {
    if (!baseURL) throw new Error("Missing server")
    const wellKnown = await request.get("/.well-known/alloy")
    expect(wellKnown.status()).toBe(200)
    const discovery: {
      product: string
      apiVersion: number
      endpoints: { api: string; web: string }
    } = await wellKnown.json()
    expect(discovery).toMatchObject({
      product: "alloy",
      apiVersion: 1,
    })
    expect(discovery.endpoints.api).toBe(`${discovery.endpoints.web}/api/v1`)
    expect(
      await (await request.get("/api/v1/instance/auth")).json(),
    ).toMatchObject({ setupRequired: false })
    const { path, redirectUri, codeVerifier, state } = handoff(loopback)
    await signIn(page)
    await page.goto(path)
    await expect(page.getByText(/as alice\?/)).toBeVisible()
    await page.getByRole("button", { name: "Authorize device" }).click()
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
    const token = await request.post("/api/v1/auth/device/token", { data })
    expect(token.status()).toBe(200)
    expect(token.headers()["set-cookie"]).toBeUndefined()
    const credentials: DeviceSession = await token.json()
    expect(
      (await request.post("/api/v1/auth/device/token", { data })).status(),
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
      await optIntoSlots(desktop, slots)
      await desktop.goto("/library")
      await expect(
        desktop.getByRole("link", { name: "Library", exact: true }),
      ).toBeVisible()

      await use(desktop)
    } finally {
      await desktop.request.delete("/api/v1/auth/session")
      await native.close()
    }
  },
})

function optIntoSlots(page: Page, slots: string) {
  // As in the isolated preload, write only the opt-in marker before
  // web boot. The desktop does not expose any functions to the page.
  return page.addInitScript((names) => {
    if (window !== window.top) return
    const mark = () => {
      if (!document.documentElement) return
      document.documentElement.setAttribute("data-alloy-desktop", names)
      observer.disconnect()
    }
    const observer = new MutationObserver(mark)
    observer.observe(document, { childList: true })
    mark()
  }, slots)
}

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
    path: "/api/v1/auth/device/authorize?" + params,
    redirectUri,
    state,
    codeVerifier,
  }
}

test("device consent survives login and Cancel only sends the denial and state", async ({
  page,
  loopback,
}) => {
  const { path, redirectUri, state } = handoff(loopback)
  await page.goto(path)
  await expect(page).toHaveURL(/\/login\?redirect=/)
  await signIn(page)
  await page.reload()
  await expect(
    page.getByRole("heading", { name: "Authorize device" }),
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
  const device = page.getByText("Test laptop", { exact: true })
  await expect(device).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page.getByRole("button", { name: "Sign out", exact: true }).click()
  await expect(device).toHaveCount(0)
  await desktop.reload()
  await expect(desktop).toHaveURL(/\/login$/)
  await expect(slot(desktop, "reconnect")).toBeAttached()
  await expect(slot(desktop, "window-controls")).toBeAttached()
  await expect(slot(desktop, "library")).toHaveCount(0)
  await expect(slot(desktop, "recording")).toHaveCount(0)
  await expect(slot(desktop, "settings")).toHaveCount(0)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
})

function slot(page: Page, name: string) {
  return page.locator(`[data-alloy-slot="${name}"]`)
}

function requestSettings(page: Page) {
  return page.evaluate(
    () =>
      !window.dispatchEvent(
        new Event("alloy:open-settings", { cancelable: true }),
      ),
  )
}

test("the desktop supplies the sidebar and settings inside the web shell", async ({
  desktop: page,
}) => {
  await page.setViewportSize({ width: 800, height: 600 })
  await expect(
    page.getByRole("banner").locator('[data-alloy-slot="window-controls"]'),
  ).toBeAttached()
  const activity = slot(page, "recording")
  await expect(activity).toBeEmpty()
  await activity.evaluate((host) => {
    const button = document.createElement("button")
    button.textContent = "Avalanche"
    button.style.width = "100%"
    button.onclick = () => {
      window.dispatchEvent(
        new Event("alloy:open-settings", { cancelable: true }),
      )
    }
    host.attachShadow({ mode: "closed" }).append(button)
  })
  const bounds = await activity.boundingBox()
  const account = await page
    .getByRole("button", { name: /alice/ })
    .boundingBox()
  if (!bounds || !account) throw new Error("Missing sidebar")
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(account.y)
  await activity.click()
  await expect(page).toHaveURL(/\/settings\/desktop$/)
  const panel = page.getByRole("dialog").locator('[data-alloy-slot="settings"]')
  await expect(panel).toBeEmpty()
  await page.getByRole("button", { name: "Close settings" }).click()
  await expect(page).toHaveURL(/\/library$/)
  await expect(panel).toHaveCount(0)
  expect(await requestSettings(page)).toBe(true)
  await expect(panel).toBeAttached()

  await page.goto("/settings/desktop")
  await expect(panel).toBeAttached()
  await page.getByRole("button", { name: "Profile", exact: true }).click()
  await expect(panel).toHaveCount(0)
  await page.getByRole("button", { name: "Desktop", exact: true }).click()
  await expect(panel).toBeAttached()
})

test("desktop library and search take over independently and release back to the web", async ({
  desktop: page,
}) => {
  const library = slot(page, "library")
  const search = slot(page, "library-search")
  const webGrid = page.getByRole("button", { name: "Edit Victory screen" })
  const webSearch = page.getByRole("combobox", { name: "Search", exact: true })
  await expect(webGrid).toBeVisible()
  await expect(webSearch).toBeVisible()
  await expect(library).toBeHidden()
  await expect(search).toBeHidden()
  await library.evaluate((host) => {
    const entry = document.createElement("button")
    entry.textContent = "Private capture"
    host.attachShadow({ mode: "closed" }).append(entry)
    host.setAttribute("data-alloy-mounted", "")
  })
  await expect(library).toBeVisible()
  await expect(webGrid).toHaveCount(0)
  await expect(webSearch).toBeVisible()
  await expect(page.getByRole("main")).toHaveCount(1)
  await search.evaluate((host) => {
    const input = document.createElement("input")
    input.type = "search"
    input.style.width = "100%"
    host.attachShadow({ mode: "closed" }).append(input)
    host.setAttribute("data-alloy-mounted", "")
  })
  await expect(search).toBeVisible()
  await expect(webSearch).toHaveCount(0)
  const leaked: string[] = []
  page.on("request", (request) => {
    if (request.url().includes("private-query")) leaked.push(request.url())
  })
  await search.click()
  await page.keyboard.type("private-query")
  await expect(search).toBeFocused()
  // Opening the tray settings over a library must preserve both mounts.
  expect(await requestSettings(page)).toBe(true)
  await expect(slot(page, "settings")).toBeAttached()
  await page.keyboard.press("Escape")
  await expect(page).toHaveURL(/\/library$/)
  await expect(search).toBeVisible()
  await expect(library).toBeVisible()
  await search.evaluate((host) => host.removeAttribute("data-alloy-mounted"))
  await expect(webSearch).toBeVisible()
  await page.keyboard.press("Control+k")
  await expect(webSearch).toBeFocused()
  await expect(webSearch).toHaveValue("")
  await library.evaluate((host) => host.removeAttribute("data-alloy-mounted"))
  await expect(webGrid).toBeVisible()
  await expect(page.getByRole("main")).toHaveCount(1)
  expect(leaked).toEqual([])
})

test("a link in the desktop library opens the web editor and returns to fresh slots", async ({
  desktop: page,
}) => {
  const library = slot(page, "library")
  const search = slot(page, "library-search")
  const response = await page.request.get("/api/v1/users/alice/clips?limit=1")
  await expect(response).toBeOK()
  const { items }: ClipPage = await response.json()
  const clip = items[0]
  if (!clip) throw new Error("Missing library fixture")
  await library.evaluate((host, item) => {
    const link = document.createElement("a")
    link.href = "/library/clips/" + item.id
    link.textContent = item.title
    link.style.cssText = "display: block; height: 100%"
    host.attachShadow({ mode: "closed" }).append(link)
    host.setAttribute("data-alloy-mounted", "")
  }, clip)
  await expect(library).toBeVisible()
  await page.getByRole("link", { name: "Skip to content" }).press("Enter")
  await expect(library).toBeFocused()
  await library.click()
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue(
    clip.title,
  )
  await expect(library).toHaveCount(0)
  await expect(search).toHaveCount(0)
  const back = clip.mediaKind === "image" ? "Back to library" : "Cancel"
  await page.getByRole("link", { name: back, exact: true }).click()
  await expect(page).toHaveURL(/\/library$/)
  await expect(library).toBeEmpty()
  await expect(search).toBeEmpty()
  await expect(
    page.getByRole("button", { name: "Edit Victory screen" }),
  ).toBeVisible()
})

test("an immediate desktop mount skips the web grid request until released", async ({
  desktop: page,
}) => {
  // Only count requests from the new document, after the initial grid loaded.
  const webGrid = page.getByRole("button", { name: "Edit Victory screen" })
  await expect(webGrid).toBeVisible()
  await page.addInitScript(() => {
    const observer = new MutationObserver(() => {
      const host = document.querySelector('[data-alloy-slot="library"]')
      if (!host) return
      observer.disconnect()
      host.attachShadow({ mode: "closed" }).append("Library")
      host.setAttribute("data-alloy-mounted", "")
    })
    observer.observe(document, { childList: true, subtree: true })
  })
  const clips = /\/api\/v1\/users\/alice\/clips\?/
  const queries: string[] = []
  page.on("request", (request) => {
    if (clips.test(request.url())) queries.push(request.url())
  })
  await page.reload()
  const library = slot(page, "library")
  await expect(library).toBeVisible()
  await expect(page.getByRole("main")).toHaveCount(1)
  expect(queries).toHaveLength(0)

  const request = page.waitForRequest(clips)
  await library.evaluate((host) => host.removeAttribute("data-alloy-mounted"))
  await request
  await expect(webGrid).toBeVisible()
  expect(queries).toHaveLength(1)
})

test("the desktop can display local previews while page fetch stays same-origin", async ({
  desktop: page,
  loopback,
  request,
}) => {
  // Model the host's network handler with a separate cookie jar. A page
  // must never put the authorization header or token in the preview URL.
  await page.route(loopback + "/**", async (route) => {
    const resource = route.request()
    expect(["image", "media"]).toContain(resource.resourceType())
    expect(resource.headers().origin).toBeUndefined()
    const response = await request.get(resource.url(), {
      headers: { "X-Alloy-Preview": "fixture" },
    })
    await route.fulfill({ response })
  })
  const previews = await slot(page, "library").evaluate(
    async (host, origin) => {
      const image = new Image()
      const video = document.createElement("video")
      host.attachShadow({ mode: "closed" }).append(image, video)
      host.setAttribute("data-alloy-mounted", "")
      const loaded = new Promise<void>((resolve, reject) => {
        video.onloadedmetadata = () => resolve()
        video.onerror = () => reject(new Error("Local video failed to load"))
      })
      image.src = origin + "/thumbnail/still"
      video.src = origin + "/media/replay"
      await Promise.all([image.decode(), loaded])
      return [image.naturalWidth, video.videoWidth]
    },
    loopback,
  )
  expect(previews).toEqual([96, 256])
  const blockedBy = await page.evaluate(async (origin) => {
    const violation = new Promise<string>((resolve) => {
      document.addEventListener(
        "securitypolicyviolation",
        (event) => resolve(event.effectiveDirective),
        { once: true },
      )
    })
    try {
      await fetch(origin + "/media/replay", { mode: "no-cors" })
      return "allowed"
    } catch {
      return violation
    }
  }, loopback)
  expect(blockedBy).toBe("connect-src")
  expect(await page.evaluate(() => document.cookie)).not.toContain(
    "alloy_session=",
  )
  expect(await page.evaluate(() => "alloyDesktop" in window)).toBe(false)
})

test("a slot marker cannot grant a browser session desktop media access", async ({
  page,
}) => {
  await signIn(page)
  await optIntoSlots(page, "library")
  const response = await page.goto("/library")
  await expect(slot(page, "library")).toBeAttached()
  const policy = response?.headers()["content-security-policy"]
  expect(policy).toContain("media-src 'self'")
  expect(policy).not.toContain("http://127.0.0.1:")
})

test.describe("a desktop with only recording status", () => {
  test.use({ slots: "recording future-slot" })

  test("keeps normal web navigation and ignores unknown slots", async ({
    desktop: page,
  }) => {
    await expect(slot(page, "recording")).toBeAttached()
    await expect(page.locator("[data-alloy-slot]")).toHaveCount(1)
    await expect(
      page.getByRole("button", { name: "Edit Victory screen" }),
    ).toBeVisible()
    expect(await requestSettings(page)).toBe(false)
    await page.goto("/settings/desktop")
    await expect(page.getByRole("dialog")).toBeVisible()
    await expect(slot(page, "settings")).toHaveCount(0)
  })
})

test("regular browsers keep their library and never offer desktop slots", async ({
  page,
}) => {
  await signIn(page)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Edit Victory screen" }),
  ).toBeVisible()
  await expect(page.locator("[data-alloy-slot]")).toHaveCount(0)
  expect(await requestSettings(page)).toBe(false)
  await page.goto("/settings/desktop")
  await expect(page.getByRole("dialog")).toBeVisible()
  await expect(
    page.getByRole("button", { name: "Desktop", exact: true }),
  ).toHaveCount(0)
  await expect(page.locator("[data-alloy-slot]")).toHaveCount(0)
})

test("a session refresh arriving after sign-out cannot restore the account", async ({
  desktop: page,
}) => {
  const old = await page.request.get("/api/v1/auth/session")
  let release!: () => void
  const hold = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route("**/api/v1/auth/session", async (route) => {
    if (route.request().method() !== "GET") return route.continue()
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
  await page.getByRole("button", { name: /alice/ }).click()
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click()
  await expect(page).toHaveURL(/\/login$/)
  const refreshed = page.waitForResponse(
    (response) =>
      response.url().endsWith("/auth/session") &&
      response.request().method() === "GET",
  )
  release()
  await (await refreshed).finished()
  await expect(slot(page, "reconnect")).toBeAttached()
  await expect(page).toHaveURL(/\/login$/)
})
