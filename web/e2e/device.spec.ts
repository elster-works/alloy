import { createHash, randomBytes } from "node:crypto"
import { once } from "node:events"
import { createServer } from "node:http"

import { expect, test as base, type Page } from "@playwright/test"

import type {
  CreateClipResponse,
  DeviceSession,
  Permission,
  Session,
  TokenStatus,
} from "../src/api/schema.gen"

// Minimal valid 1x1 transparent PNG for upload-draft E2E coverage.
const SAMPLE_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=",
  "base64",
)

const test = base.extend<{ loopback: string }>({
  loopback: async ({ baseURL }, use) => {
    if (!baseURL) throw new Error("Missing browser fixtures")
    const listener = createServer((req, res) => {
      if (new URL(req.url ?? "/", baseURL).pathname === "/callback")
        res.end("Return to your device")
      else res.writeHead(404).end()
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
})

async function signIn(page: Page) {
  const value = process.env.FUNKBILD_E2E_SESSION
  const url = process.env.FUNKBILD_E2E_URL
  if (!value || !url) throw new Error("Missing browser fixtures")
  await page.context().addCookies([
    { name: "funkbild_session", value, httpOnly: true, url },
    { name: "funkbild_is_authenticated", value: "true", url },
  ])
}

function handoff(
  loopback: string,
  permissions: readonly Permission[] = ["clips:read", "clips:upload_draft"],
  deviceName?: string,
) {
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
    scope: permissions.join(" "),
  })
  if (deviceName) params.set("device_name", deviceName)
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
  const { path, redirectUri, state } = handoff(
    loopback,
    ["clips:read"],
    "Test app",
  )
  await page.goto(path)
  await expect(page).toHaveURL(/\/login\?redirect=/)
  await signIn(page)
  await page.reload()
  await expect(
    page.getByRole("heading", { name: "Authorize Test app" }),
  ).toBeVisible()
  await expect(page.getByText("alice", { exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Cancel" }).click()
  await expect(page).toHaveURL(
    redirectUri + "?error=access_denied&state=" + state,
  )
})

test("the consent page's policy lets the browser reach an IPv4 callback", async ({
  page,
  loopback,
}) => {
  const violations: string[] = []
  page.on("console", (message) => {
    if (message.text().includes("Content Security Policy"))
      violations.push(message.text())
  })
  const { path, redirectUri, state } = handoff(loopback, ["clips:read"])
  await signIn(page)
  const consent = await page.goto(path)
  const policy = consent?.headers()["content-security-policy"] ?? ""
  expect(policy).toContain("form-action 'self' http://127.0.0.1:*/callback")
  expect(policy).not.toContain("[::1]")
  await page.getByRole("button", { name: "Allow access" }).click()
  await page.waitForURL(redirectUri + "?**")
  expect(new URL(page.url()).searchParams.get("state")).toBe(state)
  await expect(page.getByText("Return to your device")).toBeVisible()
  expect(violations).toEqual([])
})

test("an IPv6 callback is refused before the user is asked", async ({
  page,
  request,
}) => {
  const { path } = handoff("http://[::1]:49153", ["clips:read"])
  const refused = await request.get(path, { maxRedirects: 0 })
  expect(refused.status()).toBe(400)
  const { error } = await refused.json()
  expect(error.code).toBe("validation_failed")
  expect(error.details.issues).toEqual([
    {
      path: "redirect_uri",
      message: expect.stringContaining("http://127.0.0.1:<port>/callback"),
    },
  ])

  // The page checks the request itself when it is opened directly.
  await signIn(page)
  await page.goto(path.replace("/api/v1/auth", ""))
  await expect(
    page.getByText("This sign-in link is invalid. Start again from the app."),
  ).toBeVisible()
  await expect(page.getByRole("button", { name: "Allow access" })).toHaveCount(
    0,
  )
})

test("a device token honors toggled permissions until the user revokes it", async ({
  page,
  request,
  loopback,
}) => {
  const wellKnown = await request.get("/.well-known/funkbild")
  expect(wellKnown.status()).toBe(200)
  const discovery: {
    product: string
    apiVersion: number
    endpoints: { api: string; web: string }
  } = await wellKnown.json()
  expect(discovery).toMatchObject({
    product: "funkbild",
    apiVersion: 1,
  })
  expect(discovery.endpoints.api).toBe(`${discovery.endpoints.web}/api/v1`)
  expect(
    await (await request.get("/api/v1/instance/auth")).json(),
  ).toMatchObject({ setupRequired: false })

  const { path, redirectUri, codeVerifier, state } = handoff(
    loopback,
    ["clips:read", "clips:delete"],
    "Test laptop",
  )
  await signIn(page)
  await page.goto(path)
  await expect(
    page.getByRole("heading", { name: "Authorize Test laptop" }),
  ).toBeVisible()
  // Uncheck Delete clips so only Read clips & library is granted.
  await page.getByLabel(/Delete clips/).uncheck()
  await page.getByRole("button", { name: "Allow access" }).click()
  await page.waitForURL(redirectUri + "?**")
  const callback = new URL(page.url()).searchParams
  expect(callback.get("state")).toBe(state)
  const data = {
    code: callback.get("code"),
    codeVerifier,
    redirectUri,
    deviceName: "Spoofed laptop",
  }
  const token = await request.post("/api/v1/auth/device/token", { data })
  expect(token.status()).toBe(200)
  expect(token.headers()["set-cookie"]).toBeUndefined()
  const credentials: DeviceSession = await token.json()
  expect(credentials.permissions).toEqual(["clips:read"])
  expect(
    (await request.post("/api/v1/auth/device/token", { data })).status(),
  ).toBe(400)

  const headers = { Authorization: "Bearer " + credentials.sessionToken }
  expect((await request.get("/api/v1/me", { headers })).status()).toBe(200)
  await page.goto("/settings/account")
  const device = page.getByText("Test laptop", { exact: true })
  await expect(device).toBeVisible()
  await expect(
    page.getByText("Read clips & library", { exact: true }),
  ).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Sign out", exact: true })
    .click()
  await expect(device).toHaveCount(0)
  expect((await request.get("/api/v1/me", { headers })).status()).toBe(401)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
})

test("a clips:upload_draft device token is restricted to private resumable uploads until revoked", async ({
  page,
  request,
  loopback,
}) => {
  const { path, redirectUri, codeVerifier, state } = handoff(
    loopback,
    ["clips:upload_draft"],
    "Rune uploader",
  )
  await signIn(page)
  await page.goto(path)
  await expect(
    page.getByRole("heading", { name: "Authorize Rune uploader" }),
  ).toBeVisible()
  await page.getByRole("button", { name: "Allow access" }).click()
  await page.waitForURL(redirectUri + "?**")
  const callback = new URL(page.url()).searchParams
  expect(callback.get("state")).toBe(state)

  const token = await request.post("/api/v1/auth/device/token", {
    data: {
      code: callback.get("code"),
      codeVerifier,
      redirectUri,
    },
  })
  expect(token.status()).toBe(200)
  const credentials: DeviceSession = await token.json()
  expect(credentials.permissions).toEqual(["clips:upload_draft"])

  const headers = { Authorization: "Bearer " + credentials.sessionToken }
  const statusRes = await request.get("/api/v1/auth/token", {
    headers,
  })
  expect(statusRes.status()).toBe(200)
  const status: TokenStatus = await statusRes.json()
  expect(status.kind).toBe("device")
  expect(status.permissions).toEqual(["clips:upload_draft"])
  expect(status.user.username).toBe("alice")
  // Browser-only security routes reject Bearer tokens.
  expect((await request.get("/api/v1/me/sessions", { headers })).status()).toBe(
    401,
  )

  // Public privacy is rejected for draft-only tokens.
  const rejected = await request.post("/api/v1/clips", {
    headers,
    data: {
      title: "Should fail",
      contentType: "image/png",
      sizeBytes: SAMPLE_PNG.length,
      privacy: "public",
    },
  })
  expect(rejected.status()).toBe(403)
  expect((await rejected.json()).error.code).toBe("upload_scope_private_only")

  // Private upload with dedupKey creates a draft, uploads part 1, resumes via dedup replay, and finalizes.
  const dedupKey = "e2e-upload-draft:" + randomBytes(8).toString("hex")
  const createPayload = {
    title: "Draft screenshot",
    contentType: "image/png",
    sizeBytes: SAMPLE_PNG.length,
    privacy: "private",
    dedupKey,
  }
  const createdRes = await request.post("/api/v1/clips", {
    headers,
    data: createPayload,
  })
  expect(createdRes.status()).toBe(201)
  const created: CreateClipResponse = await createdRes.json()
  expect(created.ticket?.uploadedParts).toEqual([])

  const partRes = await request.put(
    `/api/v1/clips/${created.clipId}/upload/parts/1`,
    {
      headers: { ...headers, "Content-Type": "application/octet-stream" },
      data: SAMPLE_PNG,
    },
  )
  expect(partRes.status()).toBe(204)

  const replayRes = await request.post("/api/v1/clips", {
    headers,
    data: createPayload,
  })
  expect(replayRes.status()).toBe(200)
  const replay: CreateClipResponse = await replayRes.json()
  expect(replay.clipId).toBe(created.clipId)
  expect(replay.ticket?.uploadedParts).toEqual([1])

  const completeRes = await request.post(
    `/api/v1/clips/${created.clipId}/upload/complete`,
    { headers },
  )
  expect(completeRes.status()).toBe(204)

  const finalizeRes = await request.post(
    `/api/v1/clips/${created.clipId}/finalize`,
    { headers },
  )
  expect(finalizeRes.status()).toBe(200)

  const clipRes = await request.get(`/api/v1/clips/${created.clipId}`, {
    headers,
  })
  expect(clipRes.status()).toBe(200)

  // Settings displays the permission badge and revoking invalidates the token.
  await page.goto("/settings/account")
  const device = page.getByText("Rune uploader", { exact: true })
  await expect(device).toBeVisible()
  await expect(
    page.getByText("Upload private drafts", { exact: true }),
  ).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Sign out", exact: true })
    .click()
  await expect(device).toHaveCount(0)
  expect((await request.get("/api/v1/auth/token", { headers })).status()).toBe(
    401,
  )
})

test("personal API tokens can be created, used, and revoked from account settings", async ({
  page,
  request,
}) => {
  await signIn(page)
  await page.goto("/settings/account")
  await page.getByRole("button", { name: "Create token" }).click()
  await page.getByRole("textbox", { name: "Name" }).fill("Upload script")
  await page.getByLabel(/Read clips & library/).check()
  await page.getByRole("button", { name: "Create token" }).last().click()
  await expect(
    page.getByRole("heading", { name: "API token created" }),
  ).toBeVisible()
  const secret =
    (await page.locator("code").first().textContent())?.trim() ?? ""
  expect(secret).toMatch(/^funkbild_pat_/)
  await page.getByRole("button", { name: "Done" }).click()

  const headers = { Authorization: "Bearer " + secret }
  const statusRes = await request.get("/api/v1/auth/token", { headers })
  expect(statusRes.status()).toBe(200)
  const status: TokenStatus = await statusRes.json()
  expect(status.kind).toBe("api_token")
  expect(status.permissions).toEqual(["clips:read"])

  await expect(page.getByText("Upload script", { exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Revoke API token" }).click()
  await page.getByRole("button", { name: "Revoke", exact: true }).click()
  await expect(page.getByText("Upload script", { exact: true })).toHaveCount(0)
  expect((await request.get("/api/v1/auth/token", { headers })).status()).toBe(
    401,
  )
})

test("admins can create and delete a custom permission group", async ({
  page,
}) => {
  await signIn(page)
  await page.goto("/settings/admin/groups")
  await expect(page.getByText("Admin", { exact: true }).first()).toBeVisible()
  await page.getByRole("button", { name: "Create group" }).click()
  await page.getByRole("textbox", { name: "Name" }).fill("Curators")
  await page.getByRole("textbox", { name: "Slug" }).fill("curators")
  await page.getByLabel(/Manage games/).check()
  await page.getByRole("button", { name: "Save" }).click()
  await expect(page.getByText("Curators", { exact: true })).toBeVisible()
  const row = page.locator("div", { hasText: "curators" }).filter({
    has: page.getByRole("button", { name: "Group actions" }),
  })
  await row.last().getByRole("button", { name: "Group actions" }).click()
  await page.getByRole("menuitem", { name: "Delete group" }).click()
  await page.getByRole("button", { name: "Delete", exact: true }).click()
  await expect(page.getByText("Curators", { exact: true })).toHaveCount(0)
})

test("storage and library actions follow clip permissions", async ({
  page,
}) => {
  await signIn(page)
  const session: Session = await (
    await page.request.get("/api/v1/auth/session")
  ).json()
  let permissions: Permission[] = ["clips:read", "profile:write"]
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: { ...session, user: { ...session.user, permissions } },
    }),
  )

  const select = page.getByRole("button", { name: "Select", exact: true })
  const toolbar = page.getByRole("toolbar", { name: "Selected clips" })
  const deleteAll = page.getByRole("button", { name: "Delete clips" })
  const download = page.getByRole("button", { name: "Download", exact: true })
  await page.goto("/settings/storage")
  await expect(download).toBeVisible()
  await expect(deleteAll).toHaveCount(0)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Visibility", exact: true }),
  ).toBeVisible()
  await expect(select).toHaveCount(0)

  for (const [permission, edit, remove] of [
    ["clips:write", true, false],
    ["clips:delete", false, true],
    ["clips:moderate", true, true],
  ] as const) {
    permissions = ["clips:read", permission]
    await page.goto("/settings/storage")
    await expect(download).toBeVisible()
    await expect(deleteAll).toBeVisible({ visible: remove })
    await page.goto("/library")
    await select.click()
    await expect(toolbar).toBeVisible()
    await expect(
      toolbar.getByRole("button", { name: "Visibility" }),
    ).toBeVisible({ visible: edit })
    await expect(toolbar.getByRole("button", { name: "Delete" })).toBeVisible({
      visible: remove,
    })
  }

  permissions = ["clips:upload_draft"]
  await page.goto("/settings/storage")
  await expect(
    page.getByRole("heading", { name: "Storage", exact: true }).first(),
  ).toBeVisible()
  await expect(download).toHaveCount(0)
  await expect(deleteAll).toHaveCount(0)
})

test("an account without permissions can manage sign-in and check for restored access", async ({
  page,
}) => {
  await signIn(page)
  const session: Session = await (
    await page.request.get("/api/v1/auth/session")
  ).json()
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: { ...session, user: { ...session.user, permissions: [] } },
    }),
  )
  const feedRequests: string[] = []
  page.on("request", (request) => {
    if (request.url().includes("/api/v1/feed")) feedRequests.push(request.url())
  })
  await page.setViewportSize({ width: 360, height: 640 })
  await page.goto("/?welcome=true")
  await expect(page.getByRole("heading", { name: "No access" })).toBeVisible()
  await expect(page.getByText(/signed in as @alice/)).toBeVisible()
  await expect(page.getByRole("button", { name: "Sign out" })).toBeInViewport()
  await page.setViewportSize({ width: 1200, height: 800 })
  await page.getByRole("button", { name: "Account settings" }).click()
  await expect(
    page.getByRole("heading", { name: "Sessions", exact: true }),
  ).toBeVisible()
  await expect(page.getByRole("button", { name: "Create token" })).toHaveCount(
    0,
  )
  await expect(
    page.getByRole("switch", { name: "Announce my clips" }),
  ).toHaveCount(0)
  await page.getByRole("button", { name: "Close settings" }).click()
  expect(feedRequests).toEqual([])

  await page.unroute("**/api/v1/auth/session")
  await page.getByRole("button", { name: "Check again" }).click()
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
})

test("when another tab fills the last token slot, show how to free it", async ({
  page,
}) => {
  await signIn(page)
  let full = false
  await page.route("**/api/v1/me/tokens", (route) => {
    if (route.request().method() === "POST") {
      full = true
      return route.fulfill({
        status: 409,
        json: {
          error: { code: "api_token_limit_reached", message: "Limit reached" },
        },
      })
    }
    const items = Array.from({ length: full ? 50 : 49 }, (_, i) => ({
      id: String(i),
      name: "Script " + i,
      tokenPrefix: "funkbild_pat_test",
      permissions: ["clips:read"],
      effectivePermissions: ["clips:read"],
      createdAt: new Date().toISOString(),
      lastUsedAt: null,
      expiresAt: null,
    }))
    return route.fulfill({ json: { items, maxTokens: 50 } })
  })
  await page.goto("/settings/account")
  const card = page.locator("#settings-section-api-tokens")
  const create = card.getByRole("button", { name: "Create token" })
  await create.click()
  const dialog = page.getByRole("dialog", { name: "Create API token" })
  await dialog.getByRole("textbox", { name: "Name" }).fill("One more")
  await dialog.getByLabel(/Read clips & library/).check()
  const submit = dialog.getByRole("button", { name: "Create token" })
  await submit.click()
  const message = /limit of 50 API tokens\. Revoke a token/
  await expect(dialog.getByRole("alert")).toHaveText(message)
  await expect(submit).toBeDisabled()
  await expect(
    dialog.getByRole("heading", { name: "Create API token" }),
  ).toBeInViewport({ ratio: 1 })
  await expect(submit).toBeInViewport({ ratio: 1 })
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(create).toBeDisabled()
  await expect(card.getByRole("alert")).toHaveText(message)
})
