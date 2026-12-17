import { createContext, createStore, useContext } from "solid-js"

export type LoadStatus =
  | { kind: "loading" }
  | { kind: "ready" }
  | { kind: "error"; message: string }

/**
 * Playback state for one player. Store reads are per property, so the
 * per-frame clock updates the timeline rather than the whole player.
 */
type PlayerState = {
  status: LoadStatus
  buffering: boolean
  duration: number
  currentTime: number
  /** The buffered range around the playhead. */
  bufferedStart: number
  bufferedEnd: number
  playing: boolean
  playbackRate: number
  /**
   * The poster stands in for the media until the viewer's own frame is on
   * screen — playback starting, or a seek they asked for. The first decoded
   * frame is the media's opening frame, so uncovering it while the video is
   * still parked at the start swaps one still for another and reads as the
   * clip having two thumbnails.
   */
  posterHeld: boolean
  /** Whether the current source has put a frame on screen. */
  hasRenderedFrame: boolean
  chromeVisible: boolean
}

/**
 * The store plus a synchronous mirror. Store writes only show after the
 * flush, but handlers run back to back inside one event (a seek right after
 * a play), so they read and write through `get`/`set`, which see each
 * write at once; rendering reads `state`.
 */
export type PlayerStore = {
  state: PlayerState
  get: () => PlayerState
  set: (patch: Partial<PlayerState>) => void
}

function initialPlayerState(): PlayerState {
  return {
    status: { kind: "loading" },
    buffering: false,
    duration: 0,
    currentTime: 0,
    bufferedStart: 0,
    bufferedEnd: 0,
    playing: false,
    playbackRate: 1,
    posterHeld: true,
    hasRenderedFrame: false,
    chromeVisible: true,
  }
}

export function createPlayerStore(): PlayerStore {
  const [state, setState] = createStore<PlayerState>(initialPlayerState())
  const mirror = initialPlayerState()
  return {
    state,
    get: () => mirror,
    set: (patch) => {
      Object.assign(mirror, patch)
      setState((draft) => {
        Object.assign(draft, patch)
      })
    },
  }
}

const PlayerStoreContext = createContext<PlayerStore>()

export const PlayerStoreProvider = PlayerStoreContext

/** The enclosing player's state, read per property. */
export function usePlayerState(): PlayerState {
  return useContext(PlayerStoreContext).state
}
