import { Dynamic, type JSX } from "@solidjs/web"
import { createMemo } from "solid-js"

import { useClipCardGameLink } from "@/components/clip/clip-card-links"
import type { QueueItem } from "@/components/upload/upload-queue-types"
import { t } from "@/i18n"
import { gameHref } from "@/lib/app-paths"
import { clipCardDuration, toClipCardData } from "@/lib/clip-format"
import type { ClipRow } from "@/lib/clip-queries"
import { formatRelativeTime } from "@/lib/date-format"
import { ClipCard } from "@/ui/components/clip-card"
import { GlobeIcon, Link2Icon, LockIcon } from "@/ui/icons"

type LibrarySource = "link-disabled" | "link-only" | "on-profile"

/** How visible a published clip is, mirroring the privacy picker icons. */
function librarySourceForPrivacy(privacy: ClipRow["privacy"]): LibrarySource {
  if (privacy === "public") return "on-profile"
  if (privacy === "unlisted") return "link-only"
  return "link-disabled"
}

const SOURCE_META = {
  "link-disabled": { icon: LockIcon, label: t("Private") },
  "link-only": { icon: Link2Icon, label: t("Unlisted") },
  "on-profile": { icon: GlobeIcon, label: t("Public") },
} satisfies Record<LibrarySource, { icon: typeof LockIcon; label: string }>

function LibraryCardTitle(props: { title: string }) {
  return (
    <span class="flex min-w-0 items-center gap-2">
      <span class="truncate">{props.title}</span>
    </span>
  )
}

/** The thumbnail's tag for a clip that isn't public. Public goes unmarked. */
function LibrarySourceTag(props: { source: LibrarySource }) {
  return (
    <>
      <Dynamic component={SOURCE_META[props.source].icon} aria-hidden="true" />
      {SOURCE_META[props.source].label}
    </>
  )
}

/** Grid card for a clip that already lives on the server. */
export function UploadedClipCard(props: {
  row: ClipRow
  transfer?: QueueItem
  onOpen: () => void
  onIntent?: () => void
  /** Drawn over the thumbnail, such as the selection layer. */
  overlay?: JSX.Element
}) {
  const card = createMemo(() => toClipCardData(props.row))
  const source = () => librarySourceForPrivacy(props.row.privacy)
  const gameId = () => card().gameRef?.slug ?? null
  const renderGameLink = useClipCardGameLink(gameId)
  const gameUrl = () => {
    const id = gameId()
    return id ? gameHref(id) : null
  }
  // One tag element per visibility; the thumbnail reads the prop twice.
  const thumbnailTag = createMemo(() => {
    const current = source()
    return current === "on-profile" ? undefined : (
      <LibrarySourceTag source={current} />
    )
  })
  return (
    <ClipCard
      title={card().title}
      titleContent={<LibraryCardTitle title={card().title} />}
      game={card().game}
      gameIcon={card().gameRef?.iconUrl ?? card().gameRef?.logoUrl ?? null}
      gameHref={gameUrl()}
      renderGameLink={renderGameLink()}
      views={card().views}
      viewCount={card().viewCount}
      duration={clipCardDuration(props.row)}
      thumbnail={props.transfer?.thumbUrl ?? card().thumbnail}
      thumbnailSrcSet={
        props.transfer?.thumbUrl
          ? (props.transfer.thumbSrcSet ?? undefined)
          : card().thumbnailSrcSet
      }
      thumbnailBlurHash={
        props.transfer?.thumbBlurHash ?? card().thumbnailBlurHash
      }
      fallbackSeed={card().fallbackSeed}
      streamUrl={card().streamUrl}
      streamMime={card().streamMime}
      thumbnailLabel={t("Edit {title}", { title: card().title })}
      onThumbnailClick={() => props.onOpen()}
      onThumbnailIntent={() => props.onIntent?.()}
      thumbnailTag={thumbnailTag()}
      thumbnailOverlay={props.overlay}
      // Published, or uploaded if it never was, as other cards date it.
      postedAt={formatRelativeTime(
        props.row.publishedAt ?? props.row.createdAt,
      )}
    />
  )
}
