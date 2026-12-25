import {
  createEffect,
  createMemo,
  createRoot,
  createSignal,
  onSettled,
} from "solid-js"

import { apiUrl, retryAfterSeconds } from "@/api/client"
import type { QueueClip, QueueEvent } from "@/api/schema.gen"

import { clipListEdits } from "./clip-edits"
import {
  clipEncodeFields,
  invalidateClipCaches,
  invalidateClips,
  refreshClip,
} from "./clip-queries"
import { type ContractJsonValue, isObjectRecord } from "./contracts"
import { currentUser, recheckSession } from "./session"

// Shared by the signed-in user's upload center and clip lists. Keep one
// connection until the last consumer unmounts or the user changes.
//
// Several events and actions can arrive in one tick, before a signal write is
// readable. Keep the latest state here and publish what readers may see.
let rows: QueueClip[] = []
/** Whether the current user's stream has sent a snapshot before. */
let connected = false
/** Clips a server action is taking out of the queue; see `hideQueueClip`. */
const hidden = new Set<string>()
const [visible, setVisible] = createSignal<QueueClip[]>([], {
  ownedWrite: true,
})
const [consumers, setConsumers] = createSignal(0, { ownedWrite: true })

function publish() {
  setVisible(
    hidden.size === 0 ? rows : rows.filter((row) => !hidden.has(row.id)),
  )
}

function setQueue(next: QueueClip[]) {
  rows = next
  publish()
}

/**
 * The queue, newest first (the server's order). Empty before the first
 * snapshot and while signed out.
 */
export function uploadQueue(): QueueClip[] {
  return visible()
}

/** The latest state of a clip in the queue, whether or not it is hidden. */
export function queueClip(clipId: string): QueueClip | undefined {
  return rows.find((row) => row.id === clipId)
}

/** Changes the local copy of the queue after a server action succeeded. */
export function updateUploadQueue(
  update: (rows: QueueClip[]) => QueueClip[],
): void {
  setQueue(update(rows))
}

/**
 * Takes a clip out of sight while the server removes it from the queue. Call
 * the returned function when the server refuses: the clip comes back in the
 * state it has by then. Otherwise it stays hidden for as long as the server
 * lists it.
 */
export function hideQueueClip(clipId: string): () => void {
  hidden.add(clipId)
  publish()
  return () => {
    if (hidden.delete(clipId)) publish()
  }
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

function isQueueClip(value: unknown): value is QueueClip {
  return (
    isObjectRecord(value) &&
    typeof value.id === "string" &&
    typeof value.privacy === "string" &&
    typeof value.status === "string" &&
    typeof value.encodeActive === "boolean" &&
    typeof value.encodeProgress === "number"
  )
}

function parseEvent(
  name: string,
  data: string,
): QueueClip[] | QueueEvent | null {
  if (
    name !== "snapshot" &&
    name !== "upsert" &&
    name !== "progress" &&
    name !== "remove"
  )
    return null
  let value: ContractJsonValue
  try {
    value = JSON.parse(data)
  } catch {
    return null
  }
  if (name === "snapshot")
    return Array.isArray(value) ? value.filter(isQueueClip) : null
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

interface QueueChange {
  /** Undefined for a clip that just joined the queue. */
  previous: QueueClip | undefined
  row: QueueClip
}

/**
 * Patches mounted lists with the encode state of changed clips, and reads
 * again what else the changes put out of date. Lists only when a clip became
 * ready: one that was ready all along, as in a background re-encode, is in
 * them already and refreshes alone.
 */
function syncClips(changes: readonly QueueChange[]) {
  let published = false
  let appeared = false
  for (const { previous, row } of changes) {
    clipListEdits.emit({ id: row.id, patch: clipEncodeFields(row) })
    if (!previous) continue
    if (row.status === "ready" && previous.status !== "ready") {
      published = true
      continue
    }
    if (row.hasThumb && !previous.hasThumb) appeared = true
    if (
      !row.encodeActive &&
      (previous.encodeActive || previous.renditionCount !== row.renditionCount)
    )
      void refreshClip(row.id)
  }
  if (published) invalidateClipCaches()
  else if (appeared) invalidateClips()
}

function onSnapshot(snapshot: QueueClip[]) {
  const known = new Map(rows.map((row) => [row.id, row]))
  // A hidden clip the server no longer lists is gone for good.
  const listed = new Set(snapshot.map((row) => row.id))
  for (const id of hidden) if (!listed.has(id)) hidden.delete(id)
  setQueue(snapshot)
  syncClips(snapshot.map((row) => ({ previous: known.get(row.id), row })))
  // The first snapshot is as new as the lists. After a reconnect, a ready
  // clip nobody has seen before may have finished in between.
  if (
    connected &&
    snapshot.some((row) => row.status === "ready" && !known.has(row.id))
  )
    invalidateClipCaches()
  connected = true
}

function onEvent(name: string, payload: string) {
  const event = parseEvent(name, payload)
  if (!event) return
  if (Array.isArray(event)) {
    onSnapshot(event)
    return
  }

  const id = event.type === "upsert" ? event.clip.id : event.id
  const index = rows.findIndex((row) => row.id === id)
  const previous = rows[index]
  switch (event.type) {
    case "upsert":
      setQueue(previous ? rows.with(index, event.clip) : [event.clip, ...rows])
      syncClips([{ previous, row: event.clip }])
      break
    case "progress": {
      const { encodeProgress } = event
      if (previous && previous.encodeProgress !== encodeProgress)
        setQueue(rows.with(index, { ...previous, encodeProgress }))
      clipListEdits.emit({ id, patch: { encodeProgress } })
      break
    }
    case "remove":
      hidden.delete(id)
      if (!previous) break
      setQueue(rows.filter((row) => row.id !== id))
      // The clip was deleted, or it was dismissed and is idle now. An
      // unfinished one is then either gone from the lists or new to them.
      if (previous.status === "pending" || previous.status === "processing")
        invalidateClipCaches()
      else void refreshClip(id)
  }
}

const RECONNECT_MS = 3_000
const RECONNECT_CAP_MS = 30_000
const HIDDEN_CLOSE_MS = 120_000

// Recheck the session, wait the given milliseconds, or use reconnect backoff.
type StreamEnd = "unauthorized" | number | null

/**
 * Reads the event stream until it ends. `fetch`, not `EventSource`: an
 * `EventSource` stops for good on any non-200 and hides the status, so a
 * tab over the stream cap (`429` with `Retry-After`) would stay without a
 * queue until reload.
 */
async function readStream(
  signal: AbortSignal,
  onOpen: () => void,
): Promise<StreamEnd> {
  const response = await fetch(apiUrl("streamClipQueueEvents"), {
    headers: { Accept: "text/event-stream" },
    cache: "no-store",
    signal,
  })
  if (signal.aborted || !response.ok || !response.body) {
    if (response.status === 401) return "unauthorized"
    if (response.status === 429)
      return (
        (retryAfterSeconds(response.headers.get("Retry-After")) ?? 30) * 1000
      )
    return null
  }
  onOpen()

  // Every message is an `event:` line, one `data:` line and a blank line.
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ""
  let event = "message"
  let data: string | null = null
  for (;;) {
    const { value, done } = await reader.read()
    if (done || signal.aborted) return null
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
  let controller: AbortController | undefined
  let retryTimer: number | undefined
  let hiddenTimer: number | undefined
  let paused = false
  let delay = RECONNECT_MS

  async function open() {
    const current = new AbortController()
    controller = current
    let end: StreamEnd
    try {
      end = await readStream(current.signal, () => {
        delay = RECONNECT_MS
      })
    } catch {
      end = null
    }
    // A paused or disposed connection cannot restart itself.
    if (current.signal.aborted) return
    controller = undefined
    if (end === "unauthorized") {
      recheckSession()
      return
    }
    retryTimer = window.setTimeout(() => void open(), end ?? delay)
    delay = Math.min(delay * 2, RECONNECT_CAP_MS)
  }

  function stop() {
    window.clearTimeout(retryTimer)
    controller?.abort()
  }

  // Release the user's stream slot for long-hidden tabs. Reopening starts
  // with a fresh snapshot, including work completed while the tab was away.
  function onVisibilityChange() {
    if (document.visibilityState === "hidden") {
      hiddenTimer ??= window.setTimeout(() => {
        hiddenTimer = undefined
        paused = true
        stop()
      }, HIDDEN_CLOSE_MS)
      return
    }
    window.clearTimeout(hiddenTimer)
    hiddenTimer = undefined
    if (paused) {
      paused = false
      void open()
    }
  }

  document.addEventListener("visibilitychange", onVisibilityChange)
  void open()
  return () => {
    document.removeEventListener("visibilitychange", onVisibilityChange)
    window.clearTimeout(hiddenTimer)
    stop()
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
      hidden.clear()
      connected = false
      setQueue([])
    }
  })
})
