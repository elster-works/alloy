import { Dynamic } from "@solidjs/web"
import { createMemo, Show } from "solid-js"

import { t } from "@/i18n"
import { clipHref, gameHref, userProfileHref } from "@/lib/app-paths"
import { clientLogger } from "@/lib/client-log"
import { PRIVACY_BY_VALUE } from "@/lib/clip-fields"
import { clipCardDuration, toClipCardData } from "@/lib/clip-format"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import {
  primeClipDetail,
  seedClipDetailInCache,
  type ClipRow,
} from "@/lib/clip-queries"
import { UNCATEGORISED_GAME_SLUG } from "@/lib/contracts"
import { ClipCard } from "@/ui/components/clip-card"

import { setActiveClipList, useClipList } from "./clip-list-context"
import { loadClipViewer } from "./load-clip-viewer"

export type ClipCardHiddenField = "author" | "game"

interface ClipCardTriggerProps {
  row: ClipRow
  class?: string
  metaVariant?: "default" | "compact"
  showVisibilityStatus?: boolean
  /**
   * Leaves out an attribution the page already states: the author on a
   * profile, the game on a game page.
   */
  hide?: ClipCardHiddenField
  /** Above-the-fold card: fetch eagerly at high priority. */
  priority?: boolean
  onOpen?: (row: ClipRow) => void
}

export function ClipCardTrigger(props: ClipCardTriggerProps) {
  const openClipDialog = useOpenClipDialog()
  const list = useClipList()
  const card = createMemo(() => toClipCardData(props.row))

  const gameId = () => card().gameRef?.slug ?? UNCATEGORISED_GAME_SLUG
  // The same canonical link the share button copies.
  const permalink = () => clipHref(card().gameRef?.slug ?? null, card().clipId)
  // The author and game labels are plain links to these: `<a href>` already
  // navigates through the router, so no link renderers are needed.
  const authorHref = () => {
    const username = card().authorUsername
    return username ? userProfileHref(username) : null
  }

  // Hover, focus and press warm what opening needs without an API request:
  // the list row stands in for the detail, which the viewer fetches once.
  const preloadClip = () => {
    seedClipDetailInCache(props.row)
    // The chunk is cached after the first load; a failure surfaces on open.
    loadClipViewer().catch(() => undefined)
  }

  const handleThumbnailClick = () => {
    primeClipDetail(props.row)
    setActiveClipList(list)
    if (props.onOpen) {
      props.onOpen(props.row)
      return
    }
    openClipDialog(card().clipId, gameId())
  }

  const handlePreviewError = (cause: unknown) => {
    clientLogger.warn("[clip-card] Hover preview playback failed.", cause)
  }

  const visibilityTag = () => {
    if (!props.showVisibilityStatus) return undefined
    const privacy = card().privacy
    if (privacy === "public") return undefined
    return <ClipCardVisibilityStatus privacy={privacy} />
  }

  return (
    <ClipCard
      fillThumbnailBands={
        props.row.mediaKind === "image" &&
        Math.abs((props.row.width ?? 16) / (props.row.height ?? 9) - 16 / 9) >
          0.02
      }
      class={props.class}
      title={card().title}
      author={props.hide === "author" ? undefined : card().author}
      authorHref={authorHref()}
      game={props.hide === "game" ? "" : card().game}
      gameIcon={card().gameRef?.iconUrl ?? card().gameRef?.logoUrl ?? null}
      gameHref={gameHref(gameId())}
      views={card().views}
      viewCount={card().viewCount}
      postedAt={card().postedAt}
      duration={clipCardDuration(props.row)}
      thumbnail={card().thumbnail}
      thumbnailBlur={card().thumbnailBlur}
      thumbnailSrcSet={card().thumbnailSrcSet}
      priority={props.priority}
      thumbnailBlurHash={card().thumbnailBlurHash}
      fallbackSeed={card().fallbackSeed}
      streamUrl={card().streamUrl}
      streamMime={card().streamMime}
      metaVariant={props.metaVariant ?? "default"}
      onThumbnailClick={handleThumbnailClick}
      onTitleClick={handleThumbnailClick}
      href={permalink()}
      onThumbnailIntent={preloadClip}
      onTitleIntent={preloadClip}
      onPreviewError={handlePreviewError}
      thumbnailLabel={
        props.row.mediaKind === "image"
          ? t("Open screenshot: {title}", { title: card().title })
          : t("Play clip: {title}", { title: card().title })
      }
      titleLabel={t("Open clip: {title}", { title: card().title })}
      thumbnailTag={visibilityTag()}
    />
  )
}

function ClipCardVisibilityStatus(props: {
  privacy: Exclude<ClipRow["privacy"], "public">
}) {
  const display = () => PRIVACY_BY_VALUE[props.privacy]

  return (
    <Show when={display()}>
      {(shown) => (
        <>
          <Dynamic component={shown().icon} aria-hidden="true" />
          {shown().label}
        </>
      )}
    </Show>
  )
}
