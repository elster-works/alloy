import type { JSX } from "@solidjs/web"
import { Match, Switch } from "solid-js"

import { t } from "@/i18n"
import { Spinner } from "@/ui/components/spinner"
import { CLIP_MEDIA_BACKGROUND_CLASS } from "@/ui/lib/media-frame"
import { cn } from "@/ui/lib/utils"

import { handlePlayerKeyDown, type VideoKeyCommand } from "./video-keyboard"
import { usePlayerFocusRing } from "./video-player-focus"
import { type LoadStatus, usePlayerState } from "./video-player-store"

export { ChromeBar } from "./video-player-chrome"

type DivHandler<E extends Event> = JSX.EventHandler<HTMLDivElement, E>

/**
 * The shortcuts work while the player has focus, so it shows when Tab puts
 * focus there. The ring sits over the media: the shell clips anything outside
 * its box.
 */
const PLAYER_FOCUS_CLASS_NAME = cn(
  "focus:outline-none",
  "after:pointer-events-none after:absolute after:inset-0 after:z-50 after:rounded-[inherit]",
  "data-[focus-ring=true]:after:ring-2 data-[focus-ring=true]:after:ring-ring data-[focus-ring=true]:after:ring-inset",
)

export function BareShell(props: {
  containerRef?: (element: HTMLDivElement) => void
  class?: string
  status: LoadStatus
  buffering?: boolean
  loadingLabel?: string
  aspectRatio?: number
  maxDisplayHeight?: string
  onKeyCommand: VideoKeyCommand
  enableHorizontalSeekShortcuts?: boolean
  children: JSX.Element
}) {
  const focusRing = usePlayerFocusRing()

  return (
    <div
      ref={props.containerRef}
      data-slot="video-player"
      data-mode="bare"
      role="group"
      aria-label={t("Video player")}
      tabindex={0}
      data-focus-ring={focusRing.visible() ? "true" : "false"}
      onFocus={focusRing.onFocus}
      onBlur={focusRing.onBlur}
      onKeyDown={(event) =>
        handlePlayerKeyDown(event, event.currentTarget, props.onKeyCommand, {
          enableHorizontalSeek: props.enableHorizontalSeekShortcuts ?? true,
        })
      }
      class={cn(
        "relative isolate w-full overflow-hidden",
        CLIP_MEDIA_BACKGROUND_CLASS,
        props.maxDisplayHeight && "mx-auto",
        !props.aspectRatio && "aspect-video",
        PLAYER_FOCUS_CLASS_NAME,
        props.class,
      )}
      style={videoPlayerSizingStyle(props.aspectRatio, props.maxDisplayHeight)}
    >
      {props.children}
      <LoadOverlay
        status={props.status}
        buffering={props.buffering}
        loadingLabel={props.loadingLabel}
      />
    </div>
  )
}

export function ChromeShell(props: {
  containerRef: (element: HTMLDivElement) => void
  class?: string
  aspectRatio?: number
  maxDisplayHeight?: string
  playing: boolean
  onPointerMove?: DivHandler<PointerEvent>
  onPointerLeave?: DivHandler<PointerEvent>
  isFullscreen: boolean
  onKeyCommand: VideoKeyCommand
  enableHorizontalSeekShortcuts?: boolean
  /** Chrome controls rendered inside the media viewport. */
  bar?: JSX.Element
  children: JSX.Element
}) {
  // Mirrored onto the root so surrounding overlays can fade with the chrome.
  const state = usePlayerState()
  const focusRing = usePlayerFocusRing()
  // The shell owns the aspect-ratio so there is a single rounded box defining
  // the video area; the media frame simply fills it. Re-deriving the media
  // height from its own `aspect-ratio` would create a second, independently
  // rounded box that can disagree with the shell by a sub-pixel and leave a
  // thin gap between the video and the bottom chrome shadow.
  const mediaSizingStyle = (): JSX.CSSProperties | undefined =>
    props.isFullscreen ? undefined : { flex: "1 1 0", "min-height": 0 }

  return (
    <div
      ref={props.containerRef}
      data-slot="video-player"
      data-mode="chrome"
      data-playing={props.playing ? "true" : "false"}
      data-chrome={state.chromeVisible ? "visible" : "hidden"}
      data-fullscreen={props.isFullscreen ? "true" : "false"}
      role="group"
      aria-label={t("Video player")}
      tabindex={0}
      data-focus-ring={focusRing.visible() ? "true" : "false"}
      onFocus={focusRing.onFocus}
      onBlur={focusRing.onBlur}
      onKeyDown={(event) =>
        handlePlayerKeyDown(event, event.currentTarget, props.onKeyCommand, {
          enableHorizontalSeek: props.enableHorizontalSeekShortcuts ?? true,
        })
      }
      onPointerMove={(event) => props.onPointerMove?.(event)}
      onPointerLeave={(event) => props.onPointerLeave?.(event)}
      style={mediaShellSizingStyle(
        props.aspectRatio,
        props.maxDisplayHeight,
        props.isFullscreen,
      )}
      class={cn(
        "group/video relative isolate flex w-full flex-col overflow-hidden select-none",
        CLIP_MEDIA_BACKGROUND_CLASS,
        props.isFullscreen && "h-dvh w-dvw",
        !props.aspectRatio && !props.isFullscreen && "aspect-video",
        props.maxDisplayHeight && !props.isFullscreen && "mx-auto",
        PLAYER_FOCUS_CLASS_NAME,
        props.class,
      )}
    >
      <div
        data-slot="video-player-media"
        class={cn(
          "relative min-h-0 w-full overflow-hidden",
          CLIP_MEDIA_BACKGROUND_CLASS,
          props.isFullscreen && "flex-1",
        )}
        style={mediaSizingStyle()}
      >
        <div data-slot="video-player-frame" class="absolute inset-0">
          {props.children}
        </div>
        {props.bar}
      </div>
    </div>
  )
}

function videoPlayerSizingStyle(
  aspectRatio: number | undefined,
  maxDisplayHeight: string | undefined,
): JSX.CSSProperties | undefined {
  if (!aspectRatio && !maxDisplayHeight) return undefined
  if (!maxDisplayHeight) {
    return aspectRatio ? { "aspect-ratio": String(aspectRatio) } : undefined
  }

  if (maxDisplayHeight === "100%") {
    if (!aspectRatio) {
      return { "max-height": "100%", "max-width": "100%" }
    }
    return {
      "aspect-ratio": String(aspectRatio),
      height: "100%",
      width: "auto",
      "max-height": "100%",
      "max-width": "100%",
      "margin-inline": "auto",
    }
  }

  const style: JSX.CSSProperties = {
    "max-height": maxDisplayHeight,
    width: aspectRatio
      ? `min(100%, calc(${maxDisplayHeight} * ${aspectRatio}))`
      : undefined,
  }
  if (aspectRatio) style["aspect-ratio"] = String(aspectRatio)
  return style
}

function mediaShellSizingStyle(
  aspectRatio: number | undefined,
  maxDisplayHeight: string | undefined,
  isFullscreen: boolean,
): JSX.CSSProperties | undefined {
  if (isFullscreen) return undefined
  if (!aspectRatio && !maxDisplayHeight) return undefined

  const style: JSX.CSSProperties = {}
  if (aspectRatio) style["aspect-ratio"] = String(aspectRatio)

  if (maxDisplayHeight === "100%") {
    style.height = "100%"
    style["max-height"] = "100%"
    style["max-width"] = "100%"
    if (aspectRatio) {
      style.width = "auto"
      style["margin-inline"] = "auto"
    }
    return style
  }

  if (maxDisplayHeight) {
    style["max-height"] = maxDisplayHeight
    if (aspectRatio) {
      style.width = `min(100%, calc(${maxDisplayHeight} * ${aspectRatio}))`
    }
    return style
  }

  // Aspect-ratio only: the shell derives its height from its own width, unless
  // the parent supplies an explicit height (e.g. the clip modal's `h-full`),
  // which then wins and the ratio is satisfied by the box it's placed in.
  return style
}

export function LoadOverlay(props: {
  status: LoadStatus
  buffering?: boolean
  loadingLabel?: string
}) {
  const errorMessage = () =>
    props.status.kind === "error" ? props.status.message : null
  const loading = () => props.status.kind !== "ready" || props.buffering

  return (
    <Switch>
      <Match when={errorMessage()}>
        {(message) => (
          <div class="text-foreground-muted pointer-events-none absolute inset-0 grid place-items-center text-center text-xs">
            <span class="border-border-strong bg-surface-raised text-foreground max-w-[80%] rounded-xl border px-3 py-2 shadow-md">
              {message()}
            </span>
          </div>
        )}
      </Match>
      <Match when={loading() && props.loadingLabel}>
        {(label) => (
          <div class="pointer-events-none absolute inset-0 z-10 grid place-items-center bg-black/10 text-center text-xs text-white">
            <span class="flex items-center gap-2 rounded-full border border-white/15 bg-black px-3 py-2 shadow-lg">
              <Spinner class="size-4" />
              <span>{label()}</span>
            </span>
          </div>
        )}
      </Match>
      <Match when={loading()}>
        <div class="text-foreground-muted pointer-events-none absolute inset-0 grid place-items-center bg-transparent text-center text-xs">
          <span class="grid size-10 place-items-center">
            <Spinner class="size-5" />
          </span>
        </div>
      </Match>
    </Switch>
  )
}
