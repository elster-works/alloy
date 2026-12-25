import { query, revalidate } from "@solidjs/router"
import { createMemo, type Accessor } from "solid-js"

import { api, isApiError } from "@/api/client"
import type {
  Clip,
  ClipPage,
  ClipPrivacy,
  MediaFilter,
  QueueClip,
  UpdateClipRequest,
} from "@/api/schema.gen"
import { t } from "@/i18n"
import { toast } from "@/ui/lib/toast"

import { clientLogger } from "./client-log"
import { type ClipBatchOutcome, runClipBatches } from "./clip-batches"
import { clipListEdits } from "./clip-edits"
import {
  cachedQueryValue,
  hasQueryEntry,
  setQueryValue,
} from "./clip-query-cache"
import { errorMessage } from "./error-message"
import { getFeedChips } from "./feed-queries"
import { getGame, getGameCreators, getGamesList } from "./game-queries"
import { isHttpNotFound } from "./http-not-found"
import { createInfiniteList, type InfiniteList } from "./infinite-list"
import { queryPrefix } from "./query-keys"
import { retryRateLimited } from "./retry-rate-limited"
import { getTagSummary } from "./tag-queries"
import { usePolling } from "./use-polling"
import {
  getProfileGamesPage,
  getStorageUsage,
  getUserProfile,
  getUserProfileViewer,
  invalidateStorageUsage,
} from "./user-queries"

/**
 * Clip reads and writes.
 *
 * Read router queries through `createMemo` under a `<Loading>`. Writes patch
 * mounted lists and the detail cache, refreshing lists when membership can
 * change. They reject on failure unless documented otherwise.
 */

/** A clip as lists, cards and the viewer hold it. */
export type ClipRow = Clip

/** All clip lists share identity and in-place edits, regardless of the query. */
export function createClipList(
  page: (cursor: string | null) => Promise<ClipPage>,
): InfiniteList<Clip> {
  return createInfiniteList({
    page,
    id: (clip) => clip.id,
    edits: clipListEdits,
  })
}

// ---------------------------------------------------------------------------
// Detail

/**
 * Detail values that stand in for the server's read, and what each is: a
 * list row (which lacks `mentions`), or an earlier read stamped fresh so
 * the viewer renders it at once. `refreshShownClip` replaces a stand-in.
 * The note hangs on the value itself, so it goes when the cache lets the
 * value go, and a fetched clip never carries one.
 */
const standIns = new WeakMap<Clip, "row" | "read">()

/** One clip by id, with `mentions`. 401/403/404 reject with `ApiError`. */
export const getClip = query(
  (clipId: string): Promise<Clip> => api.getClip({ path: { clipId } }),
  `${queryPrefix.clips}detail`,
)

/** How often a clip that is still encoding re-polls. */
const CLIP_ENCODE_POLL_MS = 2500

/**
 * Re-polls a clip's detail read every 2.5 s while its encode is active, so
 * the viewer and editor follow a trim or re-encode until it publishes. The
 * refetch is quiet: the clip stays on screen.
 *
 *   const clip = createMemo(() => getClip(props.clipId))
 *   useClipEncodePolling(clip)
 */
export function useClipEncodePolling(
  clip: Accessor<Pick<Clip, "id" | "encodeActive"> | null | undefined>,
): void {
  const encodingId = createMemo(() => {
    const row = clip()
    return row?.encodeActive ? row.id : null
  })
  usePolling(
    () => encodingId() !== null,
    CLIP_ENCODE_POLL_MS,
    () => {
      const clipId = encodingId()
      if (clipId) revalidate(getClip.keyFor(clipId))
    },
  )
}

/**
 * Puts a clip row from a list into the detail cache when nothing is there
 * yet, so opening it renders at once. List rows lack `mentions`; the seed
 * reads as the clip until the detail read is fetched or revalidated.
 */
export function seedClipDetailInCache(row: Clip): void {
  if (hasQueryEntry(getClip, row.id)) return
  setQueryValue(getClip, [row.id], row)
  standIns.set(row, "row")
}

/**
 * Readies a clip the viewer is about to show, without a request: its cached
 * read, or else the list row, is stamped fresh so the viewer renders it at
 * once instead of waiting on a refetch. Call it from the handler that opens
 * or steps to the clip; the viewer then calls `refreshShownClip`.
 */
export function primeClipDetail(row: Clip): void {
  const cached = cachedQueryValue(getClip, row.id)
  // An entry without a value is a read in flight (or a failed one, which
  // the viewer's read retries); leave it be.
  if (cached === undefined && hasQueryEntry(getClip, row.id)) return
  // A cached list row is no better than the one the card holds now, and
  // may be older: seeded while the clip was still encoding, say.
  const value =
    cached === undefined || standIns.get(cached) === "row" ? row : cached
  setQueryValue(getClip, [row.id], value)
  standIns.set(value, value === row ? "row" : "read")
}

/**
 * Fetches the full detail of the clip the viewer shows, once, when its
 * entry is a stand-in. The viewer keeps the stand-in on screen meanwhile.
 * Call it after the viewer has read the clip: a stand-in dropped before
 * the first read would make the viewer wait for the request.
 */
export function refreshShownClip(clipId: string): void {
  const cached = cachedQueryValue(getClip, clipId)
  if (cached === undefined || !standIns.delete(cached)) return
  revalidate(getClip.keyFor(clipId))
}

const warming = new Set<string>()
const warmedAt = new Map<string, number>()
const WARM_DETAIL_TTL_MS = 30_000

/**
 * Seeds the detail cache from a list row and fetches the full clip in the
 * background, replacing the seed when it lands. Deduplicates repeated
 * hover/focus/click events within WARM_DETAIL_TTL_MS. For the library
 * editor; cards and the viewer seed and use `refreshShownClip` instead.
 */
export function warmClipDetailCache(row: Clip): void {
  seedClipDetailInCache(row)
  const lastWarmed = warmedAt.get(row.id)
  if (
    lastWarmed !== undefined &&
    Date.now() - lastWarmed < WARM_DETAIL_TTL_MS
  ) {
    return
  }
  if (warming.has(row.id)) return
  warming.add(row.id)
  api
    .getClip({ path: { clipId: row.id } })
    .then((fresh) => {
      warmedAt.set(row.id, Date.now())
      setQueryValue(getClip, [row.id], fresh)
    })
    .catch((cause: unknown) => {
      // The viewer's own read reports a real failure.
      clientLogger.warn(`[clips] Failed to warm clip ${row.id}.`, cause)
    })
    .finally(() => warming.delete(row.id))
}

/** Shows a server-returned clip everywhere it is loaded. */
function showClipRow(row: Clip): void {
  warmedAt.delete(row.id)
  clipListEdits.emit({ id: row.id, patch: row })
  if (hasQueryEntry(getClip, row.id)) setQueryValue(getClip, [row.id], row)
}

/**
 * Reads one clip again after the server changed its media, without touching
 * the lists around it: reading those again dims them and takes them back to
 * page one. A clip that is gone leaves them. Never rejects.
 */
export async function refreshClip(clipId: string): Promise<void> {
  try {
    showClipRow(await api.getClip({ path: { clipId } }))
  } catch (cause) {
    if (!isHttpNotFound(cause)) {
      clientLogger.warn(`[clips] Failed to refresh clip ${clipId}.`, cause)
      return
    }
    clipListEdits.emit({ id: clipId, remove: true })
    invalidateDeletedClips()
  }
}

/** Shows a server-returned clip everywhere it is loaded and marks cached list pages stale. */
function applyClipRow(row: Clip): void {
  showClipRow(row)
  revalidate([
    getUserClipsPage.key,
    getProfileMediaPage.key,
    queryPrefix.feed,
    queryPrefix.tags,
  ])
}

// ---------------------------------------------------------------------------
// Lists

// The server's maximum page size for user media listings.
const USER_CLIPS_PAGE_LIMIT = 50
const PROFILE_MEDIA_PAGE_LIMIT = 30

type UserClipsSort = "recent" | "oldest"

/** Filters of a profile's media tabs. */
export interface ProfileMediaParams {
  tab?: "all" | "tagged"
  media?: MediaFilter
  sort?: "recent" | "oldest" | "views"
  /** Game slug. */
  game?: string
}

function userMediaPage(
  username: string,
  filters: ProfileMediaParams,
  limit: number,
  cursor: string | null,
): Promise<ClipPage> {
  return api.listUserClips({
    path: { username },
    query: { ...filters, limit, cursor: cursor ?? undefined },
  })
}

export const getProfileMediaPage = query(
  (username: string, params: ProfileMediaParams, cursor: string | null) =>
    userMediaPage(username, params, PROFILE_MEDIA_PAGE_LIMIT, cursor),
  `${queryPrefix.clips}profile-media`,
)

/** The library includes every media kind uploaded by the user. */
export const getUserClipsPage = query(
  (username: string, sort: UserClipsSort, cursor: string | null) =>
    userMediaPage(
      username,
      { media: "all", sort },
      USER_CLIPS_PAGE_LIMIT,
      cursor,
    ),
  `${queryPrefix.clips}user`,
)

// These lists can change membership when privacy, game or tags change.
const listingKeys = [
  queryPrefix.feed,
  queryPrefix.tags,
  queryPrefix.search,
  queryPrefix.games,
]

/**
 * What the server derives from the clips a viewer can see: storage, clip
 * counts, and the games and creators listed because they have clips. An
 * upload, a move to another game, a visibility change and a deletion each
 * change all of it, so every such write refreshes this whole list. Signed-in
 * viewers see the profile counts of the relationship read.
 */
const derivedKeys = [
  getStorageUsage.key,
  getUserProfile.key,
  getUserProfileViewer.key,
  getProfileGamesPage.key,
  getFeedChips.key,
  getGamesList.key,
  getGame.key,
  getGameCreators.key,
  getTagSummary.key,
]

/** Mounted lists start over from page one. Prefer `clipListEdits` for field changes. */
export function invalidateClipCaches(): void {
  revalidate([queryPrefix.clips, ...listingKeys, ...derivedKeys])
}

/** An upload got its thumbnail, so the owner's lists can show it. */
export function invalidateClips(): void {
  revalidate([queryPrefix.clips, ...derivedKeys])
}

/**
 * Clips changed game, visibility or tags. The library lists every clip of
 * its owner either way, so it keeps its place; `clipListEdits` updates it.
 */
function invalidateClipMembership(): void {
  revalidate([...listingKeys, ...derivedKeys, getProfileMediaPage.key])
}

/** Deleted clips have left mounted lists; listings and counts catch up here. */
function invalidateDeletedClips(): void {
  revalidate([...listingKeys, ...derivedKeys, getProfileMediaPage.key])
}

/** The fields of an update that are also clip fields, for the optimistic edit. */
function optimisticPatch(input: UpdateClipRequest): Partial<Clip> {
  const patch: Partial<Clip> = {}
  if (input.title !== undefined) patch.title = input.title
  if (input.description !== undefined) {
    patch.description = input.description || null
  }
  if (input.privacy !== undefined) patch.privacy = input.privacy
  if (input.gameId !== undefined) patch.gameId = input.gameId
  if (input.tags !== undefined) patch.tags = input.tags
  return patch
}

/**
 * Saves clip metadata. Lists show the change at once; the server's row
 * replaces it (fields it reshaped, e.g. null for an empty description). A
 * privacy, game or tag change refetches the feeds and pages it reshapes. On
 * failure the lists are refetched and the error is rethrown.
 */
export async function updateClip(
  clipId: string,
  input: UpdateClipRequest,
): Promise<Clip> {
  clipListEdits.emit({ id: clipId, patch: optimisticPatch(input) })
  let row: Clip
  try {
    row = await api.updateClip({ path: { clipId }, body: input })
  } catch (cause) {
    invalidateClipCaches()
    throw cause
  }
  applyClipRow(row)
  if (
    input.privacy !== undefined ||
    input.gameId !== undefined ||
    input.tags !== undefined
  ) {
    invalidateClipMembership()
  }
  return row
}

/** A 4xx turned the request down before it changed anything. */
function isRefusal(cause: unknown): boolean {
  return isApiError(cause) && cause.status < 500
}

/**
 * Sets the privacy of any number of clips. Lists show each batch as it
 * finishes, and `onDone` gets its clips. Never rejects: the outcome says
 * which clips have the new privacy.
 */
export async function batchUpdateClips(
  clipIds: readonly string[],
  privacy: ClipPrivacy,
  onDone: (clipIds: string[]) => void,
): Promise<ClipBatchOutcome> {
  return runClipBatches({
    clipIds,
    send: async (batch) => {
      const { updatedIds, failed } = await api.batchUpdateClips({
        body: { clipIds: batch, privacy },
      })
      return { done: updatedIds, failed }
    },
    isRefusal,
    onDone: (updatedIds) => {
      for (const id of updatedIds) {
        warmedAt.delete(id)
        clipListEdits.emit({ id, patch: { privacy } })
      }
      revalidate(updatedIds.map((id) => getClip.keyFor(id)))
      invalidateClipMembership()
      onDone(updatedIds)
    },
  })
}

/**
 * Deletes any number of clips and refreshes storage and listings. Clips
 * leave the lists as their batch finishes, and `onDone` gets them. Never
 * rejects: the outcome says which clips are gone.
 */
export async function batchDeleteClips(
  clipIds: readonly string[],
  onDone: (clipIds: string[]) => void,
): Promise<ClipBatchOutcome> {
  return runClipBatches({
    clipIds,
    send: async (batch) => {
      const { deletedIds, failed } = await api.batchDeleteClips({
        body: { clipIds: batch },
      })
      return { done: deletedIds, failed }
    },
    isRefusal,
    notFoundIsDone: true,
    onDone: (deletedIds) => {
      for (const id of deletedIds) {
        warmedAt.delete(id)
        clipListEdits.emit({ id, remove: true })
      }
      invalidateDeletedClips()
      onDone(deletedIds)
    },
  })
}

function applyMediaChange(row: Clip): Clip {
  applyClipRow(row)
  invalidateStorageUsage()
  return row
}

/**
 * Re-trims a clip. It flips to processing; `useClipEncodePolling` follows
 * the detail until the trimmed media is published.
 */
export async function trimClip(
  clipId: string,
  range: { startMs: number; endMs: number },
): Promise<Clip> {
  return applyMediaChange(await api.trimClip({ path: { clipId }, body: range }))
}

/** Replaces a screenshot's image with an edited one. */
export async function updateClipImage(
  clipId: string,
  file: Blob,
  sourceVersion: string,
): Promise<Clip> {
  const row = await retryRateLimited(() =>
    api.replaceClipImage({
      path: { clipId },
      query: { sourceVersion },
      body: file,
    }),
  )
  return applyMediaChange(row)
}

/** The fields changed by live progress updates and restored on a failed retry. */
export function clipEncodeFields(row: Clip | QueueClip) {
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

/**
 * Re-runs media processing. Shows the clip as encoding at once (a ready clip
 * stays playable from its committed media; a failed one goes back to
 * processing), then the server's row. Toasts a failure, puts the previous
 * state back and resolves null; never rejects.
 */
export async function reEncodeClip(clipId: string): Promise<Clip | null> {
  const current = cachedQueryValue(getClip, clipId)
  const previous = current && clipEncodeFields(current)
  const pending: Partial<Clip> = {
    encodeActive: true,
    encodeProgress: 0,
    encodeStage: null,
    encodeTier: null,
    encodeTierIndex: null,
    encodeTierCount: null,
    failureReason: null,
  }
  if (current?.status === "failed") pending.status = "processing"
  // Only a clip whose state is known here is shown as encoding before the
  // server answers.
  if (current) {
    clipListEdits.emit({ id: clipId, patch: pending })
    setQueryValue(getClip, [clipId], { ...current, ...pending })
  }
  try {
    return applyMediaChange(await api.reEncodeClip({ path: { clipId } }))
  } catch (cause) {
    if (current && previous) {
      clipListEdits.emit({ id: clipId, patch: previous })
      setQueryValue(getClip, [clipId], current)
    }
    toast.error(errorMessage(cause, t("Couldn't start re-encode")))
    return null
  }
}

/**
 * Queues the clip's webhook announcement again. Toasts the outcome and
 * resolves whether it worked; never rejects.
 */
export async function reannounceClip(clipId: string): Promise<boolean> {
  try {
    await api.reannounceClip({ path: { clipId } })
    toast.success(t("Clip announcement queued"))
    return true
  } catch (cause) {
    toast.error(errorMessage(cause, t("Couldn't reannounce clip")))
    return false
  }
}

/**
 * Picks the poster frame. `thumbVersion` changes with it, so cards and
 * players pick up the new poster from the edit.
 */
export async function setClipPoster(
  clipId: string,
  timeMs: number,
): Promise<Clip> {
  const row = await api.setClipPoster({ path: { clipId }, body: { timeMs } })
  applyClipRow(row)
  return row
}

/**
 * Deletes a clip. It leaves every list at once; on failure the lists are
 * refetched (bringing it back) and the error is rethrown. Counts that
 * include it (storage, games, profile) refetch.
 */
export async function deleteClip(clipId: string): Promise<void> {
  clipListEdits.emit({ id: clipId, remove: true })
  try {
    await api.deleteClip({ path: { clipId } })
  } catch (cause) {
    invalidateClipCaches()
    throw cause
  }
  // A list read while the request ran may still have the clip.
  clipListEdits.emit({ id: clipId, remove: true })
  revalidate(getUserClipsPage.key)
  invalidateDeletedClips()
}
