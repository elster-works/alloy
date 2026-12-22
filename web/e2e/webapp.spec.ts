import { readFileSync } from "node:fs"
import { join } from "node:path"

import {
  expect,
  test,
  type Locator,
  type Page,
  type Route,
} from "@playwright/test"

import type {
  AdminGame,
  AdminWebhookList,
  Clip,
  ClipPage,
  CreateClipResponse,
  NewRecoveryKey,
  PublicAuthConfig,
  Session,
  UserProfile,
  UserRelationship,
} from "../src/api/schema.gen"

const EMOJI = "\u{1F3AE}"

async function signIn(page: Page) {
  const value = process.env.FUNKBILD_E2E_SESSION
  const url = process.env.FUNKBILD_E2E_URL
  if (!value || !url)
    throw new Error("Run pnpm test:e2e from the repository root")
  await page.context().addCookies([
    { name: "funkbild_session", value, httpOnly: true, url },
    { name: "funkbild_is_authenticated", value: "true", url },
  ])
}

/** Uploads a file as alice and waits until it is ready. */
async function createClip(
  page: Page,
  title: string,
  options: {
    video?: boolean
    gameId?: string
    privacy?: Clip["privacy"]
  } = {},
): Promise<Clip> {
  const inputs = process.env.FUNKBILD_E2E_INPUTS
  if (!inputs) throw new Error("Missing media fixtures")
  const file = readFileSync(
    join(inputs, options.video ? "video.mp4" : "shot.png"),
  )
  const created = await page.request.post("/api/v1/clips", {
    data: {
      title,
      contentType: options.video ? "video/mp4" : "image/png",
      sizeBytes: file.length,
      privacy: options.privacy ?? "public",
      gameId: options.gameId ?? null,
    },
  })
  expect(created.status()).toBe(201)
  const { clipId }: CreateClipResponse = await created.json()
  const upload = `/api/v1/clips/${clipId}`
  const part = await page.request.put(`${upload}/upload/parts/1`, {
    headers: { "Content-Type": "application/octet-stream" },
    data: file,
  })
  expect(part.status()).toBe(204)
  expect((await page.request.post(`${upload}/upload/complete`)).ok()).toBe(true)
  expect((await page.request.post(`${upload}/finalize`)).ok()).toBe(true)

  let clip: Clip | undefined
  await expect(async () => {
    clip = await (await page.request.get(upload)).json()
    expect(clip).toMatchObject({ status: "ready", encodeActive: false })
  }).toPass({ timeout: 20_000 })
  if (!clip) throw new Error("The clip was never read")
  return clip
}

async function createGame(page: Page, name: string): Promise<AdminGame> {
  const response = await page.request.post("/api/v1/admin/games", {
    multipart: { name },
  })
  expect(response.status()).toBe(201)
  return response.json()
}

/** Loads the app with a changed public config. */
async function stubPublicConfig(
  page: Page,
  changes: Partial<PublicAuthConfig>,
) {
  await page.addInitScript(() => {
    // The server inlines the config into the page. Read-only, the name stays
    // empty and the app asks the API instead.
    Object.defineProperty(globalThis, "__FUNKBILD_PUBLIC_CONFIG__", {
      value: undefined,
    })
  })
  await page.route("**/api/v1/instance/auth", async (route) => {
    const config: PublicAuthConfig = await (await route.fetch()).json()
    await route.fulfill({ json: { ...config, ...changes } })
  })
}

test.describe("admin forms", () => {
  test.beforeEach(({ page }) => signIn(page))

  test("start every new permission group from a clean draft", async ({
    page,
  }) => {
    // The claim mapping only shows while single sign-on is on.
    await stubPublicConfig(page, {
      oidc: { displayName: "Example ID", allowSignUp: true },
    })
    await page.goto("/settings/admin/groups")
    const create = page.getByRole("button", { name: "Create group" })
    const dialog = page.getByRole("dialog", { name: "Create permission group" })
    const name = dialog.getByRole("textbox", { name: "Name" })
    const slug = dialog.getByRole("textbox", { name: "Slug" })
    const standard = dialog.getByRole("switch", {
      name: "Default for new users",
    })
    const quota = dialog.getByRole("combobox", { name: "Storage quota" })
    const amount = dialog.getByRole("spinbutton", { name: "Storage quota GiB" })
    const claim = dialog.getByRole("textbox", { name: "Single sign-on group" })
    const permission = dialog.getByRole("checkbox", { name: /Delete clips/ })

    const fill = async (value: string) => {
      await create.click()
      await name.fill(value)
      await slug.fill(value.toLowerCase().replaceAll(" ", "-"))
      await standard.click()
      await permission.click()
      await quota.click()
      await page.getByRole("option", { name: "Custom limit" }).click()
      await amount.fill("5")
      await claim.fill("streamers")
    }
    const expectClean = async () => {
      await create.click()
      await expect(name).toHaveValue("")
      await expect(slug).toHaveValue("")
      await expect(standard).not.toBeChecked()
      await expect(permission).not.toBeChecked()
      await expect(quota).toHaveText("Inherit default")
      await expect(amount).toHaveCount(0)
      await expect(claim).toHaveValue("")
      await page.keyboard.press("Escape")
      await expect(dialog).toHaveCount(0)
    }

    await fill("Streamers")
    await dialog.getByRole("button", { name: "Save" }).click()
    await expect(dialog).toHaveCount(0)
    await expectClean()

    await fill("Never saved")
    await page.keyboard.press("Escape")
    await expect(dialog).toHaveCount(0)
    await expectClean()
  })

  test("give every settings control an accessible name", async ({ page }) => {
    const webhooks: AdminWebhookList = {
      items: [
        {
          id: "00000000-0000-4000-8000-000000000001",
          name: "Announcements",
          provider: "generic",
          url: "https://example.com/…",
          enabled: false,
          secretSet: true,
          lastDeliveryAt: null,
          lastDeliveryStatus: null,
          lastDeliveryError: null,
          consecutiveFailures: 0,
          createdAt: "2026-01-01T00:00:00Z",
          updatedAt: "2026-01-01T00:00:00Z",
        },
      ],
    }
    await page.route("**/api/v1/admin/webhooks", (route) =>
      route.fulfill({ json: webhooks }),
    )
    // Role lines of an aria snapshot carry the name in quotes.
    const unnamed =
      /^\s*- (?:button|checkbox|combobox|radio|searchbox|slider|spinbutton|switch|textbox)\b(?! ")/
    const expectNames = async (dialog: Locator, where: string) => {
      await expect(dialog.getByRole("heading").first()).toBeVisible()
      await expect(dialog.getByRole("status")).toHaveCount(0)
      const snapshot = await dialog.ariaSnapshot()
      expect(
        snapshot.split("\n").filter((line) => unnamed.test(line)),
        where,
      ).toEqual([])
    }

    const settings = page.getByRole("dialog", { name: "Settings" })
    for (const section of [
      "profile",
      "account",
      "appearance",
      "storage",
      "admin/branding",
      "admin/authentication",
      "admin/upload-limits",
      "admin/transcoding",
      "admin/game-suggestions",
      "admin/users",
      "admin/groups",
      "admin/games",
      "admin/webhooks",
    ]) {
      await page.goto(`/settings/${section}`)
      await expectNames(settings, section)
    }
    await expect(
      settings.getByRole("switch", { name: "Enable Announcements" }),
    ).toBeVisible()

    for (const [section, button, title] of [
      ["groups", "Create group", "Create permission group"],
      ["games", "Add game", "New custom game"],
      ["webhooks", "Add webhook", "New webhook"],
    ] as const) {
      await page.goto(`/settings/admin/${section}`)
      await settings.getByRole("button", { name: button }).click()
      await expectNames(page.getByRole("dialog", { name: title }), title)
    }

    // The amount only shows for a custom limit.
    await page.goto("/settings/admin/users")
    await settings.getByRole("button", { name: "User actions" }).first().click()
    await page.getByRole("menuitem", { name: "Edit user" }).click()
    const user = page.getByRole("dialog", { name: "Edit user" })
    await user.getByRole("combobox", { name: "Storage quota override" }).click()
    await page.getByRole("option", { name: "Custom limit" }).click()
    await expect(
      user.getByRole("spinbutton", { name: "Storage quota override GiB" }),
    ).toBeVisible()
    await expectNames(user, "Edit user")
  })

  test("count names in characters instead of UTF-16 units", async ({
    page,
  }) => {
    await page.goto("/settings/account")
    await page.getByRole("button", { name: "Create token" }).click()
    const dialog = page.getByRole("dialog", { name: "Create API token" })
    const name = dialog.getByRole("textbox", { name: "Name" })
    const submit = dialog.getByRole("button", { name: "Create token" })
    await dialog.getByRole("checkbox").first().check()

    await name.fill(EMOJI.repeat(65))
    await expect(
      dialog.getByText("Use at most 64 characters.", { exact: true }),
    ).toBeVisible()
    await expect(submit).toBeDisabled()

    await name.fill(EMOJI.repeat(40))
    await expect(name).toHaveValue(EMOJI.repeat(40))
    await expect(submit).toBeEnabled()
    // Only the request matters: a test database that isn't UTF-8 counts
    // bytes in its own length check.
    await page.route("**/api/v1/me/tokens", (route) => route.abort())
    const request = page.waitForRequest("**/api/v1/me/tokens")
    await submit.click()
    expect((await request).postDataJSON()).toMatchObject({
      name: EMOJI.repeat(40),
    })
  })

  test("warn before a changed default quota is saved", async ({ page }) => {
    await page.goto("/settings/admin/upload-limits")
    const quota = page.getByRole("spinbutton", {
      name: "Default storage quota (GiB)",
    })
    const warning = page.getByRole("alert").filter({
      hasText: "at once to every account without its own or a group quota",
    })
    const lifetime = page.getByRole("spinbutton", {
      name: "Upload link lifetime (minutes)",
    })
    const before = await quota.inputValue()

    await lifetime.fill("90")
    await expect(warning).toHaveCount(0)
    await quota.fill("250")
    await expect(warning).toBeVisible()
    await quota.fill("-1")
    await expect(warning).toHaveCount(0)
    await expect(quota).toHaveAttribute("aria-invalid", "true")
    await expect(lifetime).not.toHaveAttribute("aria-invalid", "true")
    await quota.fill(before)
    await expect(warning).toHaveCount(0)
  })

  /** Renames a game in the settings, which open over the current page. */
  async function renameGame(page: Page, before: string, after: string) {
    await page.getByRole("button", { name: /Open account menu/ }).click()
    await page.getByRole("menuitem", { name: "Settings" }).click()
    await page.getByRole("button", { name: "Games", exact: true }).click()
    await page.getByRole("textbox", { name: "Search games" }).fill(before)
    await page.getByRole("button", { name: "Edit game" }).click()
    const dialog = page.getByRole("dialog", { name: "Edit game" })
    await dialog.getByRole("textbox", { name: "Name" }).fill(after)
    await dialog
      .getByRole("textbox", { name: "Slug" })
      .fill(after.toLowerCase().replaceAll(" ", "-"))
    await dialog.getByRole("button", { name: "Save" }).click()
    await expect(dialog).toHaveCount(0)
    await page.getByRole("button", { name: "Close settings" }).click()
  }

  test("a renamed game reaches the feed that stayed open", async ({ page }) => {
    const game = await createGame(page, "Old name")
    const clip = await createClip(page, "Renamed game clip", {
      gameId: game.id,
    })
    await page.goto("/screenshots")
    const main = page.getByRole("main")
    const card = main.getByRole("link", {
      name: `Open screenshot: ${clip.title}`,
    })
    await expect(card).toHaveAttribute("href", /\/games\/old-name\/clips\//)
    await expect(
      main.getByRole("link", { name: "Old name" }).first(),
    ).toBeVisible()

    // Settings opens over the feed, which stays mounted.
    await renameGame(page, "Old name", "New name")

    await expect(card).toHaveAttribute("href", /\/games\/new-name\/clips\//)
    await expect(main.getByText("Old name", { exact: true })).toHaveCount(0)
    await expect(
      main.getByRole("link", { name: "New name" }).first(),
    ).toBeVisible()
  })

  test("a renamed game's own page moves to its new address", async ({
    page,
  }) => {
    const game = await createGame(page, "Moving game")
    const clip = await createClip(page, "Moving game clip", {
      gameId: game.id,
    })
    // Read this feed first, so going back shows it from the cache.
    await page.goto("/screenshots")
    const main = page.getByRole("main")
    const card = main.getByRole("link", {
      name: `Open screenshot: ${clip.title}`,
    })
    await expect(card).toHaveAttribute("href", /\/games\/moving-game\/clips\//)
    await main.locator('a[href="/games/moving-game"]').first().click()
    await expect(page).toHaveURL(/\/games\/moving-game$/)
    await expect(
      main.getByRole("heading", { name: "Moving game", exact: true }),
    ).toBeVisible()

    await renameGame(page, "Moving game", "Moved game")
    await expect(page).toHaveURL(/\/games\/moved-game$/)
    await expect(
      main.getByRole("heading", { name: "Moved game", exact: true }),
    ).toBeVisible()
    await expect(page.getByText("Game not found")).toHaveCount(0)

    // Settings left an entry with the old address behind.
    await page.goBack()
    await expect(page).toHaveURL(/\/games\/moved-game$/)
    await expect(
      main.getByRole("heading", { name: "Moved game", exact: true }),
    ).toBeVisible()
    await page.goBack()
    await expect(page).toHaveURL(/\/screenshots$/)
    await expect(card).toHaveAttribute("href", /\/games\/moved-game\/clips\//)
    await expect(main.getByText("Moving game", { exact: true })).toHaveCount(0)

    // Closing a clip goes back in history. From a tab's first entry that goes
    // nowhere, and the page shows under the clip's address. A rename must not
    // take it away.
    const tab = await page.context().newPage()
    const address = `/games/moved-game/clips/${clip.id}`
    await tab.evaluate(
      (url) => location.replace(url),
      new URL(address, page.url()).href,
    )
    await tab.waitForURL(address)
    await tab.goto("/games")
    await tab.goBack()
    const viewer = tab.getByRole("dialog")
    await expect(viewer).toBeVisible()
    await viewer.getByRole("button", { name: "Close" }).click()
    const heading = (name: string) =>
      tab.getByRole("main").getByRole("heading", { name, exact: true })
    await expect(heading("Moved game")).toBeVisible()
    await expect(tab).toHaveURL(/\/games\/moved-game\/clips\//)
    await renameGame(tab, "Moved game", "Moved again")
    await expect(tab).toHaveURL(/\/games\/moved-again\/clips\//)
    await expect(heading("Moved again")).toBeVisible()
  })
})

test.describe("device sign-in", () => {
  const consent =
    "/device/authorize?" +
    new URLSearchParams({
      redirect_uri: "http://127.0.0.1:4321/callback",
      state: "browser-state",
      code_challenge: "a".repeat(43),
      code_challenge_method: "S256",
      scope: "clips:read",
      device_name: "Test laptop",
    })

  /**
   * Signs up or recovers without an authenticator: the ceremony is stubbed,
   * and the server's last answer is replaced by alice's real session.
   */
  async function stubPasskeys(
    page: Page,
    changes: Partial<PublicAuthConfig> = {},
  ) {
    await page.addInitScript(() => {
      navigator.credentials.create = async () =>
        Object.create(PublicKeyCredential.prototype, {
          toJSON: { value: () => ({ id: "stub" }) },
        })
    })
    await stubPublicConfig(page, { openRegistrations: true, ...changes })
    const options = (route: Route) =>
      route.fulfill({
        json: {
          challengeId: "challenge",
          options: {
            challenge: "AAAA",
            rp: { name: "Funkbild" },
            user: { id: "AAAA", name: "alice", displayName: "alice" },
            pubKeyCredParams: [{ type: "public-key", alg: -7 }],
          },
        },
      })
    await page.route("**/api/v1/auth/passkey/sign-up/options", options)
    await page.route("**/api/v1/auth/recovery/options", options)
  }

  async function realSession(page: Page): Promise<Session> {
    await signIn(page)
    return (await page.request.get("/api/v1/auth/session")).json()
  }

  test("passkey sign-up shows the recovery key, then returns to consent", async ({
    page,
  }) => {
    await stubPasskeys(page)
    await page.route("**/api/v1/auth/passkey/sign-up/verify", async (route) =>
      route.fulfill({ json: await realSession(page) }),
    )
    await page.goto(consent)
    await page.getByRole("link", { name: "Create account" }).click()
    await expect(page).toHaveURL(/\/sign-up\?redirect=/)
    await page.getByRole("textbox", { name: "Username" }).fill("newcomer")
    await page
      .getByRole("button", { name: "Create account with passkey" })
      .click()

    await expect(
      page.getByRole("heading", { name: "Save your recovery key" }),
    ).toBeVisible()
    await page.getByRole("button", { name: "I've saved it" }).click()
    await expect(
      page.getByRole("heading", { name: "Authorize Test laptop" }),
    ).toBeVisible()
    await expect(page).toHaveURL(consent)
  })

  test("account recovery shows the new key, then returns to consent", async ({
    page,
  }) => {
    await stubPasskeys(page)
    const recoveryKey: NewRecoveryKey = {
      recoveryKey: "AAAA-BBBB-CCCC-DDDD",
      createdAt: new Date().toISOString(),
    }
    let answer = () => {}
    const answered = new Promise<void>((resolve) => (answer = resolve))
    await page.route("**/api/v1/auth/recovery/verify", async (route) => {
      await answered
      await route.fulfill({
        json: { session: await realSession(page), recoveryKey },
      })
    })
    await page.goto(consent)
    await page.getByRole("link", { name: "Lost your passkey?" }).click()
    // The way back keeps the request too.
    await page.getByRole("link", { name: "Back to sign in" }).click()
    await page.getByRole("link", { name: "Lost your passkey?" }).click()
    await page.getByRole("textbox", { name: "Username" }).fill("alice")
    await page.getByRole("textbox", { name: "Recovery key" }).fill("AAAA-BBBB")
    await page
      .getByRole("button", { name: "Create passkey and sign in" })
      .click()
    // Whoever left now would never see the new key.
    await expect(page.getByText("Waiting for authenticator…")).toBeVisible()
    await expect(
      page.getByRole("link", { name: "Back to sign in" }),
    ).toHaveCount(0)
    await page.getByRole("banner").getByRole("link").click()
    await page.evaluate(() => history.back())
    await expect(page.getByText("Waiting for authenticator…")).toBeVisible()
    await expect(page).toHaveURL(/\/recover\?/)
    answer()

    await expect(
      page.getByRole("heading", { name: "Save your new recovery key" }),
    ).toBeVisible()
    await page.getByRole("button", { name: "I've saved it" }).click()
    await expect(
      page.getByRole("heading", { name: "Authorize Test laptop" }),
    ).toBeVisible()
    await expect(page).toHaveURL(consent)
  })

  test("single sign-on from the sign-up page returns to consent", async ({
    page,
  }) => {
    await stubPasskeys(page, {
      oidc: { displayName: "Example ID", allowSignUp: true },
    })
    const started = page.waitForRequest("**/api/v1/auth/oauth/sign-in")
    await page.route("**/api/v1/auth/oauth/sign-in", (route) =>
      route.fulfill({ status: 503, json: {} }),
    )
    await page.goto(consent)
    await page.getByRole("link", { name: "Create account" }).click()
    await page.getByRole("button", { name: /Example ID/ }).click()
    expect((await started).postDataJSON()).toEqual({
      callbackURL: new URL(consent, page.url()).toString(),
    })
  })

  test("sign-up and recovery only pass on a valid device request", async ({
    page,
  }) => {
    await stubPasskeys(page)
    for (const target of [
      "//evil.example/device/authorize",
      consent.replace("127.0.0.1", "evil.example"),
      "/library",
    ]) {
      const redirect = new URLSearchParams({ redirect: target })
      await page.goto(`/sign-up?${redirect}`)
      await expect(
        page.getByRole("link", { name: "Sign in", exact: true }),
      ).toHaveAttribute("href", "/login")
      await page.goto(`/recover?${redirect}`)
      await expect(
        page.getByRole("link", { name: "Back to sign in" }),
      ).toHaveAttribute("href", "/login")
    }
  })
})

test.describe("profiles", () => {
  test.beforeEach(({ page }) => signIn(page))

  const postsCount = async (page: Page) =>
    Number(
      (
        await page
          .getByRole("navigation", { name: "Profile sections" })
          .getByRole("link", { name: /^Posts/ })
          .innerText()
      ).replace(/\D/g, ""),
    )

  test("counts and games follow a deletion and a move", async ({ page }) => {
    const first = await createGame(page, "Count game one")
    await createGame(page, "Count game two")
    await createClip(page, "Counted and moved", { gameId: first.id })
    await createClip(page, "Counted and deleted")

    await page.goto("/u/alice/games")
    const main = page.getByRole("main")
    const game = (name: string) =>
      main.getByRole("link", { name: `Show clips for ${name}` })
    await expect(game("Count game one")).toBeVisible()
    await expect(game("Count game two")).toHaveCount(0)
    const before = await postsCount(page)

    await page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: "Library" })
      .click()
    await page.getByRole("button", { name: "Select", exact: true }).click()
    await page
      .getByRole("checkbox", { name: "Select Counted and deleted" })
      .click()
    await page
      .getByRole("toolbar", { name: "Selected clips" })
      .getByRole("button", { name: "Delete" })
      .click()
    await page.getByRole("button", { name: "Delete clips" }).click()
    const moved = page.getByRole("button", { name: "Edit Counted and moved" })
    await moved.click()
    await page.getByRole("button", { name: "Count game one" }).click()
    await page
      .getByRole("combobox", { name: "Game", exact: true })
      .fill("Count game two")
    await page.getByRole("option", { name: "Count game two" }).click()
    await page.getByRole("button", { name: "Save" }).click()
    await expect(page.getByRole("button", { name: "Post" })).toBeVisible()

    // Going back in history reads the router's cached answers.
    await page.goBack()
    await expect(moved).toBeVisible()
    await page.goBack()
    await expect(game("Count game two")).toBeVisible()
    await expect(game("Count game one")).toHaveCount(0)
    expect(await postsCount(page)).toBe(before - 1)
  })

  test("block and unblock from a profile", async ({ page }) => {
    const relation = { isSelf: false, isBlocked: false, isBlockedBy: false }
    const calls: string[] = []
    const profile: UserProfile = {
      user: {
        id: "00000000-0000-4000-8000-000000000001",
        username: "bob",
        displayName: "Bob",
        image: null,
        banner: null,
        createdAt: "2026-01-01T00:00:00Z",
        updatedAt: "2026-01-01T00:00:00Z",
      },
      counts: { clips: 0, screenshots: 0, games: 0 },
    }
    await page.route("**/api/v1/users/bob", (route) =>
      route.fulfill({ json: profile }),
    )
    await page.route("**/api/v1/users/bob/relationship", (route) => {
      calls.push("relationship")
      const json: UserRelationship = {
        viewer: relation,
        counts: profile.counts,
      }
      return route.fulfill({ json })
    })
    await page.route(/\/api\/v1\/users\/bob\/(clips|games)/, (route) =>
      route.fulfill({ json: { items: [], nextCursor: null } }),
    )
    let fail = true
    await page.route("**/api/v1/users/bob/block", (route) => {
      const method = route.request().method()
      if (method === "PUT" && fail) {
        fail = false
        return route.fulfill({ status: 503, json: {} })
      }
      calls.push(method)
      relation.isBlocked = method === "PUT"
      return route.fulfill({ status: 204 })
    })

    await page.goto("/u/bob/all")
    const main = page.getByRole("main")
    await main.getByRole("button", { name: "Block", exact: true }).click()
    const confirm = page.getByRole("alertdialog", { name: "Block @bob?" })
    await expect(confirm).toContainText("find each other when tagging people")
    await confirm.getByRole("button", { name: "Block", exact: true }).click()
    await expect(confirm.getByRole("alert")).toBeVisible()
    calls.length = 0
    await confirm.getByRole("button", { name: "Try again" }).click()

    // The open profile stays usable; the warning is for the next visit.
    await expect(page.getByRole("alertdialog")).toHaveCount(0)
    const unblock = main.getByRole("button", { name: "Unblock", exact: true })
    await expect(unblock).toBeFocused()
    await expect.poll(() => calls).toEqual(["PUT", "relationship"])
    await page.reload()
    await page
      .getByRole("alertdialog", { name: "Show this profile?" })
      .getByRole("button", { name: "Show profile" })
      .click()
    await unblock.click()
    await expect(
      main.getByRole("button", { name: "Block", exact: true }),
    ).toBeVisible()
    expect(calls).toContain("DELETE")
  })
})

test("player shortcuts work only while focus is inside the player", async ({
  page,
}) => {
  test.slow()
  await signIn(page)
  await createClip(page, "Shortcut clip A", { video: true })
  await createClip(page, "Shortcut clip B", { video: true })
  await page.goto("/u/alice/all")
  await page.getByRole("link", { name: "Open clip: Shortcut clip B" }).click()
  const dialog = page.getByRole("dialog")
  const player = dialog.getByRole("group", { name: "Video player" })
  const video = dialog.locator("video:visible")
  const paused = () =>
    video.evaluate((element: HTMLVideoElement) => element.paused)
  const muted = () =>
    video.evaluate((element: HTMLVideoElement) => element.muted)

  // Opening the viewer focuses its player.
  await expect(player).toBeFocused()
  await expect(video).toHaveJSProperty("videoWidth", 256)
  const wasMuted = await muted()
  await page.keyboard.press("m")
  await expect.poll(muted).toBe(!wasMuted)
  if (!(await paused())) await page.keyboard.press("k")
  await expect.poll(paused).toBe(true)

  // Any other control in the dialog keeps its keys and the focus.
  const close = dialog.getByRole("button", { name: "Close" })
  const share = dialog.getByRole("button", { name: "Share clip" })
  for (const control of [close, share]) {
    await control.focus()
    for (const key of ["m", "k", "5", "ArrowUp"]) await page.keyboard.press(key)
    await expect(control).toBeFocused()
    expect(await muted()).toBe(!wasMuted)
    expect(await paused()).toBe(true)
  }

  // Sliders inside the player share one set of keys.
  const seek = dialog.getByRole("slider", { name: "Seek" })
  const position = async () => Number(await seek.getAttribute("aria-valuenow"))
  await seek.focus()
  await page.keyboard.press("End")
  await expect
    .poll(position)
    .toBeCloseTo(Number(await seek.getAttribute("aria-valuemax")), 0)
  await page.keyboard.press("PageDown")
  await expect.poll(position).toBe(0)
  const volume = dialog.getByRole("slider", { name: "Volume" })
  await volume.focus()
  await page.keyboard.press("Home")
  await expect(volume).toHaveAttribute("aria-valuenow", "0")
  await page.keyboard.press("PageUp")
  await expect(volume).toHaveAttribute("aria-valuenow", "20")
  await page.keyboard.press("ArrowRight")
  await expect(volume).toHaveAttribute("aria-valuenow", "30")
  await page.keyboard.press("End")
  await expect(volume).toHaveAttribute("aria-valuenow", "100")

  // Stepping replaces the player, and the new one takes the focus back.
  await player.focus()
  await page.keyboard.press("ArrowRight")
  await expect(page).toHaveTitle("Shortcut clip A | Funkbild")
  await expect(player).toBeFocused()
})

test("player shortcuts work at once in a phone's viewer", async ({ page }) => {
  await signIn(page)
  await createClip(page, "Phone shortcut A", { video: true })
  await createClip(page, "Phone shortcut B", { video: true })
  await page.setViewportSize({ width: 800, height: 900 })
  await page.goto("/u/alice/all")
  await page.getByRole("link", { name: "Open clip: Phone shortcut B" }).click()
  const dialog = page.getByRole("dialog")
  const player = dialog.getByRole("group", { name: "Video player" })
  await expect(player).toBeFocused()
  const video = dialog.locator("video:visible").first()
  await expect(video).toHaveJSProperty("videoWidth", 256)
  const muted = () =>
    video.evaluate((element: HTMLVideoElement) => element.muted)
  const wasMuted = await muted()
  await page.keyboard.press("m")
  await expect.poll(muted).toBe(!wasMuted)

  await page.keyboard.press("ArrowRight")
  await expect(page).toHaveTitle("Phone shortcut A | Funkbild")
  await expect(player).toBeFocused()
})

test("trim keys belong to the focused control", async ({ page }) => {
  await signIn(page)
  const clip = await createClip(page, "Trim key clip", { video: true })
  await page.goto(`/library/clips/${clip.id}`)
  const play = page.getByRole("button", { name: "Play (Space)" })
  const pause = page.getByRole("button", { name: "Pause (Space)" })
  await expect(play).toBeVisible()

  // Space plays from the page itself, but not out of a text field.
  const title = page.getByRole("textbox", { name: "Title" })
  await title.press("End")
  await title.press("Space")
  await expect(title).toHaveValue("Trim key clip ")
  await expect(play).toBeVisible()
  await title.blur()
  await page.keyboard.press("Space")
  await expect(pause).toBeVisible()
  await page.keyboard.press("Space")
  await expect(play).toBeVisible()

  const start = page.getByRole("slider", { name: "Trim start" })
  const end = page.getByRole("slider", { name: "Trim end" })
  // The clip lasts three seconds and a cut keeps at least one.
  await start.focus()
  for (const [key, position] of [
    ["ArrowRight", "0:00.1"],
    ["PageUp", "0:01.1"],
    ["End", "0:02.0"],
    ["ArrowRight", "0:02.0"],
    ["Home", "0:00.0"],
  ] as const) {
    await page.keyboard.press(key)
    await expect(start).toHaveAttribute("aria-valuetext", position)
  }
  await end.focus()
  await page.keyboard.press("Home")
  await expect(end).toHaveAttribute("aria-valuetext", "0:01.0")
  await expect(end).toHaveAttribute("aria-valuemin", "1")
  await expect(play).toBeVisible()
})

test.describe("page titles", () => {
  test("follow pages, clips and settings, and come back", async ({ page }) => {
    await signIn(page)
    await page.goto("/")
    await expect(page).toHaveTitle("Clips | Funkbild")
    const nav = page.getByRole("navigation", { name: "Primary" })
    for (const name of ["Games", "Library", "Screenshots"]) {
      await nav.getByRole("link", { name, exact: true }).click()
      await expect(page).toHaveTitle(`${name} | Funkbild`)
    }
    await page.goBack()
    await expect(page).toHaveTitle("Library | Funkbild")
    await page.goForward()
    await expect(page).toHaveTitle("Screenshots | Funkbild")

    const card = page.getByRole("link", {
      name: "Open screenshot: Victory screen",
    })
    await card.click()
    await expect(page).toHaveTitle("Victory screen | Funkbild")
    await page.getByRole("button", { name: "Close", exact: true }).click()
    await expect(page).toHaveTitle("Screenshots | Funkbild")
    await card.click()
    await expect(page).toHaveTitle("Victory screen | Funkbild")
    await page.goBack()
    await expect(page).toHaveTitle("Screenshots | Funkbild")

    await page.getByRole("button", { name: /Open account menu/ }).click()
    await page.getByRole("menuitem", { name: "Settings" }).click()
    await expect(page).toHaveTitle(/^.+ · Settings \| Funkbild$/)
    await page.getByRole("button", { name: "Webhooks", exact: true }).click()
    await expect(page).toHaveTitle("Webhooks · Settings | Funkbild")
    await page.getByRole("button", { name: "Close settings" }).click()
    await expect(page).toHaveTitle("Screenshots | Funkbild")
  })

  test("name shared clips, profiles and missing pages", async ({ page }) => {
    const feed: ClipPage = await (
      await page.request.get("/api/v1/feed?filter=all&media=image")
    ).json()
    const clip = feed.items.find((row) => row.gameRef?.name === "Avalanche")
    if (!clip) throw new Error("Missing seeded screenshots")
    // Opened in a new tab, so closing the clip lands on its game.
    await page.goto("/")
    const [shared] = await Promise.all([
      page.context().waitForEvent("page"),
      page.evaluate(
        (url) => window.open(url, "_blank", "noopener"),
        `/games/${clip.gameRef?.slug}/clips/${clip.id}`,
      ),
    ])
    await expect(shared.getByRole("dialog")).toBeVisible()
    await expect(shared).toHaveTitle(`${clip.title} | Funkbild`)
    await shared.getByRole("button", { name: "Close", exact: true }).click()
    await expect(shared).toHaveTitle("Avalanche | Funkbild")
    await shared.close()

    for (const [path, title] of [
      ["/u/alice/all", "Posts · alice"],
      ["/u/alice/games", "Games · alice"],
      ["/tags/final_round", "#final_round"],
      ["/login", "Sign in"],
      ["/recover", "Get back into your account"],
      ["/games/no-such-game", "Game not found"],
      ["/u/nobody-here", "User not found"],
      ["/no/such/page", "Page not found"],
    ]) {
      await page.goto(path)
      await expect(page).toHaveTitle(`${title} | Funkbild`)
    }
  })

  test("follow a language change", async ({ page }) => {
    await signIn(page)
    await page.goto("/settings/account")
    await expect(page).toHaveTitle("Account · Settings | Funkbild")
    await page.getByRole("combobox", { name: "Language" }).click()
    await page.getByRole("option", { name: "Deutsch" }).click()
    await expect(page).toHaveTitle("Konto · Einstellungen | Funkbild")
    await page.goto("/games")
    await expect(page).toHaveTitle("Spiele | Funkbild")
  })
})
