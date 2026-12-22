import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type * as Mp4FragmentModule from "@/lib/mp4-fragment"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let mp4: typeof Mp4FragmentModule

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
  mp4 = (await server.ssrLoadModule(
    join(srcDir, "lib/mp4-fragment.ts"),
  )) as typeof Mp4FragmentModule
})

after(async () => {
  await server.close()
})

function writeAscii(target: Uint8Array, offset: number, text: string): void {
  for (let i = 0; i < text.length; i++) {
    target[offset + i] = text.charCodeAt(i)
  }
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

function makeVisualSampleEntry(
  fourcc: string,
  configBox: Uint8Array,
): Uint8Array<ArrayBuffer> {
  const fixed = new Uint8Array(78)
  const view = new DataView(fixed.buffer)
  view.setUint16(6, 1, false) // data_reference_index
  view.setUint16(24, 854, false)
  view.setUint16(26, 480, false)
  view.setUint32(28, 0x0048_0000, false)
  view.setUint32(32, 0x0048_0000, false)
  view.setUint16(40, 1, false)
  view.setUint16(74, 24, false)
  view.setInt16(76, -1, false)
  return box(fourcc, fixed, configBox)
}

function makeAvcEntry(): Uint8Array<ArrayBuffer> {
  // avcC: version=1, profile=0x64 (High), compat=0x00, level=0x1F (3.1)
  return makeVisualSampleEntry(
    "avc1",
    box("avcC", new Uint8Array([1, 0x64, 0x00, 0x1f, 0xff, 0xe0, 0x00])),
  )
}

function makeHevcEntry(main10: boolean): Uint8Array<ArrayBuffer> {
  const hvcc = new Uint8Array(23)
  const view = new DataView(hvcc.buffer)
  hvcc[0] = 1 // configurationVersion
  hvcc[1] = main10 ? 2 : 1 // profile_space=0, tier=L, profile_idc=1 or 2
  // general_profile_compatibility_flags: bit 1 or 2 set (MSB-first)
  view.setUint32(2, main10 ? 0x2000_0000 : 0x6000_0000, false)
  hvcc[6] = 0x90 // constraint byte 0, remaining 5 bytes are 0
  hvcc[12] = 90 // level_idc 3.0
  return makeVisualSampleEntry("hvc1", box("hvcC", hvcc))
}

function makeAv1Entry(bitDepth: 8 | 10 | 12): Uint8Array<ArrayBuffer> {
  const b2 = bitDepth === 8 ? 0x00 : bitDepth === 10 ? 0x40 : 0x60
  // profile=0, level=4 (04M)
  return makeVisualSampleEntry(
    "av01",
    box("av1C", new Uint8Array([0x81, 0x04, b2, 0x00])),
  )
}

interface SyntheticOptions {
  sampleEntry?: Uint8Array
  timescale?: number
  sampleCount?: number
  sampleDelta?: number
  keyframes?: number[] | null // null omits stss (all-intra)
  ctts?: { version: 0 | 1; values: number[] }
  elst?: {
    version: 0 | 1
    entries: { dur: number; mediaTime: number; rateInt: number }[]
  }
  useCo64?: boolean
  fixedSampleSize?: number
  interleaveGap?: number
  includeMvex?: boolean
  rotationMatrix?: Uint8Array
  sampleDescIndex?: number
  moovLeadingFree?: number
}

/** Builds a synthetic faststart MP4 (`ftyp` + `moov` + `mdat`) with known sample payloads. */
function buildSyntheticMp4(opts: SyntheticOptions = {}) {
  const timescale = opts.timescale ?? 15360
  const sampleCount = opts.sampleCount ?? 6
  const sampleDelta = opts.sampleDelta ?? 512
  const sampleSize = opts.fixedSampleSize ?? 16
  const gap = opts.interleaveGap ?? 0
  const entry = opts.sampleEntry ?? makeAvcEntry()

  const ftypBody = new Uint8Array(20)
  writeAscii(ftypBody, 0, "isom")
  writeAscii(ftypBody, 8, "isomiso2mp41")
  const ftyp = box("ftyp", ftypBody)
  const leadingFree = opts.moovLeadingFree
    ? box("free", new Uint8Array(opts.moovLeadingFree))
    : new Uint8Array(0)

  const makeMoov = (mdatPayloadStart: number) => {
    const mvhd = new Uint8Array(100)
    const mv = new DataView(mvhd.buffer)
    mv.setUint32(12, timescale, false)
    mv.setUint32(16, sampleCount * sampleDelta, false)
    mv.setUint32(96, 2, false)

    const tkhd = new Uint8Array(84)
    const tv = new DataView(tkhd.buffer)
    tv.setUint32(0, 3, false)
    tv.setUint32(12, 1, false)
    tv.setUint32(20, sampleCount * sampleDelta, false)
    if (opts.rotationMatrix) {
      tkhd.set(opts.rotationMatrix, 40)
    } else {
      tv.setUint32(40, 0x0001_0000, false)
      tv.setUint32(56, 0x0001_0000, false)
      tv.setUint32(72, 0x4000_0000, false)
    }
    tv.setUint32(76, 854 << 16, false)
    tv.setUint32(80, 480 << 16, false)

    const mdhd = new Uint8Array(24)
    const mdv = new DataView(mdhd.buffer)
    mdv.setUint32(12, timescale, false)
    mdv.setUint32(16, sampleCount * sampleDelta, false)

    const hdlr = new Uint8Array(32)
    writeAscii(hdlr, 8, "vide")

    const stsdHeader = new Uint8Array(8)
    new DataView(stsdHeader.buffer).setUint32(4, 1, false)
    const stsd = box("stsd", stsdHeader, entry)

    const stts = new Uint8Array(16)
    const sttsV = new DataView(stts.buffer)
    sttsV.setUint32(4, 1, false)
    sttsV.setUint32(8, sampleCount, false)
    sttsV.setUint32(12, sampleDelta, false)

    const stsz =
      opts.fixedSampleSize !== undefined
        ? new Uint8Array(12)
        : new Uint8Array(12 + sampleCount * 4)
    const stszV = new DataView(stsz.buffer)
    stszV.setUint32(4, opts.fixedSampleSize ?? 0, false)
    stszV.setUint32(8, sampleCount, false)
    if (opts.fixedSampleSize === undefined) {
      for (let i = 0; i < sampleCount; i++)
        stszV.setUint32(12 + i * 4, sampleSize, false)
    }

    // One sample per chunk when interleaved, or all samples in one chunk otherwise.
    const chunkCount = gap > 0 ? sampleCount : 1
    const stsc = new Uint8Array(20)
    const stscV = new DataView(stsc.buffer)
    stscV.setUint32(4, 1, false)
    stscV.setUint32(8, 1, false)
    stscV.setUint32(12, gap > 0 ? 1 : sampleCount, false)
    stscV.setUint32(16, opts.sampleDescIndex ?? 1, false)

    const chunkBox = opts.useCo64
      ? (() => {
          const b = new Uint8Array(8 + chunkCount * 8)
          const v = new DataView(b.buffer)
          v.setUint32(4, chunkCount, false)
          for (let i = 0; i < chunkCount; i++) {
            v.setBigUint64(
              8 + i * 8,
              BigInt(mdatPayloadStart + i * (sampleSize + gap)),
              false,
            )
          }
          return box("co64", b)
        })()
      : (() => {
          const b = new Uint8Array(8 + chunkCount * 4)
          const v = new DataView(b.buffer)
          v.setUint32(4, chunkCount, false)
          for (let i = 0; i < chunkCount; i++) {
            v.setUint32(
              8 + i * 4,
              mdatPayloadStart + i * (sampleSize + gap),
              false,
            )
          }
          return box("stco", b)
        })()

    const stblChildren: Uint8Array[] = [
      stsd,
      box("stts", stts),
      box("stsc", stsc),
      box("stsz", stsz),
      chunkBox,
    ]

    if (opts.keyframes !== null) {
      const keys = opts.keyframes ?? [1]
      const stss = new Uint8Array(8 + keys.length * 4)
      const sv = new DataView(stss.buffer)
      sv.setUint32(4, keys.length, false)
      keys.forEach((k, i) => sv.setUint32(8 + i * 4, k, false))
      stblChildren.push(box("stss", stss))
    }

    if (opts.ctts) {
      const ctts = new Uint8Array(8 + opts.ctts.values.length * 8)
      const cv = new DataView(ctts.buffer)
      ctts[0] = opts.ctts.version
      cv.setUint32(4, opts.ctts.values.length, false)
      opts.ctts.values.forEach((val, i) => {
        cv.setUint32(8 + i * 8, 1, false)
        if (opts.ctts?.version === 1) cv.setInt32(12 + i * 8, val, false)
        else cv.setUint32(12 + i * 8, val, false)
      })
      stblChildren.push(box("ctts", ctts))
    }

    const trakChildren: Uint8Array[] = [box("tkhd", tkhd)]
    if (opts.elst) {
      const entryBytes = opts.elst.version === 1 ? 20 : 12
      const elst = new Uint8Array(8 + opts.elst.entries.length * entryBytes)
      const ev = new DataView(elst.buffer)
      elst[0] = opts.elst.version
      ev.setUint32(4, opts.elst.entries.length, false)
      opts.elst.entries.forEach((e, i) => {
        const base = 8 + i * entryBytes
        if (opts.elst?.version === 1) {
          ev.setBigUint64(base, BigInt(e.dur), false)
          ev.setBigInt64(base + 8, BigInt(e.mediaTime), false)
          ev.setInt16(base + 16, e.rateInt, false)
        } else {
          ev.setUint32(base, e.dur, false)
          ev.setInt32(base + 4, e.mediaTime, false)
          ev.setInt16(base + 8, e.rateInt, false)
        }
      })
      trakChildren.push(box("edts", box("elst", elst)))
    }

    const minf = box(
      "minf",
      box("vmhd", new Uint8Array(12)),
      box("stbl", ...stblChildren),
    )
    const mdia = box("mdia", box("mdhd", mdhd), box("hdlr", hdlr), minf)
    trakChildren.push(mdia)

    const moovChildren: Uint8Array[] = [
      box("mvhd", mvhd),
      box("trak", ...trakChildren),
    ]
    if (opts.includeMvex) {
      moovChildren.push(box("mvex", box("trex", new Uint8Array(24))))
    }
    return box("moov", ...moovChildren)
  }

  // Two-pass build so stco offsets point accurately into mdat.
  const dummyMoov = makeMoov(0)
  const mdatStart =
    ftyp.byteLength + leadingFree.byteLength + dummyMoov.byteLength
  const moov = makeMoov(mdatStart + 8)

  const mdatBody = new Uint8Array(sampleCount * (sampleSize + gap))
  for (let i = 0; i < sampleCount; i++) {
    const start = i * (sampleSize + gap)
    // Fill each video sample with its 1-based index so we can assert exact extraction.
    mdatBody.fill(i + 1, start, start + sampleSize)
    // Fill interleaved audio gap with 0xEE so we can assert it was stripped.
    if (gap > 0)
      mdatBody.fill(0xee, start + sampleSize, start + sampleSize + gap)
  }
  const file = concat(ftyp, leadingFree, moov, box("mdat", mdatBody))
  return {
    file,
    moovStart: ftyp.byteLength + leadingFree.byteLength,
    moovEnd: mdatStart,
  }
}

describe("locateMoov", () => {
  it("finds moov after ftyp and optional free boxes", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      moovLeadingFree: 24,
    })
    assert.deepEqual(mp4.locateMoov(file, file.byteLength), {
      status: "ready",
      moovStart,
      moovEnd,
    })
  })

  it("reports need_more when moov extends past the initial buffer", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4()
    const partial = file.subarray(0, moovStart + 20)
    assert.deepEqual(mp4.locateMoov(partial, file.byteLength), {
      status: "need_more",
      moovStart,
      moovEnd,
    })
  })

  it("rejects trailing moov, fragmented moof, non-MP4, and oversized moov", () => {
    const ftyp = box("ftyp", new Uint8Array(12))
    const mdat = box("mdat", new Uint8Array(32))
    const moof = box("moof", new Uint8Array(16))
    const moov = box("moov", new Uint8Array(16))

    assert.deepEqual(mp4.locateMoov(concat(ftyp, mdat, moov)), {
      status: "unsupported",
    })
    assert.deepEqual(mp4.locateMoov(concat(ftyp, moof)), {
      status: "unsupported",
    })
    assert.deepEqual(
      mp4.locateMoov(new Uint8Array([0x1a, 0x45, 0xdf, 0xa3, 0, 0, 0, 0])),
      {
        status: "unsupported",
      },
    )

    // Oversized moov header (> MAX_MOOV_BYTES)
    const huge = new Uint8Array(ftyp.byteLength + 16)
    huge.set(ftyp, 0)
    const view = new DataView(huge.buffer)
    view.setUint32(ftyp.byteLength, mp4.MAX_MOOV_BYTES + 1024, false)
    writeAscii(huge, ftyp.byteLength + 4, "moov")
    assert.deepEqual(mp4.locateMoov(huge), { status: "unsupported" })
  })
})

describe("parseMp4VideoTrack and fMP4 builders", () => {
  it("extracts RFC 6381 codec strings for H.264, HEVC SDR/HDR, and AV1 8/10/12-bit", () => {
    const cases: [Uint8Array, string][] = [
      [makeAvcEntry(), "avc1.64001F"],
      [makeHevcEntry(false), "hvc1.1.6.L90.90"],
      [makeHevcEntry(true), "hvc1.2.4.L90.90"],
      [makeAv1Entry(8), "av01.0.04M.08"],
      [makeAv1Entry(10), "av01.0.04M.10"],
      [makeAv1Entry(12), "av01.0.04M.12"],
    ]
    for (const [entry, expected] of cases) {
      const { file, moovStart, moovEnd } = buildSyntheticMp4({
        sampleEntry: entry,
      })
      const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
        moovEndOffset: moovEnd,
        totalFileSize: file.byteLength,
      })
      assert.ok(track, `expected track for ${expected}`)
      assert.equal(track.codec, expected)
      assert.equal(track.mimeType, `video/mp4; codecs="${expected}"`)
    }
  })

  // The server's media tests read the same files, so both sides name a codec
  // alike.
  it("agrees with the server on the codec strings of real files", () => {
    const dir = join(
      import.meta.dirname,
      "../../../server/internal/media/testdata/codecs",
    )
    // SAFETY: the fixture is a flat map of file names to codec strings.
    const expected = JSON.parse(
      readFileSync(join(dir, "expected.json"), "utf8"),
    ) as Record<string, string>
    for (const [name, codec] of Object.entries(expected)) {
      const file = new Uint8Array(readFileSync(join(dir, name)))
      const moov = mp4.locateMoov(file)
      assert.ok(moov.status === "ready", name)
      const track = mp4.parseMp4VideoTrack(
        file.subarray(moov.moovStart, moov.moovEnd),
        { moovEndOffset: moov.moovEnd },
      )
      assert.equal(track?.codec, codec, name)
    }
  })

  it("shifts ctts by elst media_time into signed trun v1 offsets", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      sampleCount: 4,
      ctts: { version: 0, values: [1024, 1536, 512, 1024] },
      elst: {
        version: 0,
        entries: [{ dur: 2048, mediaTime: 1024, rateInt: 1 }],
      },
    })
    const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
      moovEndOffset: moovEnd,
    })
    assert.ok(track)
    assert.equal(track.hasCto, true)
    assert.deepEqual(Array.from(track.cto), [0, 512, -512, 0])
  })

  it("auto-shifts positive ctts opening PTS to 0 when elst is absent", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      sampleCount: 3,
      ctts: { version: 0, values: [1024, 2048, 512] },
    })
    const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
      moovEndOffset: moovEnd,
    })
    assert.ok(track)
    assert.equal(track.editMediaTime, 1024)
    assert.deepEqual(Array.from(track.cto), [0, 1024, -512])
  })

  it("strips interleaved non-video bytes and packs video samples contiguously in mdat", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      sampleCount: 4,
      fixedSampleSize: 8,
      interleaveGap: 12,
      useCo64: true,
    })
    const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
      moovEndOffset: moovEnd,
      totalFileSize: file.byteLength,
    })
    assert.ok(track)
    const seg = track.segments[0]
    const range = file.subarray(seg.byteStart, seg.byteEnd)
    const fragment = mp4.buildMediaSegment(track, seg, range, seg.byteStart, 1)

    const view = new DataView(
      fragment.buffer,
      fragment.byteOffset,
      fragment.byteLength,
    )
    const moofSize = view.getUint32(0, false)
    assert.equal(String.fromCharCode(...fragment.subarray(4, 8)), "moof")
    const mdatSize = view.getUint32(moofSize, false)
    assert.equal(
      String.fromCharCode(...fragment.subarray(moofSize + 4, moofSize + 8)),
      "mdat",
    )
    // 4 samples * 8 bytes each = 32 payload bytes; 0xEE audio gaps must be gone.
    assert.equal(mdatSize, 8 + 32)
    const payload = fragment.subarray(moofSize + 8)
    for (let i = 0; i < 4; i++) {
      assert.deepEqual(
        Array.from(payload.subarray(i * 8, (i + 1) * 8)),
        Array.from({ length: 8 }, () => i + 1),
      )
    }
  })

  it("bounds materialized segments to maxDurationSec and preserves rotation matrix", () => {
    const rot90 = new Uint8Array(36)
    rot90[5] = 0xff
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      timescale: 30,
      sampleCount: 300, // 10 seconds at 30 fps
      sampleDelta: 1,
      keyframes: [1, 61, 121, 181, 241], // 2s GOPs
      rotationMatrix: rot90,
    })
    const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
      maxDurationSec: 6,
      moovEndOffset: moovEnd,
    })
    assert.ok(track)
    assert.equal(track.segments.length, 3) // 0..2s, 2..4s, 4..6s
    assert.equal(track.sampleCount, 180)
    assert.equal(track.totalSampleCount, 300)
    assert.equal(track.reachesEnd, false)

    const init = mp4.buildInitSegment(track)
    // Locate tkhd inside init and verify rotation matrix was copied verbatim.
    const tkhdIdx = Buffer.from(init).indexOf(Buffer.from("tkhd"))
    assert.ok(tkhdIdx > 0)
    assert.deepEqual(
      Array.from(init.subarray(tkhdIdx + 4 + 40, tkhdIdx + 4 + 76)),
      Array.from(rot90),
    )
  })

  it("coalesces frequent keyframes and supports all-intra files without stss", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      timescale: 10,
      sampleCount: 40, // 4 seconds
      sampleDelta: 1,
      keyframes: null, // absent stss -> every sample is sync
    })
    const track = mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
      minSegmentSec: 1.5,
      moovEndOffset: moovEnd,
    })
    assert.ok(track)
    assert.equal(track.reachesEnd, true)
    assert.equal(track.segments.length, 3)
    assert.ok(track.segments[0].durationSec >= 1.5)
    assert.equal(track.syncFlags[0], 1)
    assert.equal(track.syncFlags[39], 1)
  })

  it("returns null on already-fragmented moov, complex elst, or invalid stsc/stss", () => {
    const cases: SyntheticOptions[] = [
      { includeMvex: true },
      {
        elst: {
          version: 0,
          entries: [
            { dur: 512, mediaTime: -1, rateInt: 1 },
            { dur: 2048, mediaTime: 0, rateInt: 1 },
          ],
        },
      },
      {
        elst: {
          version: 0,
          entries: [{ dur: 2048, mediaTime: 0, rateInt: 2 }],
        },
      },
      { sampleDescIndex: 2 },
      { keyframes: [2] }, // sample 0 not a sync sample
      { keyframes: [] },
    ]
    for (const opts of cases) {
      const { file, moovStart, moovEnd } = buildSyntheticMp4(opts)
      assert.equal(
        mp4.parseMp4VideoTrack(file.subarray(moovStart, moovEnd), {
          moovEndOffset: moovEnd,
        }),
        null,
      )
    }
  })

  it("handles mid-GOP elst trims, elst=0 with positive ctts, and elst v1 + negative ctts v1", () => {
    // Mid-GOP stream-copy trim: mediaTime > openingMinPts must return null so
    // native progressive playback honors the trim instead of dropping GOP 0.
    const trimmed = buildSyntheticMp4({
      sampleCount: 4,
      ctts: { version: 0, values: [1024, 1536, 512, 1024] },
      elst: {
        version: 0,
        entries: [{ dur: 2048, mediaTime: 8704, rateInt: 1 }],
      },
    })
    assert.equal(
      mp4.parseMp4VideoTrack(
        trimmed.file.subarray(trimmed.moovStart, trimmed.moovEnd),
        { moovEndOffset: trimmed.moovEnd },
      ),
      null,
    )

    // elst mediaTime=0 with positive ctts still normalizes opening PTS to 0.
    const zeroEdit = buildSyntheticMp4({
      sampleCount: 3,
      ctts: { version: 0, values: [1024, 2048, 512] },
      elst: { version: 0, entries: [{ dur: 1536, mediaTime: 0, rateInt: 1 }] },
    })
    const zeroTrack = mp4.parseMp4VideoTrack(
      zeroEdit.file.subarray(zeroEdit.moovStart, zeroEdit.moovEnd),
      { moovEndOffset: zeroEdit.moovEnd },
    )
    assert.ok(zeroTrack)
    assert.deepEqual(Array.from(zeroTrack.cto), [0, 1024, -512])

    // elst v1 + signed negative ctts v1.
    const v1 = buildSyntheticMp4({
      sampleCount: 4,
      ctts: { version: 1, values: [512, 1024, 0, -512] },
      elst: {
        version: 1,
        entries: [{ dur: 2048, mediaTime: 512, rateInt: 1 }],
      },
    })
    const v1Track = mp4.parseMp4VideoTrack(
      v1.file.subarray(v1.moovStart, v1.moovEnd),
      { moovEndOffset: v1.moovEnd },
    )
    assert.ok(v1Track)
    assert.deepEqual(Array.from(v1Track.cto), [0, 512, -512, -1024])
  })

  it("supports co64 offsets above 2^32, multi-entry stsc, and rejects bad first_chunk or overlapping offsets", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      sampleCount: 4,
      fixedSampleSize: 16,
      interleaveGap: 4,
      useCo64: true,
    })
    const moov = file.slice(moovStart, moovEnd)
    const co64Idx = Buffer.from(moov).indexOf(Buffer.from("co64"))
    assert.ok(co64Idx > 0)
    const view = new DataView(moov.buffer, moov.byteOffset, moov.byteLength)
    const highBase = 0x1_0000_1000n
    for (let i = 0; i < 4; i++) {
      view.setBigUint64(co64Idx + 12 + i * 8, highBase + BigInt(i * 20), false)
    }
    const highTrack = mp4.parseMp4VideoTrack(moov, { moovEndOffset: moovEnd })
    assert.ok(highTrack)
    assert.equal(highTrack.segments[0].byteStart, Number(highBase))
    assert.equal(highTrack.segments[0].byteEnd, Number(highBase) + 3 * 20 + 16)

    // Overlapping chunk offsets (all 4 samples point at the same 16 bytes) must be rejected.
    const overlapMoov = file.slice(moovStart, moovEnd)
    const ovView = new DataView(
      overlapMoov.buffer,
      overlapMoov.byteOffset,
      overlapMoov.byteLength,
    )
    for (let i = 0; i < 4; i++) {
      ovView.setBigUint64(co64Idx + 12 + i * 8, BigInt(moovEnd + 8), false)
    }
    assert.equal(
      mp4.parseMp4VideoTrack(overlapMoov, { moovEndOffset: moovEnd }),
      null,
    )

    // stsc whose first entry starts at chunk 2 instead of chunk 1 must be rejected.
    const badStsc = file.slice(moovStart, moovEnd)
    const stscIdx = Buffer.from(badStsc).indexOf(Buffer.from("stsc"))
    new DataView(badStsc.buffer).setUint32(stscIdx + 12, 2, false)
    assert.equal(
      mp4.parseMp4VideoTrack(badStsc, { moovEndOffset: moovEnd }),
      null,
    )
  })

  it("handles 64-bit largesize and size=0 boxes in locateMoov, plus trun v0/tfdt layout", () => {
    const { file, moovStart, moovEnd } = buildSyntheticMp4({
      sampleEntry: makeAv1Entry(8),
      timescale: 10,
      sampleCount: 40,
      sampleDelta: 1,
      keyframes: [1, 21],
    })
    const moov = file.subarray(moovStart, moovEnd)

    // Wrap moov with a 64-bit largesize header (size=1).
    const ftyp = file.subarray(0, moovStart)
    const largeMoov = new Uint8Array(moov.byteLength + 8)
    const lv = new DataView(largeMoov.buffer)
    lv.setUint32(0, 1, false)
    writeAscii(largeMoov, 4, "moov")
    lv.setBigUint64(8, BigInt(largeMoov.byteLength), false)
    largeMoov.set(moov.subarray(8), 16)
    const combined = concat(ftyp, largeMoov)
    assert.deepEqual(mp4.locateMoov(combined, combined.byteLength), {
      status: "ready",
      moovStart: ftyp.byteLength,
      moovEnd: combined.byteLength,
    })

    // size=0 box extending to totalFileSize.
    const zeroSizeMoov = moov.slice()
    new DataView(zeroSizeMoov.buffer).setUint32(0, 0, false)
    const zFile = concat(ftyp, zeroSizeMoov)
    assert.deepEqual(mp4.locateMoov(zFile, zFile.byteLength), {
      status: "ready",
      moovStart: ftyp.byteLength,
      moovEnd: zFile.byteLength,
    })

    // Verify trun v0 (no ctts) and tfdt baseDecodeTime on segment 1.
    const track = mp4.parseMp4VideoTrack(moov, { moovEndOffset: moovEnd })
    assert.ok(track)
    assert.equal(track.hasCto, false)
    assert.equal(track.segments.length, 2)
    const seg1 = track.segments[1]
    const frag1 = mp4.buildMediaSegment(
      track,
      seg1,
      file.subarray(seg1.byteStart, seg1.byteEnd),
      seg1.byteStart,
      2,
    )
    const fv = new DataView(frag1.buffer, frag1.byteOffset, frag1.byteLength)
    const moofSize = fv.getUint32(0, false)
    const tfdtIdx = Buffer.from(frag1).indexOf(Buffer.from("tfdt"))
    assert.equal(fv.getBigUint64(tfdtIdx + 8, false), 20n)
    const trunIdx = Buffer.from(frag1).indexOf(Buffer.from("trun"))
    const verFlags = fv.getUint32(trunIdx + 4, false)
    assert.equal(verFlags >>> 24, 0) // trun version 0
    assert.equal(verFlags & 0x0008_00, 0) // no cto flag
    assert.equal(fv.getInt32(trunIdx + 12, false), moofSize + 8)
  })

  it("rejects invalid codec config version bytes and never throws on truncated moov", () => {
    const badAv1 = makeVisualSampleEntry(
      "av01",
      box("av1C", new Uint8Array([0x00, 0x04, 0x00, 0x00])),
    )
    const bad = buildSyntheticMp4({ sampleEntry: badAv1 })
    assert.equal(
      mp4.parseMp4VideoTrack(bad.file.subarray(bad.moovStart, bad.moovEnd), {
        moovEndOffset: bad.moovEnd,
      }),
      null,
    )

    // Fuzz every truncation prefix of a valid moov with ctts + elst.
    const valid = buildSyntheticMp4({
      sampleCount: 8,
      ctts: {
        version: 0,
        values: [1024, 1536, 512, 1024, 1024, 1536, 512, 1024],
      },
      elst: {
        version: 0,
        entries: [{ dur: 4096, mediaTime: 1024, rateInt: 1 }],
      },
    })
    const moov = valid.file.subarray(valid.moovStart, valid.moovEnd)
    for (let len = 0; len < moov.byteLength; len++) {
      assert.doesNotThrow(() => {
        mp4.parseMp4VideoTrack(moov.subarray(0, len), {
          moovEndOffset: valid.moovEnd,
        })
      })
    }
  })

  it("decodes real ffmpeg B-frame output cleanly and falls back on -c copy mid-GOP trims", (ctx) => {
    try {
      execFileSync("ffmpeg", ["-version"], { stdio: "ignore" })
    } catch {
      ctx.skip("ffmpeg not installed")
      return
    }
    const dir = mkdtempSync(join(tmpdir(), "funkbild-mp4-test-"))
    try {
      const normalPath = join(dir, "normal.mp4")
      const trimPath = join(dir, "trim.mp4")
      const fmp4Path = join(dir, "out.mp4")
      execFileSync("ffmpeg", [
        "-y",
        "-v",
        "error",
        "-f",
        "lavfi",
        "-i",
        "testsrc2=size=160x90:rate=30:duration=4",
        "-f",
        "lavfi",
        "-i",
        "sine=frequency=440:duration=4",
        "-c:v",
        "libx264",
        "-preset",
        "ultrafast",
        "-bf",
        "3",
        "-g",
        "60",
        "-keyint_min",
        "60",
        "-sc_threshold",
        "0",
        "-c:a",
        "aac",
        "-movflags",
        "+faststart",
        normalPath,
      ])
      execFileSync("ffmpeg", [
        "-y",
        "-v",
        "error",
        "-ss",
        "0.5",
        "-i",
        normalPath,
        "-c",
        "copy",
        "-movflags",
        "+faststart",
        trimPath,
      ])

      const normalBytes = new Uint8Array(readFileSync(normalPath))
      const loc = mp4.locateMoov(normalBytes, normalBytes.byteLength)
      assert.equal(loc.status, "ready")
      const track = mp4.parseMp4VideoTrack(
        normalBytes.subarray(loc.moovStart, loc.moovEnd),
        { moovEndOffset: loc.moovEnd, totalFileSize: normalBytes.byteLength },
      )
      assert.ok(track)
      assert.equal(track.cto[0], 0)
      const init = mp4.buildInitSegment(track)
      const frags = track.segments.map((seg, i) =>
        mp4.buildMediaSegment(
          track,
          seg,
          normalBytes.subarray(seg.byteStart, seg.byteEnd),
          seg.byteStart,
          i + 1,
        ),
      )
      writeFileSync(fmp4Path, concat(init, ...frags))
      // Must decode every frame with zero ffmpeg errors.
      execFileSync("ffmpeg", ["-v", "error", "-i", fmp4Path, "-f", "null", "-"])

      // Stream-copy mid-GOP trim has editMediaTime > openingMinPts -> must return null.
      const trimBytes = new Uint8Array(readFileSync(trimPath))
      const trimLoc = mp4.locateMoov(trimBytes, trimBytes.byteLength)
      if (trimLoc.status === "ready") {
        assert.equal(
          mp4.parseMp4VideoTrack(
            trimBytes.subarray(trimLoc.moovStart, trimLoc.moovEnd),
            {
              moovEndOffset: trimLoc.moovEnd,
              totalFileSize: trimBytes.byteLength,
            },
          ),
          null,
        )
      }
    } finally {
      rmSync(dir, { recursive: true, force: true })
    }
  })
})
