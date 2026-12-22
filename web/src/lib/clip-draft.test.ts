import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import solidPlugin from "@solidjs/vite-plugin"
import type * as SolidModule from "solid-js"
import { createServer, type ViteDevServer } from "vite"

import type * as DraftModule from "@/components/clip-editor/use-clip-metadata-draft"
import type * as ScreenshotEditModule from "@/components/media/screenshot-edit"
import type { ClipMetadata } from "@/lib/clip-fields"
import type * as ContractsModule from "@/lib/contracts"
import type * as TextLengthModule from "@/lib/text-length"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let solid: typeof SolidModule
let draftMod: typeof DraftModule
let screenshots: typeof ScreenshotEditModule
let contracts: typeof ContractsModule
let text: typeof TextLengthModule

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    plugins: [solidPlugin()],
    resolve: { alias: { "@": srcDir }, conditions: ["browser"] },
    ssr: {
      noExternal: ["solid-js", "@solidjs/router", "@solidjs/web"],
      resolve: { conditions: ["browser"] },
    },
    server: { middlewareMode: true, ws: false },
  })
  const load = (file: string) => server.ssrLoadModule(join(srcDir, file))
  // SAFETY: ssrLoadModule returns the evaluated module namespace for this exact module.
  solid = (await server.ssrLoadModule("solid-js")) as typeof SolidModule
  // SAFETY: as above, for this exact file.
  draftMod = (await load(
    "components/clip-editor/use-clip-metadata-draft.ts",
  )) as typeof DraftModule
  // SAFETY: as above, for this exact file.
  screenshots = (await load(
    "components/media/screenshot-edit.ts",
  )) as typeof ScreenshotEditModule
  // SAFETY: as above, for this exact file.
  contracts = (await load("lib/contracts.ts")) as typeof ContractsModule
  // SAFETY: as above, for this exact file.
  text = (await load("lib/text-length.ts")) as typeof TextLengthModule
})

after(async () => {
  await server.close()
})

const saved: ClipMetadata = {
  title: "Opening round",
  description: "",
  game: null,
  mentions: [],
  tags: [],
}

function withDraft(
  test: (
    draft: DraftModule.ClipMetadataDraft,
    setRow: (row: ClipMetadata) => void,
  ) => void,
) {
  const [row, setRow] = solid.createSignal(saved)
  const { draft, dispose } = solid.createRoot((dispose) => ({
    draft: draftMod.useClipMetadataDraft(row),
    dispose,
  }))
  solid.flush()
  test(draft, (next) => {
    setRow(next)
    solid.flush()
  })
  dispose()
}

describe("useClipMetadataDraft", () => {
  it("counts the title and description limits in code points", () => {
    withDraft((draft) => {
      draft.setTitle("🎮".repeat(100))
      draft.setDescription("🎮".repeat(2000))
      solid.flush()
      assert.equal(draft.invalid(), false)
      draft.setTitle("🎮".repeat(101))
      draft.setDescription("🎮".repeat(2001))
      solid.flush()
      assert.ok(draft.errors().title)
      assert.ok(draft.errors().description)
    })
  })

  it("treats a cleared title as an edit that can't be saved", () => {
    withDraft((draft) => {
      draft.setTitle("  ")
      solid.flush()
      assert.equal(draft.dirty(), true)
      assert.equal(draft.invalid(), true)
    })
  })

  it("keeps edits when the row changes, and follows it elsewhere", () => {
    withDraft((draft, setRow) => {
      draft.setTitle("Final round")
      setRow({ ...saved, title: "Renamed", description: "From elsewhere" })
      assert.equal(draft.title(), "Final round")
      assert.equal(draft.description(), "From elsewhere")
      assert.deepEqual(draft.changes(), { title: "Final round" })
    })
  })

  it("follows the row again after a save, except where typing went on", () => {
    withDraft((draft, setRow) => {
      draft.setTitle("Final round")
      draft.setDescription("First")
      solid.flush()
      const finish = draft.startSave()
      draft.setDescription("Second")
      solid.flush()
      finish()
      solid.flush()
      assert.equal(draft.title(), "Final round")
      setRow({ ...saved, title: "Final round", description: "First" })
      assert.deepEqual(draft.changes(), { description: "Second" })
      setRow({ ...saved, title: "Renamed later", description: "First" })
      assert.equal(draft.title(), "Renamed later")
      assert.deepEqual(draft.changes(), { description: "Second" })
    })
  })
})

describe("truncateCodePoints", () => {
  it("never splits a character", () => {
    assert.equal(text.truncateCodePoints("a🎮🎮", 2), "a🎮")
    assert.equal(text.truncateCodePoints("a🎮", 2), "a🎮")
    assert.equal(text.codePointLength("a🎮"), 2)
  })
})

describe("sanitizeTag", () => {
  it("cuts at whole characters", () => {
    // A letter outside the basic plane takes two UTF-16 units.
    assert.equal(contracts.sanitizeTag("𐐨".repeat(60)), "𐐨".repeat(50))
  })
})

describe("isNeutralScreenshotEdit", () => {
  it("tells an edit that changes nothing from one that does", () => {
    const { DEFAULT_SCREENSHOT_EDIT: original, isNeutralScreenshotEdit } =
      screenshots
    assert.equal(isNeutralScreenshotEdit(original), true)
    assert.equal(
      isNeutralScreenshotEdit({ ...original, crop: { ...original.crop } }),
      true,
    )
    assert.equal(isNeutralScreenshotEdit({ ...original, flipX: true }), false)
    assert.equal(isNeutralScreenshotEdit({ ...original, rotation: 90 }), false)
    assert.equal(
      isNeutralScreenshotEdit({
        ...original,
        crop: { ...original.crop, width: 0.5 },
      }),
      false,
    )
  })
})
