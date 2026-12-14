import { createEffect, createUniqueId, onSettled } from "solid-js"

import { useEventListener } from "@/ui/hooks/use-event-listener"

import {
  handleVideoKeyCommand,
  shouldHandleGlobalVideoShortcut,
  type VideoKeyCommand,
} from "./video-player-shell"

let activeVideoPlayerId: string | null = null

function setActiveVideoPlayer(id: string | null): void {
  activeVideoPlayerId = id
}

function releaseActiveVideoPlayer(id: string): void {
  if (activeVideoPlayerId === id) activeVideoPlayerId = null
}

interface ActiveVideoPlayerOptions {
  autoPlay: () => boolean
  controls: () => boolean
  container: () => HTMLDivElement | undefined
  enableHorizontalSeekShortcuts: () => boolean
  keyCommand: VideoKeyCommand
}

export function useActiveVideoPlayer(options: ActiveVideoPlayerOptions) {
  const playerId = createUniqueId()

  const activatePlayer = () => setActiveVideoPlayer(playerId)

  const focusPlayerContainer = () => {
    activatePlayer()
    options.container()?.focus({ preventScroll: true })
  }

  useEventListener(
    window,
    "keydown",
    (event) => {
      if (activeVideoPlayerId !== playerId) return
      const container = options.container() ?? null
      if (!shouldHandleGlobalVideoShortcut(event, container)) return
      if (
        handleVideoKeyCommand(event, options.keyCommand, {
          enableHorizontalSeek: options.enableHorizontalSeekShortcuts(),
        })
      ) {
        container?.focus({ preventScroll: true })
      }
    },
    true,
  )

  createEffect(
    () => !options.autoPlay() && options.controls(),
    (passive) => {
      if (passive) return
      setActiveVideoPlayer(playerId)
      return () => releaseActiveVideoPlayer(playerId)
    },
  )

  // Players activated by pointer or focus aren't covered by the effect above.
  onSettled(() => () => releaseActiveVideoPlayer(playerId))

  return { activatePlayer, focusPlayerContainer }
}
