import { UNCATEGORISED_GAME_SLUG } from "@/lib/contracts"

export function userProfileHref(username: string): string {
  return `/u/${encodeURIComponent(username)}`
}

export function gameHref(gameSlug: string): string {
  return `/games/${encodeURIComponent(gameSlug)}`
}

export function clipHref(gameSlug: string | null, clipId: string): string {
  // Clips without a game live under the uncategorised group.
  return `${gameHref(gameSlug ?? UNCATEGORISED_GAME_SLUG)}/clips/${encodeURIComponent(clipId)}`
}

export function absoluteClipHref(
  gameSlug: string | null,
  clipId: string,
  origin: string,
): string {
  return new URL(clipHref(gameSlug, clipId), origin).toString()
}

const CLIP_PERMALINK_PATH = /^\/games\/([^/]+)\/clips\/([^/]+)\/?$/

/**
 * The clip id of a clip permalink path (`/games/<slug>/clips/<id>`), or null
 * for any other path. The game segment is not checked, as on the server.
 */
export function permalinkClipId(pathname: string): string | null {
  const match = CLIP_PERMALINK_PATH.exec(pathname)
  if (!match?.[2]) return null
  try {
    return decodeURIComponent(match[2])
  } catch {
    return null
  }
}
