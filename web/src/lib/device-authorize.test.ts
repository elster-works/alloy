import assert from "node:assert/strict"
import { after, before, describe, it } from "node:test"

import type * as DeviceAuthorizeModule from "@/lib/device-authorize"
import type * as LoginRedirectModule from "@/lib/login-redirect"

import { createTestVite, type TestVite } from "./test-vite.ts"

let vite: TestVite
let deviceMod: typeof DeviceAuthorizeModule
let redirectMod: typeof LoginRedirectModule

before(async () => {
  vite = await createTestVite()
  deviceMod = await vite.load<typeof DeviceAuthorizeModule>(
    "@/lib/device-authorize.ts",
  )
  redirectMod = await vite.load<typeof LoginRedirectModule>(
    "@/lib/login-redirect.ts",
  )
})

after(() => vite.close())

function consentPath(changes: Record<string, string> = {}): string {
  return (
    "/device/authorize?" +
    new URLSearchParams({
      redirect_uri: "http://127.0.0.1:4321/callback",
      state: "state",
      code_challenge: "a".repeat(43),
      code_challenge_method: "S256",
      scope: "clips:read",
      device_name: "Test laptop",
      ...changes,
    })
  )
}

describe("sanitizeLoginRedirect", () => {
  it("passes same-origin paths unchanged", () => {
    for (const path of ["/", "/library?sort=oldest#x", consentPath()])
      assert.equal(redirectMod.sanitizeLoginRedirect(path), path)
  })

  it("drops anything that can resolve to another origin", () => {
    for (const target of [
      undefined,
      "",
      "library",
      "https://evil.example/",
      "//evil.example",
      "/\\evil.example",
      "/\t/evil.example",
      "/\r\n\\evil.example",
    ])
      assert.equal(
        redirectMod.sanitizeLoginRedirect(target),
        null,
        String(target),
      )
  })
})

describe("deviceHandoff", () => {
  it("returns the consent page for a valid request", () => {
    assert.equal(deviceMod.deviceHandoff(consentPath()), consentPath())
  })

  it("rebuilds the request without anything it doesn't know", () => {
    const target = consentPath({
      welcome: "true",
      next: "https://evil.example",
    })
    assert.equal(deviceMod.deviceHandoff(target), consentPath())
  })

  it("rejects other pages, other origins and invalid requests", () => {
    for (const target of [
      undefined,
      "/library",
      `https://evil.example${consentPath()}`,
      `/${consentPath()}`,
      "/device/authorize",
      consentPath({ redirect_uri: "https://evil.example/callback" }),
      consentPath({ scope: "everything" }),
      consentPath({ code_challenge_method: "plain" }),
    ])
      assert.equal(deviceMod.deviceHandoff(target), undefined, String(target))
  })

  it("counts the device name in code points", () => {
    const name = "\u{1F3AE}".repeat(256)
    assert.equal(
      deviceMod.deviceHandoff(consentPath({ device_name: name })),
      consentPath({ device_name: name }),
    )
    assert.equal(
      deviceMod.deviceHandoff(consentPath({ device_name: `${name}a` })),
      undefined,
    )
  })
})
