import { readdir, readFile, writeFile } from "node:fs/promises"
import { join } from "node:path"
import { fileURLToPath, URL } from "node:url"
import { promisify } from "node:util"
import { brotliCompress, constants as zlibConstants, gzip } from "node:zlib"

import solid from "@solidjs/vite-plugin"
import tailwindcss from "@tailwindcss/vite"
import { defineConfig, loadEnv, type Plugin, type ProxyOptions } from "vite"

const DEFAULT_SERVER_URL = "http://localhost:2552"
const workspaceRoot = fileURLToPath(new URL("..", import.meta.url))

// api/web-serving.md section 2: the server looks for `<file>.br` and
// `<file>.gz` beside these extensions only.
const PRECOMPRESSED_EXTENSIONS = /\.(?:css|js|json|svg|txt|webmanifest)$/
// Below this, the encoded file saves less than a packet.
const PRECOMPRESS_MIN_BYTES = 1024
const brotli = promisify(brotliCompress)
const gzipAsync = promisify(gzip)

/**
 * Shared non-visual code. The header's search state and option hook are
 * named too: on their own they made two sub-1 KB requests on every page.
 */
const APP_CORE =
  /[\\/]web[\\/]src[\\/](?:(?:api|i18n[\\/](?:index|locales)|lib|ui[\\/](?:hooks|icons|lib))[\\/]|hooks[\\/]use-active-option\.ts$|components[\\/]search[\\/]app-search\.ts$)/
/**
 * Shared helpers that only lazy features use (editors, forms, search
 * results, passkey checks). They get their own chunk instead of riding in
 * app-core, which every page loads. The group ranks below app-core so that
 * the first-paint helpers these import stay in app-core rather than being
 * pulled in here (player-volume is left out: it would pull in the theme's
 * local-storage helper). Keep modules on the first-paint path out of this
 * list, or the first paint fetches this chunk too.
 */
const LAZY_HELPERS =
  /[\\/]web[\\/]src[\\/](?:lib[\\/](?:banner-layout|browser-download|browser-share|clip-queue-dismissal-queries|clip-view-tracking|form|form-validators|fullscreen|passkey-support|refresh-after-write|use-debounced-value|use-search-results)|ui[\\/]lib[\\/]field-control)\.tsx?$/

/**
 * Helpers only the editors use (the trim timeline's waveform). Out of both
 * groups above, they go with the editor code that imports them instead of
 * riding in app-lazy, which the clip viewer and the sign-in pages load too.
 */
const EDITOR_HELPERS = /[\\/]web[\\/]src[\\/]lib[\\/]media-waveform\.ts$/
/**
 * Hover-preview MP4 transmuxer and MSE streamer. Loaded on demand on the first
 * desktop card hover so first paint, mobile, and direct links never pay for it.
 */
const PREVIEW_STREAM =
  /[\\/]web[\\/]src[\\/]lib[\\/](?:mp4-fragment|preview-stream)\.ts$/

const PRIMARY_FONT_ASSET = /^assets\/mona-sans-latin-wght-normal-.*\.woff2$/

/**
 * Preloads the primary Latin UI font so the browser fetches it in parallel
 * with the stylesheet instead of waiting for CSS parsing and font discovery.
 */
function preloadPrimaryFont(): Plugin {
  return {
    name: "alloy:preload-primary-font",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler(_html, ctx) {
        if (!ctx.bundle) return
        const fontFile = Object.keys(ctx.bundle).find((file) =>
          PRIMARY_FONT_ASSET.test(file),
        )
        if (!fontFile) return
        return [
          {
            tag: "link",
            attrs: {
              rel: "preload",
              as: "font",
              type: "font/woff2",
              crossorigin: "",
              href: `/${fontFile}`,
            },
            injectTo: "head",
          },
        ]
      },
    },
  }
}

/**
 * Writes `.br` and `.gz` beside every compressible build file. The server
 * picks one per request from Accept-Encoding, so browsers download the
 * smallest form without any compression work at request time. index.html is
 * skipped: the server fills in a nonce and boot data on every request.
 */
function precompressAssets(): Plugin {
  let outDir = ""
  return {
    name: "alloy:precompress-assets",
    apply: "build",
    configResolved(config) {
      outDir = config.build.outDir
    },
    async closeBundle() {
      const files = await readdir(outDir, { recursive: true })
      await Promise.all(
        files
          .filter((file) => PRECOMPRESSED_EXTENSIONS.test(file))
          .map(async (file) => {
            const path = join(outDir, file)
            const source = await readFile(path)
            if (source.byteLength < PRECOMPRESS_MIN_BYTES) return
            const [br, gz] = await Promise.all([
              brotli(source, {
                params: {
                  [zlibConstants.BROTLI_PARAM_QUALITY]:
                    zlibConstants.BROTLI_MAX_QUALITY,
                  [zlibConstants.BROTLI_PARAM_SIZE_HINT]: source.byteLength,
                },
              }),
              gzipAsync(source, { level: zlibConstants.Z_BEST_COMPRESSION }),
            ])
            await Promise.all([
              br.byteLength < source.byteLength
                ? writeFile(`${path}.br`, br)
                : undefined,
              gz.byteLength < source.byteLength
                ? writeFile(`${path}.gz`, gz)
                : undefined,
            ])
          }),
      )
    },
  }
}

function normalizeServerUrl(value: string): string {
  const url = new URL(value)
  url.pathname = url.pathname.replace(/\/api\/?$/, "") || "/"
  url.search = ""
  url.hash = ""
  return url.toString().replace(/\/$/, "")
}

function apiProxy(mode: string): ProxyOptions {
  const env = loadEnv(mode, process.cwd(), "")
  const target = normalizeServerUrl(
    env.VITE_SERVER_URL?.trim() || DEFAULT_SERVER_URL,
  )

  return {
    target,
    // Preserve the browser Origin for the CSRF and WebAuthn expectedOrigin
    // checks; changeOrigin only makes the upstream Host header match.
    changeOrigin: true,
    configure(proxy) {
      proxy.on("error", (_err, _req, res) => {
        // Vite otherwise turns a refused connection into an opaque 502. Answer
        // in the v1 error envelope so the app shows a real message.
        if ("writeHead" in res && !res.headersSent) {
          res.writeHead(503, { "Content-Type": "application/json" })
        }
        res.end(
          JSON.stringify({
            error: {
              code: "upstream_unavailable",
              message: `Could not reach the Alloy server at ${target}.`,
            },
          }),
        )
      })
    },
  }
}

export default defineConfig(({ mode }) => ({
  cacheDir: "../node_modules/.vite/web",
  clearScreen: false,
  publicDir: "../public",
  resolve: {
    tsconfigPaths: true,
  },
  // A pre-bundled @ui-sdk/core would be a second copy next to the one
  // @ui-sdk/solid loads, and its components throw in development.
  optimizeDeps: { exclude: ["@ui-sdk/core"] },
  server: {
    host: true,
    port: 5173,
    strictPort: true,
    // The API server owns CORS; Vite serves the app and proxies /api and discovery.
    cors: false,
    fs: { allow: [workspaceRoot] },
    proxy: {
      "/api": apiProxy(mode),
      "/.well-known/alloy": apiProxy(mode),
    },
  },
  preview: { host: true, port: 5173, strictPort: true },
  build: {
    // The server serves hashed files from /assets/* only (web-serving.md).
    assetsDir: "assets",
    target: "es2023",
    // The floor Tailwind 4 itself needs. At this floor the CSS keeps no
    // fallbacks for older engines (-0.8 KB brotli).
    cssTarget: ["chrome111", "safari16.4", "firefox128"],
    // Every browser above that floor but Safari 16 preloads modules natively,
    // and Safari 16 only loses the head start, not the modules.
    modulePreload: { polyfill: false },
    rolldownOptions: {
      treeshake: {
        // Icon factories in src/ui/icons/index.tsx are side-effect-free.
        manualPureFunctions: ["icon", "paths"],
      },
      output: {
        // Coalesce framework, UI primitives, and shared core helpers instead of
        // emitting dozens of <1 KiB micro-chunks that bloat modulepreload lists
        // and hurt Brotli compression. Heavy lazy features (settings, admin,
        // theme editor, waveform editor, video player, non-English catalogs)
        // stay in their own route/feature chunks.
        codeSplitting: {
          groups: [
            {
              name: "vendor-solid",
              test: /[\\/]node_modules[\\/](?:solid-js|@solidjs)[\\/]/,
              priority: 40,
            },
            {
              name: "vendor-ui",
              test: /[\\/]node_modules[\\/](?:@ui-sdk|@floating-ui|clsx|tailwind-merge|blurhash)[\\/]/,
              minShareCount: 8,
              priority: 30,
            },
            {
              name: "app-core",
              test: (id: string) =>
                APP_CORE.test(id) &&
                !LAZY_HELPERS.test(id) &&
                !EDITOR_HELPERS.test(id) &&
                !PREVIEW_STREAM.test(id),
              minShareCount: 2,
              priority: 20,
            },
            {
              name: "app-lazy",
              test: LAZY_HELPERS,
              minShareCount: 2,
              priority: 19,
            },
            {
              name: "ui-core",
              test: /[\\/]web[\\/]src[\\/]ui[\\/]components[\\/](?:alert-dialog|alloy-logo|avatar|button|chip|clip-card|dialog|feedback-button|game-icon|loading-state|media-placeholder|page-toolbar|skeleton|spinner|toast)/,
              minShareCount: 2,
              priority: 15,
            },
            {
              name: "feed-core",
              test: /[\\/]web[\\/]src[\\/]components[\\/](?:clip[\\/]clip-card|feedback[\\/](?:empty-state|list-footer)|routes[\\/](?:load-error|home[\\/]))/,
              minShareCount: 2,
              priority: 12,
            },
          ],
        },
      },
    },
  },
  plugins: [tailwindcss(), solid(), preloadPrimaryFont(), precompressAssets()],
}))
