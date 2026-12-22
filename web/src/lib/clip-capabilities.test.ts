import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type * as CapabilitiesModule from "@/lib/clip-capabilities"
import type * as FailureModule from "@/lib/clip-failure"

import type * as I18nModule from "../i18n"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let clipCapabilities: typeof CapabilitiesModule.clipCapabilities
let clipFailureText: typeof FailureModule.clipFailureText
let i18n: typeof I18nModule

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    resolve: { alias: { "@": srcDir } },
    server: { middlewareMode: true, ws: false },
  })
  // SAFETY: ssrLoadModule returns the evaluated module namespace for each of these exact files.
  clipCapabilities = (
    (await server.ssrLoadModule(
      join(srcDir, "lib/clip-capabilities.ts"),
    )) as typeof CapabilitiesModule
  ).clipCapabilities
  // SAFETY: as above.
  clipFailureText = (
    (await server.ssrLoadModule(
      join(srcDir, "lib/clip-failure.ts"),
    )) as typeof FailureModule
  ).clipFailureText
  // SAFETY: as above.
  i18n = (await server.ssrLoadModule(
    join(srcDir, "i18n/index.ts"),
  )) as typeof I18nModule
})

after(async () => {
  await server.close()
})

describe("clipCapabilities", () => {
  it("lets a draft-only account upload and nothing else", () => {
    assert.deepEqual(clipCapabilities(["clips:upload_draft"]), {
      read: false,
      upload: true,
      publish: false,
      edit: false,
      dismiss: false,
      delete: false,
    })
  })

  it("asks for a separate grant per queue action", () => {
    const uploader = clipCapabilities(["clips:read", "clips:upload"])
    assert.equal(uploader.upload && uploader.publish && uploader.read, true)
    assert.equal(uploader.edit || uploader.dismiss || uploader.delete, false)
    assert.equal(clipCapabilities(["clips:write"]).delete, false)
    assert.equal(clipCapabilities(["clips:delete"]).edit, false)
    // Moderation covers clips, not somebody's queue.
    const moderator = clipCapabilities(["clips:moderate"])
    assert.equal(moderator.edit && moderator.delete, true)
    assert.equal(moderator.dismiss || moderator.upload, false)
  })

  it("grants nothing to a signed-out visitor", () => {
    assert.ok(Object.values(clipCapabilities(undefined)).every((can) => !can))
  })
})

describe("clipFailureText", () => {
  it("translates the reasons the server stores", async () => {
    await i18n.loadLocaleCatalog("de")
    i18n.setClientLocale("de")
    assert.equal(
      clipFailureText("Storage quota exceeded"),
      "Speicherkontingent überschritten",
    )
    assert.equal(
      clipFailureText("Processed screenshot exceeds 12.5 MiB"),
      "Der verarbeitete Screenshot ist größer als 12.5 MiB",
    )
    assert.match(
      clipFailureText(
        "Media processing gave up after 3 attempts; the last one stopped without finishing",
      ) ?? "",
      /nach 3 Versuchen/,
    )
    // An encoder's own output has no translation, and stays readable.
    assert.equal(clipFailureText("exit status 187"), "exit status 187")
    assert.equal(clipFailureText(null), null)
    assert.equal(clipFailureText("  "), null)
  })
})
