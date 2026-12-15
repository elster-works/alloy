import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import type * as SolidModule from "solid-js"
import { createServer, type ViteDevServer } from "vite"

import type * as I18nModule from "@/i18n"
import type * as MediaWaveformModule from "@/lib/media-waveform"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let solidMod: typeof SolidModule
let waveformMod: typeof MediaWaveformModule
let i18nMod: typeof I18nModule

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    resolve: {
      alias: { "@": srcDir },
      conditions: ["browser"],
    },
    ssr: {
      noExternal: ["solid-js"],
      resolve: { conditions: ["browser"] },
    },
    server: { middlewareMode: true, ws: false },
  })
  // SAFETY: ssrLoadModule returns the evaluated module namespace for these exact modules.
  solidMod = (await server.ssrLoadModule("solid-js")) as typeof SolidModule
  // SAFETY: ssrLoadModule returns the evaluated module namespace for these exact files.
  waveformMod = (await server.ssrLoadModule(
    join(srcDir, "lib/media-waveform.ts"),
  )) as typeof MediaWaveformModule
  // SAFETY: ssrLoadModule returns the evaluated module namespace for these exact files.
  i18nMod = (await server.ssrLoadModule(
    join(srcDir, "i18n/index.ts"),
  )) as typeof I18nModule
})

after(async () => {
  await server.close()
})

/** Builds a minimal MP4 byte buffer containing an ftyp box and a moov/hdlr box. */
function buildMp4WithHandler(handler: string): Uint8Array<ArrayBuffer> {
  // ftyp (12 bytes): size=12, type='ftyp', brand='isom'
  // moov (24 bytes): size=24, type='moov', then 16-byte hdlr payload:
  //   'hdlr' (4) + version/flags (4) + pre_defined (4) + handler_type (4)
  const buffer = new ArrayBuffer(36)
  const bytes = new Uint8Array(buffer)
  const view = new DataView(buffer)
  const writeAscii = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i++) {
      bytes[offset + i] = text.charCodeAt(i)
    }
  }
  view.setUint32(0, 12)
  writeAscii(4, "ftyp")
  writeAscii(8, "isom")

  view.setUint32(12, 24)
  writeAscii(16, "moov")
  writeAscii(20, "hdlr")
  writeAscii(32, handler)
  return bytes
}

async function waitUntil(
  check: () => boolean,
  timeoutMs = 1000,
): Promise<void> {
  const deadline = Date.now() + timeoutMs
  while (!check()) {
    if (Date.now() > deadline) {
      throw new Error("Timed out waiting for waveform state")
    }
    await new Promise((resolve) => setTimeout(resolve, 5))
  }
}

describe("clipHasNoAudioTrack", () => {
  it("returns true only when probed video metadata confirms no audio stream", () => {
    assert.equal(
      waveformMod.clipHasNoAudioTrack({
        mediaKind: "video",
        waveformVersion: null,
        sourceVideoCodec: "hevc",
        sourceAudioCodec: null,
      }),
      true,
    )
  })

  it("returns false when audio codec exists but waveform is missing", () => {
    assert.equal(
      waveformMod.clipHasNoAudioTrack({
        mediaKind: "video",
        waveformVersion: null,
        sourceVideoCodec: "h264",
        sourceAudioCodec: "aac",
      }),
      false,
    )
  })

  it("returns false when video metadata has not been probed yet", () => {
    assert.equal(
      waveformMod.clipHasNoAudioTrack({
        mediaKind: "video",
        waveformVersion: null,
        sourceVideoCodec: null,
        sourceAudioCodec: null,
      }),
      false,
    )
  })

  it("returns false when a waveform version is present or media is an image", () => {
    assert.equal(
      waveformMod.clipHasNoAudioTrack({
        mediaKind: "video",
        waveformVersion: "cd35638687d41f93",
        sourceVideoCodec: "hevc",
        sourceAudioCodec: null,
      }),
      false,
    )
    assert.equal(
      waveformMod.clipHasNoAudioTrack({
        mediaKind: "image",
        waveformVersion: null,
        sourceVideoCodec: "hevc",
        sourceAudioCodec: null,
      }),
      false,
    )
  })
})

describe("waveformStatusLabel", () => {
  it("distinguishes no-audio from unavailable in English and German", async () => {
    i18nMod.setClientLocale("en")
    assert.equal(waveformMod.waveformStatusLabel("ready"), null)
    assert.equal(waveformMod.waveformStatusLabel("loading"), "Loading…")
    assert.equal(waveformMod.waveformStatusLabel("no-audio"), "No audio track")
    assert.equal(waveformMod.waveformStatusLabel("empty"), "Unavailable")
    assert.equal(waveformMod.waveformStatusLabel("error"), "Unavailable")

    await i18nMod.loadLocaleCatalog("de")
    i18nMod.setClientLocale("de")
    assert.equal(waveformMod.waveformStatusLabel("ready"), null)
    assert.equal(waveformMod.waveformStatusLabel("loading"), "Wird geladen…")
    assert.equal(waveformMod.waveformStatusLabel("no-audio"), "Keine Audiospur")
    assert.equal(waveformMod.waveformStatusLabel("empty"), "Nicht verfügbar")
    assert.equal(waveformMod.waveformStatusLabel("error"), "Nicht verfügbar")

    i18nMod.setClientLocale("en")
  })
})

describe("useMediaWaveform", () => {
  it("reports no-audio when metadata confirms no audio track without fetching", () => {
    const originalFetch = globalThis.fetch
    let fetchCalls = 0
    // SAFETY: test double intercepts unexpected fetch calls and is restored in finally.
    globalThis.fetch = (() => {
      fetchCalls++
      return Promise.reject(new Error("unexpected fetch"))
    }) as typeof fetch

    try {
      solidMod.createRoot((dispose) => {
        const [noAudio, setNoAudio] = solidMod.createSignal(false)
        const state = waveformMod.useMediaWaveform(
          () => null,
          () => null,
          () => 121_000,
          noAudio,
        )
        assert.equal(state().status, "empty")
        assert.equal(state().durationMs, 121_000)

        setNoAudio(true)
        solidMod.flush()
        assert.equal(state().status, "no-audio")
        assert.equal(state().hasAudio, false)
        assert.equal(state().durationMs, 121_000)
        assert.equal(fetchCalls, 0)
        dispose()
      })
    } finally {
      globalThis.fetch = originalFetch
    }
  })

  it("reports no-audio for a local silent MP4 and error when decoding fails", async () => {
    const silentMp4 = new Blob([buildMp4WithHandler("vide")], {
      type: "video/mp4",
    })
    await new Promise<void>((resolve, reject) => {
      solidMod.createRoot((dispose) => {
        const state = waveformMod.useMediaWaveform(
          () => silentMp4,
          () => "test:silent-mp4",
          () => 5_000,
        )
        solidMod.flush()
        void waitUntil(() => state().status !== "loading")
          .then(() => {
            assert.equal(state().status, "no-audio")
            assert.equal(state().hasAudio, false)
            assert.equal(state().durationMs, 5_000)
            dispose()
            resolve()
          })
          .catch((error: unknown) => {
            dispose()
            reject(error)
          })
      })
    })

    const mp4WithSound = new Blob([buildMp4WithHandler("soun")], {
      type: "video/mp4",
    })
    await new Promise<void>((resolve, reject) => {
      solidMod.createRoot((dispose) => {
        const state = waveformMod.useMediaWaveform(
          () => mp4WithSound,
          () => "test:undecodable-mp4",
          () => 5_000,
        )
        solidMod.flush()
        void waitUntil(() => state().status !== "loading")
          .then(() => {
            assert.equal(state().status, "error")
            dispose()
            resolve()
          })
          .catch((error: unknown) => {
            dispose()
            reject(error)
          })
      })
    })
  })
})
