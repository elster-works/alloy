import assert from "node:assert/strict"
import { after, before, describe, it } from "node:test"

import type { BatchClipFailure } from "@/api/schema.gen"
import type * as ClipBatchesModule from "@/lib/clip-batches"

import { createTestVite, type TestVite } from "./test-vite.ts"

let vite: TestVite
let batches: typeof ClipBatchesModule

before(async () => {
  vite = await createTestVite()
  batches = await vite.load<typeof ClipBatchesModule>("@/lib/clip-batches.ts")
})

after(() => vite.close())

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
  notFoundIsDone = false,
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
    notFoundIsDone,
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
    assert.deepEqual(outcome.unknown, [])
    assert.equal(outcome.error, refusal)
  })

  it("marks an ambiguous batch unknown and unsent batches failed", async () => {
    const lost = new TypeError("Failed to fetch")
    const { outcome, log } = await run(205, (batch, index) => {
      if (index === 1) throw lost
      return all(batch)
    })
    assert.deepEqual(log, ["send 100", "done 100", "send 100"])
    assert.deepEqual(outcome.done, ids(100))
    assert.deepEqual(outcome.unknown, ids(200).slice(100))
    assert.deepEqual(outcome.failed, ids(205).slice(200))
    assert.equal(outcome.error, lost)
  })

  it("classifies per-clip failures and treats not_found as done only for deletes", async () => {
    const reply = () => ({
      done: ["c0"],
      failed: [
        failure("c1", "forbidden"),
        failure("c2", "internal"),
        failure("c3", "not_found"),
      ],
    })
    const updated = await run(4, reply, false)
    assert.deepEqual(updated.outcome.done, ["c0"])
    assert.deepEqual(updated.outcome.failed, ["c1", "c3"])
    assert.deepEqual(updated.outcome.unknown, ["c2"])

    const deleted = await run(4, reply, true)
    assert.deepEqual(deleted.outcome.done, ["c0", "c3"])
    assert.deepEqual(deleted.outcome.failed, ["c1"])
    assert.deepEqual(deleted.outcome.unknown, ["c2"])
  })
})
