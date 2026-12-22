import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type * as EditHistoryModule from "@/lib/edit-history"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let createEditHistory: typeof EditHistoryModule.createEditHistory

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    resolve: { alias: { "@": srcDir } },
    server: { middlewareMode: true, ws: false },
  })
  // SAFETY: ssrLoadModule returns the evaluated module namespace for this exact file.
  const module = (await server.ssrLoadModule(
    join(srcDir, "lib/edit-history.ts"),
  )) as typeof EditHistoryModule
  createEditHistory = module.createEditHistory
})

after(async () => {
  await server.close()
})

interface Row {
  id: string
  title: string
  privacy?: string
  game?: string
}

interface RowPage {
  items: Row[]
  nextCursor: string | null
}

function rows(...titles: string[]): RowPage {
  return {
    items: titles.map((title) => ({ id: title, title })),
    nextCursor: null,
  }
}

describe("createEditHistory", () => {
  it("replays the edits made since a page was requested", async () => {
    const history = createEditHistory<Row>()
    history.record({ id: "a", patch: { title: "before" } })
    let answer: ((page: RowPage) => void) | undefined
    const reading = history.read(
      () => new Promise<RowPage>((resolve) => (answer = resolve)),
    )
    // The server may have answered before this one arrived.
    history.record({ id: "b", remove: true })
    answer?.(rows("a", "b", "c"))
    const page = await reading
    assert.deepEqual(history.replay(page).items, rows("a", "c").items)

    history.record({ id: "a", patch: { title: "renamed", privacy: "public" } })
    history.record({ id: "a", patch: { privacy: "private" } })
    assert.deepEqual(history.replay(page), {
      items: [
        { id: "a", title: "renamed", privacy: "private" },
        { id: "c", title: "c" },
      ],
      nextCursor: null,
    })
    // A page read afterwards has them already, and later changes on top.
    const fresh = await history.read(async () => rows("a", "b"))
    assert.equal(history.replay(fresh), fresh)
    // Read while a deletion ran, so it is announced again afterwards.
    history.record({ id: "b", remove: true })
    assert.deepEqual(history.replay(fresh).items, rows("a").items)
  })

  it("applies updates that pick their items", async () => {
    const history = createEditHistory<Row>()
    const page = await history.read(async () => rows("a", "b"))
    history.record({ id: "a", patch: { game: "old" } })
    history.record({
      update: (row) => (row.game === "old" ? { game: "new" } : null),
    })
    assert.deepEqual(
      history.replay(page).items.map((row) => row.game),
      ["new", undefined],
    )
  })

  it("keeps an earlier patch only while it has fields of its own", async () => {
    const history = createEditHistory<Row>()
    const page = await history.read(async () => rows("a"))
    history.record({ id: "a", patch: { title: "one", game: "x" } })
    history.record({ id: "a", patch: { title: "two" } })
    history.record({ id: "a", patch: { title: "three" } })
    assert.deepEqual(history.replay(page).items, [
      { id: "a", title: "three", game: "x" },
    ])
  })
})
