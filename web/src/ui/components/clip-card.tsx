import type { ComponentProps, JSX } from "@solidjs/web"
import { omit, Show } from "solid-js"

import { tp } from "@/i18n"
import { Avatar, AvatarFallback, AvatarImage } from "@/ui/components/avatar"
import { ClipCardThumb } from "@/ui/components/clip-card-thumb"
import { GameIcon } from "@/ui/components/game-icon"
import { isPlainPrimaryClick } from "@/ui/lib/link-click"
import { cn } from "@/ui/lib/utils"

// `auto` sizes a lazy image from its laid-out width where browsers support
// it; the others use the list after it. Grid columns are 300-600 px wide from
// md up and span the screen below; the compact row's thumbnail is 7rem.
const GRID_THUMBNAIL_SIZES = "auto, (min-width: 768px) 480px, 100vw"
const COMPACT_THUMBNAIL_SIZES = "auto, 112px"

/** The formatted view count and the number that picks its plural. */
type ClipCardViews =
  | { views: string; viewCount: number }
  | { views?: undefined; viewCount?: undefined }

type ClipCardProps = ComponentProps<"article"> &
  ClipCardViews & {
    /**
     * The still isn't 16:9 (a screenshot), so the bands the 16:9 frame leaves
     * around it get a blurred copy of it instead of empty space.
     */
    fillThumbnailBands?: boolean
    title: string
    titleContent?: JSX.Element
    /** Omit for cards without an owner, such as local library entries. */
    author?: string
    authorImage?: string | null
    authorAvatarBg?: string
    authorAvatarFg?: string
    authorHref?: string | null
    game: string
    gameIcon?: string | null
    gameHref?: string | null
    renderGameLink?: ClipCardLabelLinkRenderer
    postedAt?: string
    /** Formatted length, shown over the thumbnail's corner. */
    duration?: string
    /** Status shown over the thumbnail's top-left corner, such as "Unlisted". */
    thumbnailTag?: JSX.Element
    anonymousMedia?: boolean
    thumbnail?: string
    /** Resized copies of `thumbnail`. */
    thumbnailSrcSet?: string
    thumbnailBlurHash?: string | null
    fallbackSeed?: string | number
    streamUrl?: string
    /** When set, the thumbnail becomes a button that fires this handler. */
    onThumbnailClick?: () => void
    /** When set, the title becomes a button that fires this handler. */
    onTitleClick?: () => void
    /**
     * The clip's permalink. With the click handlers set, the thumbnail and
     * title become links to it instead of buttons: plain primary clicks run
     * the handlers, while middle-click, modified clicks and the context menu
     * act on the link.
     */
    href?: string
    /** Fires on hover/focus/press so callers can warm data before open. */
    onThumbnailIntent?: () => void
    /** Fires on hover/focus/press over the title so callers can warm data. */
    onTitleIntent?: () => void
    /** Fires when hover-preview video playback is rejected by the browser. */
    onPreviewError?: (cause: unknown) => void
    /** Accessible label for the thumbnail button. */
    thumbnailLabel?: string
    /** Accessible label for the title button. */
    titleLabel?: string
    metaVariant?: "default" | "compact"
  }

type ClipCardLabelLinkProps = {
  href?: string
  class: string
  children: JSX.Element
  onClick: (event: MouseEvent) => void
  ariaLabel?: string
}

/**
 * Renders an author or game label as a link. Plain `<a href>` already goes
 * through the router, so this is only for links that need more than that.
 */
type ClipCardLabelLinkRenderer = (props: ClipCardLabelLinkProps) => JSX.Element

const OWN_PROPS = [
  "fillThumbnailBands",
  "class",
  "title",
  "titleContent",
  "author",
  "authorImage",
  "authorAvatarBg",
  "authorAvatarFg",
  "authorHref",
  "game",
  "gameIcon",
  "gameHref",
  "renderGameLink",
  "views",
  "viewCount",
  "postedAt",
  "duration",
  "thumbnailTag",
  "anonymousMedia",
  "thumbnail",
  "thumbnailSrcSet",
  "thumbnailBlurHash",
  "fallbackSeed",
  "streamUrl",
  "onThumbnailClick",
  "onTitleClick",
  "href",
  "onThumbnailIntent",
  "onTitleIntent",
  "onPreviewError",
  "thumbnailLabel",
  "titleLabel",
  "metaVariant",
] as const

function ClipCard(props: ClipCardProps) {
  const rest = omit(props, ...OWN_PROPS)
  const compact = () => props.metaVariant === "compact"
  const showAttributionRow = () => Boolean(props.author || props.game)
  const viewsLabel = () =>
    props.views === undefined
      ? null
      : `${props.views} ${tp(props.viewCount, "view", "views")}`

  const titleButton = () => (
    <ClipCardTitleButton
      title={props.title}
      label={props.titleLabel}
      href={props.href}
      onClick={props.onTitleClick}
      onIntent={props.onTitleIntent}
    >
      {props.titleContent ?? props.title}
    </ClipCardTitleButton>
  )
  const avatar = () => (
    <ClipCardAvatar
      author={props.author ?? ""}
      authorImage={props.authorImage}
      authorAvatarBg={props.authorAvatarBg}
      authorAvatarFg={props.authorAvatarFg}
      href={props.authorHref}
      size="sm"
      class="flex size-5 shrink-0"
    />
  )
  const authorLabel = () => (
    <AuthorLabel author={props.author ?? ""} href={props.authorHref} />
  )
  const gameLabel = () => (
    <GameLabel
      game={props.game}
      icon={props.gameIcon}
      href={props.gameHref}
      renderLink={props.renderGameLink}
    />
  )
  const attributionContent = () => (
    <>
      <Show when={props.author}>
        <span class="flex min-w-0 shrink items-center gap-1.5 overflow-hidden">
          {avatar()}
          {authorLabel()}
        </span>
      </Show>
      <Show when={props.author && props.game}>
        <MetaSeparator class="text-foreground-faint" />
      </Show>
      <Show when={props.game}>{gameLabel()}</Show>
    </>
  )

  return (
    <article
      data-slot="clip-card"
      // A string: `true` would render a bare attribute, which the
      // `data-[compact=true]` selectors below don't match.
      data-compact={compact() ? "true" : undefined}
      class={cn(
        "group/clip-card relative flex flex-col",
        "gap-2.5",
        compact() && "grid grid-cols-[7rem_minmax(0,1fr)] items-stretch gap-3",
        props.class,
      )}
      {...rest}
    >
      <div
        class={cn(
          "relative",
          !compact() && "-mx-[var(--app-content-padding,0.75rem)] md:mx-0",
          compact() &&
            "flex min-w-0 overflow-hidden rounded-md after:pointer-events-none after:absolute after:inset-0 after:rounded-[inherit] after:ring-1 after:ring-white/10 after:ring-inset",
        )}
      >
        <ClipCardThumb
          anonymousMedia={props.anonymousMedia}
          fillBands={props.fillThumbnailBands}
          title={props.title}
          thumbnail={props.thumbnail}
          thumbnailSrcSet={props.thumbnailSrcSet}
          thumbnailSizes={
            compact() ? COMPACT_THUMBNAIL_SIZES : GRID_THUMBNAIL_SIZES
          }
          thumbnailBlurHash={props.thumbnailBlurHash}
          fallbackSeed={props.fallbackSeed ?? props.game}
          streamUrl={props.streamUrl}
          onClick={props.onThumbnailClick}
          href={props.href}
          onIntent={props.onThumbnailIntent}
          onPreviewError={props.onPreviewError}
          label={props.thumbnailLabel ?? props.title}
          badge={props.duration}
          tag={props.thumbnailTag}
        />
      </div>
      <Show
        when={compact()}
        fallback={
          // Every grid card shares one flush-left stack: the title, then who,
          // which game and when. A scoped page drops the author or game
          // without moving anything else.
          <div class="flex min-w-0 flex-col gap-1">
            <div class="text-foreground text-md truncate leading-5 font-semibold tracking-[-0.01em]">
              {titleButton()}
            </div>
            {/* Who, which game and when share one line. View counts stay
                on the clip page, where they mean something. */}
            <div class="text-foreground-muted flex max-w-full min-w-0 items-center gap-1.5 text-sm leading-5">
              {attributionContent()}
              <Show when={showAttributionRow() && props.postedAt}>
                <MetaSeparator class="text-foreground-faint" />
              </Show>
              <Show when={props.postedAt}>
                <span class="text-foreground-faint shrink-0 whitespace-nowrap">
                  {props.postedAt}
                </span>
              </Show>
              <Show when={viewsLabel()}>
                <span class="sr-only">{viewsLabel()}</span>
              </Show>
            </div>
          </div>
        }
      >
        <div class="flex min-w-0 flex-1 flex-col gap-1 py-0.5">
          <div class="text-foreground line-clamp-2 text-sm leading-5 font-semibold">
            {titleButton()}
          </div>
          {/* One meta line pinned to the thumbnail's lower edge, so every row
              lines up: who and which game. The narrow column leaves the date
              to the clip itself rather than cutting the game short. */}
          <div class="text-foreground-dim flex min-w-0 items-center gap-1.5 overflow-hidden text-xs leading-4 whitespace-nowrap">
            <Show when={props.author}>
              <span class="text-foreground-muted flex max-w-[50%] shrink-0 items-center gap-1.5 overflow-hidden">
                {avatar()}
                {authorLabel()}
              </span>
            </Show>
            <Show when={props.author && props.game}>
              <MetaSeparator class="text-foreground-faint" />
            </Show>
            <Show when={props.game}>
              <span class="flex min-w-0 shrink items-center overflow-hidden">
                {gameLabel()}
              </span>
            </Show>
          </div>
        </div>
      </Show>
    </article>
  )
}

function MetaSeparator(props: { class?: string }) {
  return (
    <span aria-hidden="true" class={cn("shrink-0", props.class)}>
      ·
    </span>
  )
}

function stopLabelLinkPropagation(event: MouseEvent) {
  event.stopPropagation()
}

/**
 * Renders a label through the caller's link renderer, a plain anchor, or
 * `fallback` when the label has no destination.
 */
function LabelLink(props: {
  renderLink?: ClipCardLabelLinkRenderer | undefined
  href: string | null | undefined
  class: string
  ariaLabel?: string
  fallback: JSX.Element
  children: JSX.Element
}) {
  return (
    <Show
      when={props.renderLink}
      fallback={
        <Show when={props.href} fallback={props.fallback}>
          {(href) => (
            <a
              href={href()}
              aria-label={props.ariaLabel}
              onClick={stopLabelLinkPropagation}
              class={props.class}
            >
              {props.children}
            </a>
          )}
        </Show>
      }
    >
      {(renderLink) => (
        <>
          {renderLink()({
            get href() {
              return props.href ?? undefined
            },
            get class() {
              return props.class
            },
            get ariaLabel() {
              return props.ariaLabel
            },
            get children() {
              return props.children
            },
            onClick: stopLabelLinkPropagation,
          })}
        </>
      )}
    </Show>
  )
}

function AuthorLabel(props: {
  author: string
  href: string | null | undefined
}) {
  const className = () =>
    cn(
      "min-w-0 shrink truncate leading-5 font-medium text-foreground-muted",
      props.href &&
        "hover:underline focus-visible:underline focus-visible:outline-none",
    )
  return (
    <LabelLink
      href={props.href}
      class={className()}
      fallback={<span class={className()}>{props.author}</span>}
    >
      {props.author}
    </LabelLink>
  )
}

function ClipCardAvatar(props: {
  author: string
  authorImage: string | null | undefined
  authorAvatarBg: string | undefined
  authorAvatarFg: string | undefined
  href: string | null | undefined
  class?: string
  size?: "sm" | "lg"
}) {
  const avatarStyle = () => ({
    background: props.authorAvatarBg,
    color: props.authorAvatarFg,
  })

  const avatar = () => (
    <Avatar
      aria-hidden="true"
      size={props.size ?? "lg"}
      class={props.class}
      style={avatarStyle()}
    >
      <Show when={props.authorImage}>
        {(src) => <AvatarImage src={src()} alt="" />}
      </Show>
      <AvatarFallback style={avatarStyle()} />
    </Avatar>
  )

  return (
    <LabelLink
      href={props.href}
      class={cn(
        props.class,
        "rounded-full focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background focus-visible:outline-none",
      )}
      ariaLabel={props.author}
      fallback={avatar()}
    >
      {avatar()}
    </LabelLink>
  )
}

const TITLE_BUTTON_CLASS =
  "block max-w-full truncate text-left hover:underline focus-visible:underline focus-visible:outline-none group-data-[compact=true]/clip-card:line-clamp-2 group-data-[compact=true]/clip-card:whitespace-normal"

function ClipCardTitleButton(props: {
  title: string
  label: string | undefined
  href: string | undefined
  onClick: (() => void) | undefined
  onIntent: (() => void) | undefined
  children: JSX.Element
}) {
  const intent = () => props.onIntent?.()
  return (
    <Show when={props.onClick} fallback={props.children}>
      <Show
        when={props.href}
        fallback={
          <button
            type="button"
            aria-label={props.label ?? props.title}
            class={TITLE_BUTTON_CLASS}
            onClick={() => props.onClick?.()}
            onPointerEnter={intent}
            onFocus={intent}
          >
            {props.children}
          </button>
        }
      >
        {(href) => (
          <a
            href={href()}
            aria-label={props.label ?? props.title}
            class={TITLE_BUTTON_CLASS}
            onClick={(event) => {
              if (!isPlainPrimaryClick(event)) return
              event.preventDefault()
              props.onClick?.()
            }}
            onPointerEnter={intent}
            onFocus={intent}
          >
            {props.children}
          </a>
        )}
      </Show>
    </Show>
  )
}

function GameLabel(props: {
  game: string
  icon: string | null | undefined
  href: string | null | undefined
  renderLink: ClipCardLabelLinkRenderer | undefined
}) {
  const className = () =>
    cn(
      "inline-flex min-w-0 items-center gap-1.5 truncate leading-5 text-foreground-dim hover:text-foreground group-data-[compact=true]/clip-card:text-foreground-muted",
      props.href &&
        "hover:underline focus-visible:underline focus-visible:outline-none",
    )
  const content = () => (
    <>
      <GameIcon src={props.icon} name={props.game} />
      <span class="truncate">{props.game}</span>
    </>
  )
  return (
    <LabelLink
      renderLink={props.renderLink}
      href={props.href}
      class={className()}
      fallback={<span class={className()}>{content()}</span>}
    >
      {content()}
    </LabelLink>
  )
}

export { ClipCard, type ClipCardLabelLinkRenderer }
