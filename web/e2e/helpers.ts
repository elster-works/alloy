import { readFileSync } from "node:fs"
import { join } from "node:path"

import { expect, type Page, type Route } from "@playwright/test"

import type {
  AdminGame,
  Clip,
  CreateClipResponse,
  Permission,
  Session,
} from "../src/api/schema.gen"

/** Signs the browser context in as the seeded admin user (`alice`). */
export async function signIn(page: Page, extraUrls: readonly string[] = []) {
  const value = process.env.FUNKBILD_E2E_SESSION
  const url = process.env.FUNKBILD_E2E_URL
  if (!value || !url)
    throw new Error("Run pnpm test:e2e from the repository root")
  for (const target of [url, ...extraUrls]) {
    await page.context().addCookies([
      { name: "funkbild_session", value, httpOnly: true, url: target },
      { name: "funkbild_is_authenticated", value: "true", url: target },
    ])
  }
}

export function fixturePath(file: string): string {
  const inputs = process.env.FUNKBILD_E2E_INPUTS
  if (!inputs) throw new Error("Missing media fixtures")
  return join(inputs, file)
}

export async function mockPermissions(page: Page, permissions: Permission[]) {
  const session: Session = await (
    await page.request.get("/api/v1/auth/session")
  ).json()
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: { ...session, user: { ...session.user, permissions } },
    }),
  )
}

export const refuse =
  (status: number, code: string, message: string) => (route: Route) =>
    route.fulfill({ status, json: { error: { code, message } } })

/** Uploads a fixture clip as alice and waits until it is ready. */
export async function createClip(
  page: Page,
  title: string,
  options: {
    video?: boolean
    gameId?: string
    privacy?: Clip["privacy"]
  } = {},
): Promise<Clip> {
  const file = readFileSync(
    fixturePath(options.video ? "video.mp4" : "shot.png"),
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

export async function deleteClipQuietly(page: Page, id: string): Promise<void> {
  await page.request.delete(`/api/v1/clips/${id}`).catch(() => undefined)
}

export async function createGame(page: Page, name: string): Promise<AdminGame> {
  const response = await page.request.post("/api/v1/admin/games", {
    multipart: { name },
  })
  expect(response.status()).toBe(201)
  return response.json()
}

export async function deleteGameQuietly(page: Page, id: string): Promise<void> {
  await page.request.delete(`/api/v1/admin/games/${id}`).catch(() => undefined)
}
