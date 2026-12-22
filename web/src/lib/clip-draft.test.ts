import assert from "node:assert/strict"
import { after, before, describe, it } from "node:test"

import type * as SolidModule from "solid-js"

import type * as DraftModule from "@/components/clip-editor/use-clip-metadata-draft"
import type * as ScreenshotEditModule from "@/components/media/screenshot-edit"
import type { ClipMetadata } from "@/lib/clip-fields"
import type * as ContractsModule from "@/lib/contracts"
import type * as TextLengthModule from "@/lib/text-length"

import { createTestVite, type TestVite } from "./test-vite.ts"

let vite: TestVite
let solid: typeof SolidModule
let draftMod: typeof DraftModule
let screenshots: typeof ScreenshotEditModule
let contracts: typeof ContractsModule
let text: typeof TextLengthModule

before(async () => {
  vite = await createTestVite({ solidPlugin: true })
  solid = await vite.load<typeof SolidModule>("solid-js")
  draftMod = await vite.load<typeof DraftModule>(
    "@/components/clip-editor/use-clip-metadata-draft.ts",
  )
  screenshots = await vite.load<typeof ScreenshotEditModule>(
    "@/components/media/screenshot-edit.ts",
  )
  contracts = await vite.load<typeof ContractsModule>("@/lib/contracts.ts")
  text = await vite.load<typeof TextLengthModule>("@/lib/text-length.ts")
})

after(() => vite.close())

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
