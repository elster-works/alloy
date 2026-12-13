import {
  createEffect,
  createMemo,
  createRoot,
  createSignal,
  onSettled,
} from "solid-js"

import { apiUrl } from "@/api/client"
import type { Clip, QueueClip, QueueEvent } from "@/api/schema.gen"

import { clipListEdits, invalidateClipCaches } from "./clip-queries"
import { type ContractJsonValue, isObjectRecord } from "./contracts"
import { currentUser, recheckSession } from "./session"

/**
 * The signed-in user's upload queue, kept current by the server-sent events
 * of `streamClipQueueEvents` (`GET /me/clip-queue/events`).
 *
 * A module-level store: the stream is open while at least one component
 * that called `useUploadQueueStream()` is mounted and someone is signed in,
 * and closes when the last one unmounts or the session ends. A dropped
 * stream is reopened after a short, growing wait, and one the server
 * refuses with `429` (too many open streams) after its `Retry-After`; each
 * connection starts with a fresh `snapshot`. A tab hidden for a couple of
 * minutes closes its stream until it is shown again. A `401` re-checks the
 * session.
 *
 * Every queue change is also applied to mounted clip lists through
 * `clipListEdits`, and a finished encode refetches the clip caches.
 */

// Null until the first snapshot of the current connection's user arrives.
const [queue, setQueue] = createSignal<QueueClip[] | null>(null, {
  ownedWrite: true,
})
const [consumers, setConsumers] = createSignal(0, { ownedWrite: true })

/**
 * The queue, newest first (the server's order). Empty before the first
 * snapshot and while signed out.
 */
export function uploadQueue(): QueueClip[] {
  return queue() ?? []
}

/** Whether the current connection has delivered its first snapshot. */
export function uploadQueueLoaded(): boolean {
  return queue() !== null
}

/** Changes the local copy of the queue (optimistic removal after a cancel). */
export function updateUploadQueue(
  update: (rows: QueueClip[]) => QueueClip[],
): void {
  setQueue((rows) => (rows ? update(rows) : rows))
}

/** Drops a clip from the local queue at once, e.g. after cancelling it. */
export function removeUploadQueueClip(clipId: string): void {
  updateUploadQueue((rows) =>
    applyQueueEvent(rows, { type: "remove", id: clipId }),
  )
}

/**
 * Keeps the queue stream open while the calling component is mounted (and
 * a user is signed in). Read the queue with `uploadQueue()`.
 */
export function useUploadQueueStream(): void {
  onSettled(() => {
    setConsumers((count) => count + 1)
    return () => setConsumers((count) => count - 1)
  })
}

function applyQueueEvent(prev: QueueClip[], event: QueueEvent): QueueClip[] {
  switch (event.type) {
    case "upsert": {
      const existing = prev.findIndex((row) => row.id === event.clip.id)
      // New row: prepend so it slots in at the top, matching the server.
      if (existing === -1) return [event.clip, ...prev]
      const next = prev.slice()
      next[existing] = event.clip
      return next
    }
    case "progress": {
      const existing = prev.findIndex((row) => row.id === event.id)
      const row = prev[existing]
      if (!row || row.encodeProgress === event.encodeProgress) return prev
      const next = prev.slice()
      next[existing] = { ...row, encodeProgress: event.encodeProgress }
      return next
    }
    case "remove": {
      const filtered = prev.filter((row) => row.id !== event.id)
      return filtered.length === prev.length ? prev : filtered
    }
  }
}

function queueClipPatch(row: QueueClip): Partial<Clip> {
  return {
    status: row.status,
    encodeActive: row.encodeActive,
    encodeProgress: row.encodeProgress,
    encodeStage: row.encodeStage,
    encodeTier: row.encodeTier,
    encodeTierIndex: row.encodeTierIndex,
    encodeTierCount: row.encodeTierCount,
    failureReason: row.failureReason,
  }
}

/** Patches lists; true when the row's encode just finished. */
function syncQueueClip(
  previous: QueueClip | undefined,
  current: QueueClip,
): boolean {
  clipListEdits.emit({ id: current.id, patch: queueClipPatch(current) })
  return Boolean(previous && previous.encodeActive && !current.encodeActive)
}

// --- payload parsing (the stream is runtime input) -------------------------

function isQueueClip(value: unknown): value is QueueClip {
  return (
    isObjectRecord(value) &&
    typeof value.id === "string" &&
    typeof value.status === "string" &&
    typeof value.encodeActive === "boolean" &&
    typeof value.encodeProgress === "number"
  )
}

function parseJson(data: string): ContractJsonValue {
  try {
    return JSON.parse(data)
  } catch {
    return null
  }
}

function parseSnapshot(data: string): QueueClip[] | null {
  const value = parseJson(data)
  if (!Array.isArray(value)) return null
  return value.filter(isQueueClip)
}

function parseEvent(data: string): QueueEvent | null {
  const value = parseJson(data)
  if (!isObjectRecord(value)) return null
  if (value.type === "upsert" && isQueueClip(value.clip)) {
    return { type: "upsert", clip: value.clip }
  }
  if (typeof value.id !== "string") return null
  if (value.type === "progress" && typeof value.encodeProgress === "number") {
    return {
      type: "progress",
      id: value.id,
      encodeProgress: value.encodeProgress,
    }
  }
  if (value.type === "remove") return { type: "remove", id: value.id }
  return null
}

// --- connection ------------------------------------------------------------

/** Wait before reconnecting a dropped stream; doubles up to the cap. */
const RECONNECT_MS = 3_000
const RECONNECT_CAP_MS = 30_000
/** The server's `Retry-After` for the per-user stream cap, when it sends none. */
const RATE_LIMIT_RETRY_MS = 30_000
/** A tab hidden this long gives its stream up until it is shown again. */
const HIDDEN_CLOSE_MS = 120_000

type StreamEnd =
  /** 401: the session is gone. */
  | "unauthorized"
  /** Dropped, refused or ended; `retryAfterMs` when the server named a wait. */
  | { retryAfterMs: number | null }

/**
 * Reads the event stream until it ends. `fetch`, not `EventSource`: an
 * `EventSource` stops for good on any non-200 and hides the status, so a
 * tab over the stream cap (`429` with `Retry-After`) would stay without a
 * queue until reload.
 */
async function readStream(
  signal: AbortSignal,
  onOpen: () => void,
  onEvent: (event: string, data: string) => void,
): Promise<StreamEnd> {
  const response = await fetch(apiUrl("streamClipQueueEvents"), {
    headers: { Accept: "text/event-stream" },
    cache: "no-store",
    signal,
  })
  if (response.status === 401) return "unauthorized"
  if (response.status === 429) {
    const seconds = Number(response.headers.get("Retry-After"))
    return {
      retryAfterMs:
        Number.isFinite(seconds) && seconds > 0
          ? seconds * 1000
          : RATE_LIMIT_RETRY_MS,
    }
  }
  if (!response.ok || !response.body) return { retryAfterMs: null }
  onOpen()

  // Every message is an `event:` line, one `data:` line and a blank line.
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ""
  let event = "message"
  let data: string | null = null
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return { retryAfterMs: null }
    buffer += value
    for (;;) {
      const end = buffer.indexOf("\n")
      if (end === -1) break
      const line = buffer.slice(0, end).replace(/\r$/, "")
      buffer = buffer.slice(end + 1)
      if (line === "") {
        if (data !== null) onEvent(event, data)
        event = "message"
        data = null
      } else if (line.startsWith("event:")) {
        event = line.slice(6).trim()
      } else if (line.startsWith("data:")) {
        const chunk = line.slice(5).replace(/^ /, "")
        data = data === null ? chunk : `${data}\n${chunk}`
      }
    }
  }
}

function connect(): () => void {
  const onSnapshot = (payload: string) => {
    const snapshot = parseSnapshot(payload)
    if (!snapshot) return
    const previousById = new Map(queue()?.map((row) => [row.id, row]))
    let completed = false
    for (const row of snapshot) {
      completed = syncQueueClip(previousById.get(row.id), row) || completed
    }
    setQueue(snapshot)
    if (completed) invalidateClipCaches()
  }

  const onDelta = (payload: string) => {
    const event = parseEvent(payload)
    if (!event) return
    const rows = queue() ?? []
    const eventClipId = event.type === "upsert" ? event.clip.id : event.id
    const previous = rows.find((row) => row.id === eventClipId)
    setQueue(applyQueueEvent(rows, event))

    if (event.type === "upsert") {
      if (syncQueueClip(previous, event.clip)) invalidateClipCaches()
    } else if (event.type === "progress") {
      clipListEdits.emit({
        id: event.id,
        patch: { encodeProgress: event.encodeProgress },
      })
    } else if (previous) {
      // A dismissed clip also leaves the queue when re-encoding finishes.
      invalidateClipCaches()
    }
  }

  // `heartbeat` only keeps the connection alive.
  const onEvent = (event: string, payload: string) => {
    if (event === "snapshot") onSnapshot(payload)
    else if (event === "upsert" || event === "progress" || event === "remove") {
      onDelta(payload)
    }
  }

  let closed = false
  // Set while the tab has been hidden for long; the stream is given up so
  // idle tabs do not add up to the server's per-user stream cap.
  let paused = false
  let controller: AbortController | null = null
  let retryTimer: number | null = null
  let hiddenTimer: number | null = null
  let failures = 0

  const clearRetry = () => {
    if (retryTimer === null) return
    window.clearTimeout(retryTimer)
    retryTimer = null
  }

  const open = async () => {
    if (closed || paused || controller) return
    clearRetry()
    const current = new AbortController()
    controller = current
    let end: StreamEnd
    try {
      end = await readStream(
        current.signal,
        () => {
          failures = 0
        },
        onEvent,
      )
    } catch {
      // The network dropped, or this connection was aborted.
      end = { retryAfterMs: null }
    }
    if (controller !== current) return
    controller = null
    if (closed || paused) return
    if (end === "unauthorized") {
      // The server ends the stream once the session is gone. The re-check
      // signs this client out, which also ends this connection.
      recheckSession()
      return
    }
    failures += 1
    const backoff = Math.min(
      RECONNECT_MS * 2 ** (failures - 1),
      RECONNECT_CAP_MS,
    )
    retryTimer = window.setTimeout(() => {
      retryTimer = null
      void open()
    }, end.retryAfterMs ?? backoff)
  }

  const abort = () => {
    clearRetry()
    const current = controller
    controller = null
    current?.abort()
  }

  const onVisibilityChange = () => {
    if (document.visibilityState === "hidden") {
      hiddenTimer ??= window.setTimeout(() => {
        hiddenTimer = null
        paused = true
        abort()
      }, HIDDEN_CLOSE_MS)
      return
    }
    if (hiddenTimer !== null) {
      window.clearTimeout(hiddenTimer)
      hiddenTimer = null
    }
    if (paused) {
      // The reconnect starts with a fresh snapshot, which catches up on
      // whatever finished while the tab was hidden.
      paused = false
      void open()
    }
  }

  document.addEventListener("visibilitychange", onVisibilityChange)
  void open()

  return () => {
    closed = true
    document.removeEventListener("visibilitychange", onVisibilityChange)
    if (hiddenTimer !== null) window.clearTimeout(hiddenTimer)
    abort()
  }
}

createRoot(() => {
  // The user whose queue to stream, or null for no connection.
  const streamUser = createMemo(() =>
    consumers() > 0 ? (currentUser()?.id ?? null) : null,
  )
  createEffect(streamUser, (userId) => {
    if (!userId) return
    const disconnect = connect()
    return () => {
      disconnect()
      // The next connection (or user) starts from its own snapshot.
      setQueue(null)
    }
  })
})
