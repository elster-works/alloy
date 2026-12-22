import { generateKeyPairSync, sign } from "node:crypto"
import { once } from "node:events"
import { createServer } from "node:http"

import { expect, test as base, type Page } from "@playwright/test"

import type {
  LinkedAccountList,
  ReplaceAdminOidcConfigRequest,
} from "../src/api/schema.gen"

/** The test server's PUBLIC_SERVER_URL, which providers redirect back to. */
const PUBLIC_URL = "http://localhost:2552"
const CLIENT = { clientId: "funkbild", clientSecret: "secret" }
const SUBJECT = "1000"

/**
 * Two OpenID providers on one port, one below /old and one below /new. Both
 * sign everyone in at once, as the same subject.
 */
const test = base.extend<{ provider: string }>({
  // The server listens on a random port, so only the browser can be told
  // where its public URL leads.
  launchOptions: [
    async ({ launchOptions }, use) => {
      const { host } = new URL(process.env.FUNKBILD_E2E_URL ?? "")
      const rule = `MAP ${new URL(PUBLIC_URL).host} ${host}`
      await use({ ...launchOptions, args: ["--host-resolver-rules=" + rule] })
    },
    { scope: "worker" },
  ],
  provider: async ({ baseURL }, use) => {
    if (!baseURL) throw new Error("Missing browser fixtures")
    const { publicKey, privateKey } = generateKeyPairSync("rsa", {
      modulusLength: 2048,
    })
    const encode = (value: unknown) =>
      Buffer.from(JSON.stringify(value)).toString("base64url")
    let nonce = ""
    const server = createServer((req, res) => {
      const url = new URL(req.url ?? "/", origin)
      const issuer = origin + "/" + url.pathname.split("/")[1]
      const json = (value: unknown) => {
        res.setHeader("Content-Type", "application/json")
        res.end(JSON.stringify(value))
      }
      switch (url.pathname.replace(/^\/(old|new)/, "")) {
        case "/.well-known/openid-configuration":
          return json({
            issuer,
            authorization_endpoint: issuer + "/authorize",
            token_endpoint: issuer + "/token",
            jwks_uri: issuer + "/jwks",
            id_token_signing_alg_values_supported: ["RS256"],
          })
        case "/jwks":
          return json({
            keys: [
              {
                ...publicKey.export({ format: "jwk" }),
                alg: "RS256",
                kid: "k",
              },
            ],
          })
        case "/authorize": {
          nonce = url.searchParams.get("nonce") ?? ""
          const back = new URL(url.searchParams.get("redirect_uri") ?? "")
          back.searchParams.set("code", "code")
          back.searchParams.set("state", url.searchParams.get("state") ?? "")
          return res.writeHead(302, { Location: back.href }).end()
        }
        case "/token": {
          const now = Math.floor(Date.now() / 1000)
          const input =
            encode({ alg: "RS256", kid: "k" }) +
            "." +
            encode({
              iss: issuer,
              aud: CLIENT.clientId,
              sub: SUBJECT,
              preferred_username: "alice" + url.pathname.split("/")[1],
              iat: now,
              exp: now + 300,
              nonce,
            })
          const signature = sign("sha256", Buffer.from(input), privateKey)
          return json({
            access_token: "access",
            token_type: "Bearer",
            id_token: input + "." + signature.toString("base64url"),
          })
        }
        default:
          return res.writeHead(404).end()
      }
    })
    server.listen(0, "127.0.0.1")
    await once(server, "listening")
    const address = server.address()
    if (!address || typeof address === "string") throw new Error("Missing port")
    const origin = "http://127.0.0.1:" + address.port
    try {
      await use(origin)
    } finally {
      server.close()
      server.closeAllConnections()
    }
  },
})

test.beforeEach(async ({ context, baseURL }) => {
  const session = process.env.FUNKBILD_E2E_SESSION
  if (!session || !baseURL)
    throw new Error("Run pnpm test:e2e from the repository root")
  for (const url of [baseURL, PUBLIC_URL]) {
    await context.addCookies([
      { name: "funkbild_session", value: session, httpOnly: true, url },
      { name: "funkbild_is_authenticated", value: "true", url },
    ])
  }
})

// The other specs share this server and account.
test.afterEach(async ({ page }) => {
  await saveProvider(page, {})
  const accounts: LinkedAccountList = await (
    await page.request.get("/api/v1/me/accounts")
  ).json()
  for (const { id } of accounts.items) {
    const response = await page.request.delete("/api/v1/me/accounts/" + id)
    expect(response.status()).toBe(204)
  }
})

async function saveProvider(page: Page, data: ReplaceAdminOidcConfigRequest) {
  const response = await page.request.put("/api/v1/admin/config/oidc", { data })
  expect(response.status()).toBe(200)
}

test("refuse to enable a provider without the openid scope", async ({
  page,
}) => {
  await page.goto("/settings/admin/authentication")
  await page.getByRole("button", { name: "Show", exact: true }).click()
  const scopes = page.getByRole("textbox", { name: "Scopes" })
  await page.getByRole("switch", { name: "Enabled", exact: true }).click()
  await page
    .getByRole("textbox", { name: "Issuer URL" })
    .fill("https://id.example.com")
  await page.getByRole("textbox", { name: "Client ID" }).fill(CLIENT.clientId)
  await page
    .getByRole("textbox", { name: "Client secret" })
    .fill(CLIENT.clientSecret)
  await scopes.fill("profile email")
  await page.getByRole("button", { name: "Save changes", exact: true }).click()
  await expect(
    page.getByText(/scopes: Include the "openid" scope/),
  ).toBeVisible()

  await scopes.fill("openid profile email")
  await page.getByRole("button", { name: "Try again", exact: true }).click()
  await expect(page.getByText("Changes saved.")).toBeVisible()
  await page.reload()
  await expect(
    page.getByRole("switch", { name: "Enabled", exact: true }),
  ).toBeChecked()
})

test("link the account again after the provider changes", async ({
  page,
  provider,
}) => {
  const settings = PUBLIC_URL + "/settings/account"
  const link = page.getByRole("button", { name: "Link", exact: true })
  const row = (text: string) =>
    page.getByRole("listitem").filter({ hasText: text })

  await saveProvider(page, {
    ...CLIENT,
    enabled: true,
    displayName: "Old login",
    issuerUrl: provider + "/old",
    fetchUserInfo: false,
  })
  await page.goto(settings)
  await link.click()
  await expect(row("Connected as aliceold")).toContainText("Old login")
  await expect(link).toHaveCount(0)

  // Same subject, other issuer: the old link signs nobody in now.
  await saveProvider(page, {
    ...CLIENT,
    enabled: true,
    displayName: "New login",
    issuerUrl: provider + "/new",
    fetchUserInfo: false,
  })
  await page.goto(settings)
  await expect(row("Connected as aliceold")).toContainText(
    "No longer configured",
  )
  await expect(row("Connected as aliceold")).not.toContainText("New login")
  await link.click()
  await expect(row("Connected as alicenew")).toContainText("New login")

  await row("Connected as aliceold")
    .getByRole("button", { name: "Unlink" })
    .click()
  await expect(row("Connected as aliceold")).toHaveCount(0)
  await expect(row("Connected as alicenew")).toBeVisible()
})
