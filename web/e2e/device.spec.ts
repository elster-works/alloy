import { createHash, randomBytes } from "node:crypto"
import { once } from "node:events"
import { createServer } from "node:http"

import { expect, test as base, type Page } from "@playwright/test"

import type {
  CreateClipResponse,
  DeviceScope,
  DeviceSession,
  DeviceSessionStatus,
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
  const value = process.env.ALLOY_E2E_SESSION
  const url = process.env.ALLOY_E2E_URL
  if (!value || !url) throw new Error("Missing browser fixtures")
  await page.context().addCookies([
    { name: "alloy_session", value, httpOnly: true, url },
    { name: "alloy_is_authenticated", value: "true", url },
  ])
}

function handoff(loopback: string, scope?: DeviceScope) {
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
  if (scope) params.set("scope", scope)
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
    page.getByRole("heading", { name: "Sign in to an app" }),
  ).toBeVisible()
  await expect(page.getByText(/as alice\?/)).toBeVisible()
  await page.getByRole("button", { name: "Cancel" }).click()
  await expect(page).toHaveURL(
    redirectUri + "?error=access_denied&state=" + state,
  )
})

test("a device token grants API access until the user revokes it", async ({
  page,
  request,
  loopback,
}) => {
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
  await page.getByRole("button", { name: "Allow access" }).click()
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

  const headers = { Authorization: "Bearer " + credentials.sessionToken }
  expect((await request.get("/api/v1/me", { headers })).status()).toBe(200)
  await page.goto("/settings/account")
  const device = page.getByText("Test laptop", { exact: true })
  await expect(device).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page.getByRole("button", { name: "Sign out", exact: true }).click()
  await expect(device).toHaveCount(0)
  expect((await request.get("/api/v1/me", { headers })).status()).toBe(401)
  await page.goto("/library")
  await expect(
    page.getByRole("button", { name: "Upload", exact: true }),
  ).toBeVisible()
})

test("an upload_draft device token is restricted to private resumable uploads until revoked", async ({
  page,
  request,
  loopback,
}) => {
  const { path, redirectUri, codeVerifier, state } = handoff(
    loopback,
    "upload_draft",
  )
  await signIn(page)
  await page.goto(path)
  await expect(
    page.getByRole("heading", { name: "Allow private uploads" }),
  ).toBeVisible()
  await expect(page.getByText(/upload drafts as alice\?/)).toBeVisible()
  await page.getByRole("button", { name: "Allow uploads" }).click()
  await page.waitForURL(redirectUri + "?**")
  const callback = new URL(page.url()).searchParams
  expect(callback.get("state")).toBe(state)

  const token = await request.post("/api/v1/auth/device/token", {
    data: {
      code: callback.get("code"),
      codeVerifier,
      redirectUri,
      deviceName: "Rune uploader",
    },
  })
  expect(token.status()).toBe(200)
  const credentials: DeviceSession = await token.json()
  expect(credentials.scope).toBe("upload_draft")

  const headers = { Authorization: "Bearer " + credentials.sessionToken }
  const statusRes = await request.get("/api/v1/auth/device/session", {
    headers,
  })
  expect(statusRes.status()).toBe(200)
  const status: DeviceSessionStatus = await statusRes.json()
  expect(status.scope).toBe("upload_draft")
  expect(status.user.username).toBe("alice")
  expect((await request.get("/api/v1/me", { headers })).status()).toBe(401)

  // Public privacy is rejected for upload_draft tokens.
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

  // Settings displays the Uploads only badge and revoking invalidates the token.
  await page.goto("/settings/account")
  const device = page.getByText("Rune uploader", { exact: true })
  await expect(device).toBeVisible()
  await expect(page.getByText("Uploads only", { exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Sign out this session" }).click()
  await page.getByRole("button", { name: "Sign out", exact: true }).click()
  await expect(device).toHaveCount(0)
  expect(
    (await request.get("/api/v1/auth/device/session", { headers })).status(),
  ).toBe(401)
})
