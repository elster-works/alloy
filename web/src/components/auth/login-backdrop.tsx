import { query } from "@solidjs/router"
import { createMemo, Errored, For, Loading, Show } from "solid-js"

import { api } from "@/api/client"
import { clipThumbnailUrl } from "@/lib/clip-urls"
import { HalftoneBackdrop } from "@/ui/components/halftone"
import { useMediaQuery } from "@/ui/hooks/use-media-query"
import { cssVariables } from "@/ui/lib/css-properties"

interface LoginBackdropProps {
  enabled: boolean
  blurPx: number
  darkenOpacity: number
}

// The tiled wall is laid out larger than the viewport and rotated, so its edges
// stay off-screen as rows drift. Tuned to keep all four corners covered at a 15°
// slope.
const SLOPE_DEGREES = -15
// Enough rows to overflow the oversized, rotated stage so the corners stay
// covered at any viewport height.
const ROW_COUNT = 12
// Per-row scroll duration (seconds); alternating rows drift in opposite
// directions at slightly different speeds for an organic feel.
const ROW_DURATIONS = [62, 78, 70, 86, 66, 82, 74, 90, 68, 84, 72, 88] as const
// Minimum tiles in one marquee copy. A row only loops seamlessly if a single
// copy is wider than the (oversized, rotated) stage, so we recycle thumbnails
// up to this count before duplicating for the loop.
const MIN_TILES_PER_COPY = 16
// The auth form sits directly on the backdrop, so light themes show the wall at
// a fraction of its configured strength: dark copy loses contrast against image
// detail far faster than light copy does against a dark wash.
const LIGHT_WALL_OPACITY_RATIO = 0.35
// Tiles are at most 356 px wide and sit under the blur, so the 640 px copy
// covers them; one size per clip also lets repeated tiles share the download.
const TILE_THUMBNAIL_WIDTH = 640

const getLoginBackdrops = query(
  () => api.listLoginBackdrops(),
  "loginBackdrops",
)

/**
 * Give every row an alternating thumbnail sequence instead of partitioning the
 * clip set across rows. Offsetting each row prevents vertical bands of the same
 * clip while still keeping each marquee copy wide enough to loop cleanly.
 */
function buildRows(urls: string[], rowCount: number): string[][] {
  return Array.from({ length: rowCount }, (_, rowIndex) =>
    Array.from(
      { length: Math.max(MIN_TILES_PER_COPY, urls.length) },
      (_, tileIndex) => urls[(rowIndex + tileIndex) % urls.length] ?? "",
    ),
  )
}

function MarqueeRow(props: {
  urls: string[]
  durationSec: number
  reverse: boolean
  paused: boolean
}) {
  // Duplicate the row so translateX(-50%) lands on an identical frame for a
  // seamless loop.
  const tiles = () => [...props.urls, ...props.urls]
  return (
    <div class="flex h-[clamp(120px,15vh,200px)] shrink-0 overflow-hidden">
      <div
        class="flex h-full w-max gap-3 pr-3"
        style={{
          "animation-name": "login-backdrop-marquee",
          "animation-duration": `${props.durationSec}s`,
          "animation-timing-function": "linear",
          "animation-iteration-count": "infinite",
          "animation-direction": props.reverse ? "reverse" : "normal",
          "animation-play-state": props.paused ? "paused" : "running",
        }}
      >
        <For each={tiles()} keyed={false}>
          {(url) => (
            <div class="bg-foreground/5 aspect-video h-full shrink-0 overflow-hidden rounded-lg">
              <img
                src={url()}
                alt=""
                aria-hidden="true"
                draggable={false}
                loading="lazy"
                decoding="async"
                class="h-full w-full object-cover"
              />
            </div>
          )}
        </For>
      </div>
    </div>
  )
}

/**
 * Jellyfin-inspired login backdrop: a live wall of public clip thumbnails laid
 * out in several rows that slowly scroll in alternating directions, the whole
 * grid sloped 15° and blurred behind the login form, then faded into the active
 * theme's surface so the form stays readable. No server-side compositing —
 * thumbnails load directly from the clip thumbnail endpoint. While it's off,
 * the page shows {@link HalftoneBackdrop}.
 */
export function LoginBackdrop(props: LoginBackdropProps) {
  return (
    <Show when={props.enabled} fallback={<HalftoneBackdrop />}>
      {/* The wall is decoration: it never holds the page, and a failed read
          or a server without public clips shows the dots. */}
      <Errored fallback={<HalftoneBackdrop />}>
        <Loading fallback={null}>
          <BackdropWall
            blurPx={props.blurPx}
            darkenOpacity={props.darkenOpacity}
          />
        </Loading>
      </Errored>
    </Show>
  )
}

function BackdropWall(props: { blurPx: number; darkenOpacity: number }) {
  const reducedMotion = useMediaQuery("(prefers-reduced-motion: reduce)")
  const backdrops = createMemo(() => getLoginBackdrops())
  const urls = createMemo(() =>
    backdrops().items.map((clip) =>
      clipThumbnailUrl(clip.id, clip.thumbVersion, TILE_THUMBNAIL_WIDTH),
    ),
  )
  const rows = createMemo(() => buildRows(urls(), ROW_COUNT))

  return (
    <Show when={urls().length > 0} fallback={<HalftoneBackdrop />}>
      <div class="bg-surface-sunken pointer-events-none absolute inset-0 overflow-hidden">
        <div
          class="login-backdrop-wall absolute top-1/2 left-1/2 flex h-[170%] w-[170%] flex-col justify-center gap-3"
          style={cssVariables({
            // Fading the wall into the themed surface reads in dark like a
            // full-strength wall under a scrim, and it gives the light theme
            // one knob to cap the wall without touching admin config.
            "--login-wall-opacity": 1 - props.darkenOpacity,
            transform: `translate(-50%, -50%) rotate(${SLOPE_DEGREES}deg)`,
            filter: props.blurPx > 0 ? `blur(${props.blurPx}px)` : undefined,
          })}
        >
          <For each={rows()} keyed={false}>
            {(rowUrls, i) => (
              <MarqueeRow
                urls={rowUrls()}
                durationSec={ROW_DURATIONS[i % ROW_DURATIONS.length] ?? 70}
                reverse={i % 2 === 1}
                paused={reducedMotion()}
              />
            )}
          </For>
        </div>
        <style>{`
          .login-backdrop-wall {
            opacity: var(--login-wall-opacity);
          }
          :root.light .login-backdrop-wall {
            opacity: calc(var(--login-wall-opacity) * ${LIGHT_WALL_OPACITY_RATIO});
          }
          @keyframes login-backdrop-marquee {
            from { transform: translateX(0) }
            to { transform: translateX(-50%) }
          }
        `}</style>
      </div>
    </Show>
  )
}
