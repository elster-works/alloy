import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type { BatchClipFailure } from "@/api/schema.gen"
import type * as ClipBatchesModule from "@/lib/clip-batches"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let batches: typeof ClipBatchesModule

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
  batches = (await server.ssrLoadModule(
    join(srcDir, "lib/clip-batches.ts"),
  )) as typeof ClipBatchesModule
})

after(async () => {
  await server.close()
})

const ids = (count: number) => Array.from({ length: count }, (_, i) => `c${i}`)

const failure = (
  clipId: string,
  code: BatchClipFailure["code"],
): BatchClipFailure => ({ clipId, code, message: code })

/** Runs a change against a fake server that `reply` plays, batch by batch. */
async function run(
  count: number,
  reply: (
    batch: string[],
    index: number,
  ) => { done: string[]; failed: BatchClipFailure[] },
  check: (clipId: string) => boolean = () => assert.fail("unexpected check"),
) {
  const log: string[] = []
  let index = 0
  const outcome = await batches.runClipBatches({
    clipIds: ids(count),
    send: async (batch) => {
      log.push(`send ${batch.length}`)
      return reply(batch, index++)
    },
    isRefusal: (cause) => cause instanceof RangeError,
    check: async (clipId) => check(clipId),
    onDone: (done) => log.push(`done ${done.length}`),
  })
  return { outcome, log }
}

const all = (batch: string[]) => ({ done: batch, failed: [] })

describe("runClipBatches", () => {
  it("applies each batch before it sends the next", async () => {
    const { outcome, log } = await run(201, all)
    assert.deepEqual(log, [
      "send 100",
      "done 100",
      "send 100",
      "done 100",
      "send 1",
      "done 1",
    ])
    assert.deepEqual(outcome.done, ids(201))
    assert.deepEqual([outcome.failed, outcome.unknown], [[], []])
    assert.equal(outcome.error, null)
  })

  it("keeps finished batches when a later one is refused", async () => {
    const refusal = new RangeError("refused")
    const { outcome, log } = await run(250, (batch, index) => {
      if (index === 1) throw refusal
      return all(batch)
    })
    assert.deepEqual(log, ["send 100", "done 100", "send 100"])
    assert.deepEqual(outcome.done, ids(100))
    assert.deepEqual(outcome.failed, ids(250).slice(100))
    assert.equal(outcome.error, refusal)
  })

  it("reads back every clip of a batch whose answer was lost", async () => {
    const { outcome, log } = await run(
      103,
      (batch, index) => {
        if (index === 1) throw new TypeError("Failed to fetch")
        return all(batch)
      },
      (clipId) => {
        if (clipId === "c102") throw new TypeError("Failed to fetch")
        return clipId === "c100"
      },
    )
    assert.deepEqual(log, ["send 100", "done 100", "send 3", "done 1"])
    assert.deepEqual(outcome.done, ids(101))
    assert.deepEqual(outcome.failed, ["c101"])
    assert.deepEqual(outcome.unknown, ["c102"])
  })

  it("reads back a clip only when its own failure is unclear", async () => {
    const checked: string[] = []
    const { outcome } = await run(
      4,
      () => ({
        done: ["c0"],
        failed: [
          failure("c1", "forbidden"),
          failure("c2", "internal"),
          failure("c3", "not_found"),
        ],
      }),
      (clipId) => {
        checked.push(clipId)
        return clipId === "c3"
      },
    )
    assert.deepEqual(checked, ["c2", "c3"])
    assert.deepEqual(outcome.done, ["c0", "c3"])
    assert.deepEqual(outcome.failed, ["c1", "c2"])
    assert.equal(outcome.error, null)
  })
})
