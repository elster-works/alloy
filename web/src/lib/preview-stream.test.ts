import assert from "node:assert/strict"
import { join } from "node:path"
import { after, afterEach, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type * as PreviewStreamModule from "@/lib/preview-stream"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let previewMod: typeof PreviewStreamModule

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    resolve: {
      alias: { "@": srcDir },
    },
    server: { middlewareMode: true, ws: false },
  })
  // SAFETY: ssrLoadModule returns the evaluated module namespace for this exact file.
  previewMod = (await server.ssrLoadModule(
    join(srcDir, "lib/preview-stream.ts"),
  )) as typeof PreviewStreamModule
})

after(async () => {
  await server.close()
})

function writeAscii(target: Uint8Array, offset: number, text: string): void {
  for (let i = 0; i < text.length; i++) target[offset + i] = text.charCodeAt(i)
}

function box(type: string, ...parts: Uint8Array[]): Uint8Array<ArrayBuffer> {
  let len = 8
  for (const part of parts) len += part.byteLength
  const out = new Uint8Array(len)
  new DataView(out.buffer).setUint32(0, len, false)
  writeAscii(out, 4, type)
  let pos = 8
  for (const part of parts) {
    out.set(part, pos)
    pos += part.byteLength
  }
  return out
}

function concat(...parts: Uint8Array[]): Uint8Array<ArrayBuffer> {
  let len = 0
  for (const part of parts) len += part.byteLength
  const out = new Uint8Array(len)
  let pos = 0
  for (const part of parts) {
    out.set(part, pos)
    pos += part.byteLength
  }
  return out
}

/** Builds a valid multi-GOP faststart MP4 whose total size exceeds 320 KiB so carry/prefix splicing is exercised. */
function buildLargeTwoGopMp4(): Uint8Array<ArrayBuffer> {
  const timescale = 30
  const sampleCount = 120 // 4 seconds = two 2s GOPs
  const sampleSize = 4000 // ~240 KiB per GOP -> GOP 0 fits in 320 KiB, GOP 1 splits across carry + range fetch
  const fixed = new Uint8Array(78)
  new DataView(fixed.buffer).setUint16(6, 1, false)
  const avc1 = box(
    "avc1",
    fixed,
    box("avcC", new Uint8Array([1, 0x64, 0x00, 0x1f, 0xff, 0xe0, 0x00])),
  )

  const ftyp = box("ftyp", new Uint8Array(20))
  writeAscii(ftyp, 8, "isom")

  const makeMoov = (mdatDataStart: number) => {
    const mvhd = new Uint8Array(100)
    new DataView(mvhd.buffer).setUint32(12, timescale, false)
    const tkhd = new Uint8Array(84)
    new DataView(tkhd.buffer).setUint32(0, 3, false)
    new DataView(tkhd.buffer).setUint32(12, 1, false)
    const mdhd = new Uint8Array(24)
    new DataView(mdhd.buffer).setUint32(12, timescale, false)
    new DataView(mdhd.buffer).setUint32(16, sampleCount, false)
    const hdlr = new Uint8Array(32)
    writeAscii(hdlr, 8, "vide")

    const stsdHdr = new Uint8Array(8)
    new DataView(stsdHdr.buffer).setUint32(4, 1, false)
    const stts = new Uint8Array(16)
    const sttsV = new DataView(stts.buffer)
    sttsV.setUint32(4, 1, false)
    sttsV.setUint32(8, sampleCount, false)
    sttsV.setUint32(12, 1, false)

    const stsz = new Uint8Array(12)
    const stszV = new DataView(stsz.buffer)
    stszV.setUint32(4, sampleSize, false)
    stszV.setUint32(8, sampleCount, false)

    const stsc = new Uint8Array(20)
    const stscV = new DataView(stsc.buffer)
    stscV.setUint32(4, 1, false)
    stscV.setUint32(8, 1, false)
    stscV.setUint32(12, sampleCount, false)
    stscV.setUint32(16, 1, false)

    const stco = new Uint8Array(12)
    const stcoV = new DataView(stco.buffer)
    stcoV.setUint32(4, 1, false)
    stcoV.setUint32(8, mdatDataStart, false)

    const stss = new Uint8Array(16)
    const stssV = new DataView(stss.buffer)
    stssV.setUint32(4, 2, false)
    stssV.setUint32(8, 1, false)
    stssV.setUint32(12, 61, false)

    const stbl = box(
      "stbl",
      box("stsd", stsdHdr, avc1),
      box("stts", stts),
      box("stsc", stsc),
      box("stsz", stsz),
      box("stco", stco),
      box("stss", stss),
    )
    const minf = box("minf", box("vmhd", new Uint8Array(12)), stbl)
    const mdia = box("mdia", box("mdhd", mdhd), box("hdlr", hdlr), minf)
    return box("moov", box("mvhd", mvhd), box("trak", box("tkhd", tkhd), mdia))
  }

  const dummy = makeMoov(0)
  const mdatStart = ftyp.byteLength + dummy.byteLength
  const moov = makeMoov(mdatStart + 8)
  const mdatBody = new Uint8Array(sampleCount * sampleSize)
  return concat(ftyp, moov, box("mdat", mdatBody))
}

class FakeSourceBuffer extends EventTarget {
  updating = false
  appended: Uint8Array[] = []
  appendBuffer(buf: BufferSource): void {
    const view =
      buf instanceof ArrayBuffer
        ? new Uint8Array(buf)
        : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength)
    this.appended.push(view.slice())
    this.updating = true
    queueMicrotask(() => {
      this.updating = false
      this.dispatchEvent(new Event("updateend"))
    })
  }
}

class FakeMediaSource extends EventTarget {
  static supported = true
  static stallOpen = false
  static instances: FakeMediaSource[] = []

  static isTypeSupported(): boolean {
    return FakeMediaSource.supported
  }

  readyState: ReadyState = "closed"
  ended = false
  buffers: FakeSourceBuffer[] = []

  constructor() {
    super()
    FakeMediaSource.instances.push(this)
    if (!FakeMediaSource.stallOpen) {
      queueMicrotask(() => {
        this.readyState = "open"
        this.dispatchEvent(new Event("sourceopen"))
      })
    }
  }

  addSourceBuffer(): FakeSourceBuffer {
    const sb = new FakeSourceBuffer()
    this.buffers.push(sb)
    return sb
  }

  endOfStream(): void {
    this.ended = true
    this.readyState = "ended"
  }
}

class FakeVideo extends EventTarget {
  src = ""
  muted = false
  currentTime = 0
  disableRemotePlayback = false
  paused = true
  bufferedRanges: [number, number][] = []
  playImpl: (video: FakeVideo) => Promise<void> = async (video) => {
    video.paused = false
  }
  playCalls = 0

  get buffered(): TimeRanges {
    const ranges = this.bufferedRanges
    return {
      length: ranges.length,
      start: (i: number) => ranges[i][0],
      end: (i: number) => ranges[i][1],
    }
  }

  removeAttribute(name: string): void {
    if (name === "src") this.src = ""
  }
  load(): void {}
  pause(): void {
    this.paused = true
  }
  play(): Promise<void> {
    this.playCalls++
    return this.playImpl(this)
  }
}

const origWindow = globalThis.window
const origFetch = globalThis.fetch
const origCreateObjectURL = URL.createObjectURL
const origRevokeObjectURL = URL.revokeObjectURL

let createdUrls: string[] = []
let revokedUrls: string[] = []

function installFakeDom(opts: { withMse?: boolean } = {}) {
  createdUrls = []
  revokedUrls = []
  FakeMediaSource.supported = true
  FakeMediaSource.stallOpen = false
  FakeMediaSource.instances = []
  let urlSeq = 0
  URL.createObjectURL = () => {
    const u = `blob:test-${++urlSeq}`
    createdUrls.push(u)
    return u
  }
  URL.revokeObjectURL = (u: string) => {
    revokedUrls.push(u)
  }
  const fakeWindow =
    opts.withMse === false ? {} : { MediaSource: FakeMediaSource }
  Object.defineProperty(globalThis, "window", {
    value: fakeWindow,
    configurable: true,
    writable: true,
  })
}

function stubFetch(
  handler: (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>,
): void {
  Object.defineProperty(globalThis, "fetch", {
    value: handler,
    configurable: true,
    writable: true,
  })
}

afterEach(() => {
  globalThis.window = origWindow
  globalThis.fetch = origFetch
  URL.createObjectURL = origCreateObjectURL
  URL.revokeObjectURL = origRevokeObjectURL
})

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 25))
}

describe("startPreviewStream", () => {
  it("streams via MSE with carry prefix splicing, If-Range, and blob URL revocation", async () => {
    installFakeDom()
    const file = buildLargeTwoGopMp4()
    const requests: { range: string | null; ifRange: string | null }[] = []

    stubFetch(async (_input, init) => {
      const headers = new Headers(init?.headers)
      const range = headers.get("range")
      requests.push({ range, ifRange: headers.get("if-range") })
      const m = /^bytes=(\d+)-(\d+)$/.exec(range ?? "")
      assert.ok(m)
      const start = Number(m[1])
      const end = Math.min(Number(m[2]), file.byteLength - 1)
      const slice = file.subarray(start, end + 1)
      return new Response(slice, {
        status: 206,
        headers: {
          "Content-Range": `bytes ${start}-${end}/${file.byteLength}`,
          "Content-Length": String(slice.byteLength),
          ETag: '"v1"',
        },
      })
    })

    const video = new FakeVideo()
    video.bufferedRanges = [[0, 2.0]]
    let readyCount = 0
    let errorCount = 0
    const stop = previewMod.startPreviewStream({
      video,
      src: "/api/v1/clips/1/media/renditions/480p?v=abc",
      mimeHint: 'video/mp4; codecs="avc1.64001F"',
      maxDurationMs: 6000,
      onReady: () => readyCount++,
      onError: () => errorCount++,
    })

    await flush()
    assert.equal(readyCount, 1)
    assert.equal(errorCount, 0)
    // GOP 0 fit inside the initial 320 KiB request -> only 1 fetch so far, blob URL already revoked.
    assert.equal(requests.length, 1)
    assert.equal(requests[0].range, "bytes=0-327679")
    assert.deepEqual(revokedUrls, createdUrls)

    // Advance playback near end of GOP 0 -> fetches ONLY the uncached suffix of GOP 1 with If-Range.
    video.currentTime = 1.2
    video.dispatchEvent(new Event("timeupdate"))
    await flush()

    assert.equal(requests.length, 2)
    assert.ok(requests[1].range?.startsWith("bytes=327680-"))
    assert.equal(requests[1].ifRange, '"v1"')
    assert.equal(FakeMediaSource.instances[0].ended, true)
    assert.equal(FakeMediaSource.instances[0].buffers[0].appended.length, 3) // init + frag0 + frag1
    stop()
  })

  it("skips MSE immediately for non-MP4 mimeHint without fetching", async () => {
    installFakeDom()
    let fetches = 0
    stubFetch(async () => {
      fetches++
      return new Response(null, { status: 500 })
    })

    const video = new FakeVideo()
    let readyCount = 0
    const stop = previewMod.startPreviewStream({
      video,
      src: "/api/v1/clips/1/media/source?v=1",
      mimeHint: "video/webm",
      maxDurationMs: 6000,
      onReady: () => readyCount++,
      onError: () => assert.fail("unexpected error"),
    })
    await flush()
    assert.equal(fetches, 0)
    assert.equal(readyCount, 1)
    assert.equal(video.src, "/api/v1/clips/1/media/source?v=1")
    stop()
  })

  it("cancels oversized 206 and 200 responses and falls back to progressive", async () => {
    for (const mode of ["oversized206", "large200", "status416"] as const) {
      installFakeDom()
      let bodyCancelled = false
      stubFetch(async () => {
        const stream = new ReadableStream({
          cancel() {
            bodyCancelled = true
          },
        })
        if (mode === "oversized206") {
          return new Response(stream, {
            status: 206,
            headers: { "Content-Range": "bytes 0-999999/1000000" },
          })
        }
        if (mode === "large200") {
          return new Response(stream, {
            status: 200,
            headers: { "Content-Length": String(50 * 1024 * 1024) },
          })
        }
        return new Response(stream, { status: 416 })
      })

      const video = new FakeVideo()
      let readyCount = 0
      const stop = previewMod.startPreviewStream({
        video,
        src: "/media/test.mp4",
        maxDurationMs: 6000,
        onReady: () => readyCount++,
        onError: () => assert.fail("unexpected error"),
      })
      await flush()
      assert.equal(bodyCancelled, true, `${mode} should cancel response body`)
      assert.equal(readyCount, 1, `${mode} should fall back and play`)
      assert.equal(video.src, "/media/test.mp4")
      stop()
    }
  })

  it("does not fall back on NotAllowedError, but falls back once on NotSupportedError", async () => {
    const file = buildLargeTwoGopMp4()
    const makeFetch = () => async () =>
      new Response(file.subarray(0, 327680), {
        status: 206,
        headers: {
          "Content-Range": `bytes 0-327679/${file.byteLength}`,
          "Content-Length": "327680",
        },
      })

    // Case 1: NotAllowedError -> stop without progressive retry.
    installFakeDom()
    stubFetch(makeFetch())
    const blockedVideo = new FakeVideo()
    blockedVideo.playImpl = async () => {
      throw new DOMException("blocked", "NotAllowedError")
    }
    let err: unknown
    const stop1 = previewMod.startPreviewStream({
      video: blockedVideo,
      src: "/media/blocked.mp4",
      maxDurationMs: 6000,
      onReady: () => assert.fail("should not be ready"),
      onError: (cause) => {
        err = cause
      },
    })
    await flush()
    assert.equal(blockedVideo.playCalls, 1)
    assert.ok(err instanceof DOMException && err.name === "NotAllowedError")
    stop1()

    // Case 2: NotSupportedError on MSE -> falls back once to progressive and succeeds.
    installFakeDom()
    stubFetch(makeFetch())
    const decodeFailVideo = new FakeVideo()
    decodeFailVideo.playImpl = async (v) => {
      if (v.src.startsWith("blob:")) {
        throw new DOMException("decode error", "NotSupportedError")
      }
      v.paused = false
    }
    let readyCount = 0
    const stop2 = previewMod.startPreviewStream({
      video: decodeFailVideo,
      src: "/media/fallback.mp4",
      maxDurationMs: 6000,
      onReady: () => readyCount++,
      onError: () => assert.fail("fallback should succeed"),
    })
    await flush()
    assert.equal(decodeFailVideo.playCalls, 2)
    assert.equal(readyCount, 1)
    assert.equal(decodeFailVideo.src, "/media/fallback.mp4")
    stop2()
  })

  it("recovers via startup watchdog when sourceopen stalls and cleans up on abort", async () => {
    installFakeDom()
    FakeMediaSource.stallOpen = true
    const file = buildLargeTwoGopMp4()
    stubFetch(
      async () =>
        new Response(file.subarray(0, 327680), {
          status: 206,
          headers: {
            "Content-Range": `bytes 0-327679/${file.byteLength}`,
            "Content-Length": "327680",
          },
        }),
    )

    const video = new FakeVideo()
    let readyCount = 0
    const stop = previewMod.startPreviewStream({
      video,
      src: "/media/stalled.mp4",
      maxDurationMs: 6000,
      startupTimeoutMs: 40,
      onReady: () => readyCount++,
      onError: () => assert.fail("watchdog fallback should succeed"),
    })
    await new Promise((r) => setTimeout(r, 90))
    assert.equal(readyCount, 1)
    assert.equal(video.src, "/media/stalled.mp4")
    assert.deepEqual(revokedUrls, createdUrls)
    stop()
  })
})
