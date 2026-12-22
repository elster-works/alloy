import { join } from "node:path"

import solidPlugin from "@solidjs/vite-plugin"
import { createServer, type InlineConfig, type ViteDevServer } from "vite"

const srcDir = join(import.meta.dirname, "..")

export interface TestVite {
  load: <T>(modulePath: string) => Promise<T>
  close: () => Promise<void>
}

/**
 * Starts a headless Vite module runner for `node --test` unit tests that import
 * TypeScript modules using the `@/` alias or Solid reactive primitives.
 */
export async function createTestVite(
  options: { solid?: boolean; solidPlugin?: boolean } = {},
): Promise<TestVite> {
  const solid = Boolean(options.solid || options.solidPlugin)
  const config: InlineConfig = {
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "silent",
    optimizeDeps: { noDiscovery: true },
    resolve: { alias: { "@": srcDir } },
    server: { middlewareMode: true, ws: false },
  }
  if (options.solidPlugin) {
    config.plugins = [solidPlugin()]
  }
  if (solid) {
    config.resolve = { alias: { "@": srcDir }, conditions: ["browser"] }
    config.ssr = {
      noExternal: ["solid-js", "@solidjs/router", "@solidjs/web"],
      resolve: { conditions: ["browser"] },
    }
  }
  const server: ViteDevServer = await createServer(config)
  return {
    load<T>(modulePath: string): Promise<T> {
      const target = modulePath.startsWith("@/")
        ? join(srcDir, modulePath.slice(2))
        : modulePath
      // SAFETY: callers pass the matching module namespace type for `modulePath`.
      return server.ssrLoadModule(target) as Promise<T>
    },
    close: () => server.close(),
  }
}
