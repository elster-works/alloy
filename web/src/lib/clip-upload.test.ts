import assert from "node:assert/strict"
import { join } from "node:path"
import { after, afterEach, before, beforeEach, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type { UploadTicket } from "@/api/schema.gen"
import type * as ClipUploadModule from "@/components/upload/clip-upload"

const srcDir = join(import.meta.dirname, "..")
const CLIP = "11111111-1111-4111-8111-111111111111"

let server: ViteDevServer
let uploadClipSource: typeof ClipUploadModule.uploadClipSource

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
  const mod = (await server.ssrLoadModule(
    join(srcDir, "components/upload/clip-upload.ts"),
  )) as typeof ClipUploadModule
  uploadClipSource = mod.uploadClipSource
})

after(async () => {
  await server.close()
})

type Send = (xhr: FakeXhr, body: Blob) => void

interface ProgressStep {
  loaded: number
  total: number
  lengthComputable: boolean
}

interface FakeXhrUpload {
  onprogress?: (event: ProgressStep) => void
  onload?: () => void
}

/** What an XMLHttpRequest does with a body, scripted per test. */
class FakeXhr {
  static script: Send = () => {}
  static sent = 0

  upload: FakeXhrUpload = {}
  onload?: () => void
  onerror?: () => void
  onabort?: () => void
  ontimeout?: () => void
  timeout = 0
  status = 0
  responseText = ""
  done = false

  open() {}
  setRequestHeader() {}
  getResponseHeader() {
    return null
  }

  send(body: Blob) {
    FakeXhr.sent += 1
    // The platform's own deadline for the whole request.
    if (this.timeout > 0) {
      setTimeout(() => {
        if (this.done) return
        this.done = true
        this.ontimeout?.()
      }, this.timeout)
    }
    FakeXhr.script(this, body)
  }

  abort() {
    if (this.done) return
    this.done = true
    this.onabort?.()
  }

  progress(loaded: number, total: number) {
    if (this.done) return
    this.upload.onprogress?.({ loaded, total, lengthComputable: true })
  }

  answer(status: number) {
    if (this.done) return
    this.done = true
    this.status = status
    this.onload?.()
  }
}

const realXhr = globalThis.XMLHttpRequest
const realFetch = globalThis.fetch
let requests: string[] = []

beforeEach((context) => {
  requests = []
  FakeXhr.sent = 0
  // The uploader uses only the members FakeXhr has.
  Object.defineProperty(globalThis, "XMLHttpRequest", {
    value: FakeXhr,
    configurable: true,
  })
  globalThis.fetch = (input, init) => {
    // SAFETY: the API client passes its URL as a string.
    requests.push(`${init?.method} ${input as string}`)
    return Promise.resolve(new Response(null, { status: 204 }))
  }
  if ("mock" in context) {
    context.mock.timers.enable({ apis: ["setTimeout", "Date"], now: 0 })
  }
})

afterEach(() => {
  Object.defineProperty(globalThis, "XMLHttpRequest", {
    value: realXhr,
    configurable: true,
  })
  globalThis.fetch = realFetch
})

function ticket(expiresAtMs: number): UploadTicket {
  return {
    chunkSizeBytes: 100,
    expiresAt: new Date(expiresAtMs).toISOString(),
    uploadedParts: [],
  }
}

/** Lets promise callbacks run between two steps of the mocked clock. */
async function settle() {
  for (let turn = 0; turn < 20; turn += 1) await Promise.resolve()
}

describe("uploadClipSource", () => {
  it("keeps a slow part going past the ticket's first expiry", async (context) => {
    const { timers } = context.mock
    FakeXhr.script = (xhr, body) => {
      // One byte in a hundred every 20 seconds: over half an hour in all.
      for (let sent = 1; sent <= body.size; sent += 1) {
        setTimeout(() => {
          xhr.progress(sent, body.size)
          if (sent !== body.size) return
          xhr.upload.onload?.()
          setTimeout(() => xhr.answer(204), 60_000)
        }, sent * 20_000)
      }
    }
    // It expired before this part began, as it does for the later parts of a
    // long upload. The server has moved the real deadline since.
    const upload = uploadClipSource(
      CLIP,
      ticket(-60_000),
      new Blob(["x".repeat(100)]),
      () => {},
    )
    let outcome = "running"
    upload.then(
      () => (outcome = "done"),
      (cause: unknown) => (outcome = String(cause)),
    )
    for (let step = 0; step < 110; step += 1) {
      timers.tick(20_000)
      await settle()
    }
    assert.equal(outcome, "done")
    assert.equal(FakeXhr.sent, 1)
    assert.deepEqual(requests, [`POST /api/v1/clips/${CLIP}/upload/complete`])
  })

  it("gives up on a part whose bytes stop moving and sends it again", async (context) => {
    const { timers } = context.mock
    FakeXhr.script = (xhr, body) => {
      if (FakeXhr.sent > 1) {
        setTimeout(() => xhr.answer(204), 1_000)
        return
      }
      setTimeout(() => xhr.progress(40, body.size), 10_000)
    }
    const loaded: number[] = []
    const upload = uploadClipSource(
      CLIP,
      ticket(24 * 60 * 60_000),
      new Blob(["x".repeat(100)]),
      (bytes) => loaded.push(bytes),
    )
    // The dead connection had moved bytes at 10 s, so it lives until 130 s.
    timers.tick(10_000)
    timers.tick(119_000)
    await settle()
    assert.equal(FakeXhr.sent, 1)
    timers.tick(1_000)
    await settle()
    // The first retry waits a second.
    timers.tick(1_000)
    await settle()
    assert.equal(FakeXhr.sent, 2)
    timers.tick(1_000)
    await upload
    assert.deepEqual(loaded.slice(0, 3), [0, 40, 0])
    assert.equal(loaded.at(-1), 100)
  })

  it("leaves the staged upload to the caller when it is aborted", async () => {
    FakeXhr.script = () => {}
    const abort = new AbortController()
    const upload = uploadClipSource(
      CLIP,
      ticket(24 * 60 * 60_000),
      new Blob(["x"]),
      () => {},
      abort.signal,
    )
    await settle()
    abort.abort()
    await assert.rejects(upload, { name: "AbortError" })
    assert.deepEqual(requests, [])
  })
})
