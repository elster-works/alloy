import type { JSX } from "@solidjs/web"
import { For, Show } from "solid-js"

import type { Clip, GameListItem, UserListItem } from "@/api/schema.gen"
import { tp } from "@/i18n"
import { clipAuthor, clipGameLabel } from "@/lib/clip-format"
import { clipThumbnail } from "@/lib/clip-urls"
import { formatCount } from "@/lib/number-format"
import { userChipData } from "@/lib/user-display"
import { PersonAvatar } from "@/ui/components/avatar"
import { GameIcon } from "@/ui/components/game-icon"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { Skeleton } from "@/ui/components/skeleton"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import {
  CLIP_MEDIA_CLASS,
  CLIP_MEDIA_VIEWPORT_CLASS,
} from "@/ui/lib/media-frame"
import { cn } from "@/ui/lib/utils"

/** The smallest resized thumbnail; rows show it 64 px wide. */
const SEARCH_THUMBNAIL_WIDTH = 320

export function SearchResultGroup(props: {
  label: string
  icon: JSX.Element
  children?: JSX.Element
}) {
  return (
    <section role="group" aria-label={props.label}>
      <div
        class={cn(
          "flex items-center gap-1.5 px-3 pt-2 pb-1",
          "text-xs font-semibold tracking-wide text-foreground-muted uppercase",
          "[&_svg]:size-3",
        )}
      >
        {props.icon}
        {props.label}
      </div>
      <ul role="presentation">{props.children}</ul>
    </section>
  )
}

export type SearchResult =
  | { kind: "game"; row: GameListItem }
  | { kind: "user"; row: UserListItem }
  | { kind: "clip"; row: Clip }

export function SearchResultItem(props: {
  result: SearchResult
  id: string
  active: boolean
  onHover: () => void
  onSelect: () => void
}) {
  return (
    <button
      id={props.id}
      type="button"
      role="option"
      aria-selected={props.active ? "true" : "false"}
      onMouseEnter={() => props.onHover()}
      onFocus={() => props.onHover()}
      onMouseDown={(event) => event.preventDefault()}
      onClick={() => props.onSelect()}
      class={cn(
        "group flex w-full items-center gap-3 px-3 py-2 text-left",
        "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
        props.active ? "bg-accent-soft" : "bg-transparent",
        "hover:bg-accent-soft focus-visible:bg-accent-soft",
        "focus-visible:outline-none",
      )}
    >
      {props.result.kind === "game" ? (
        <GameRowItem row={props.result.row} active={props.active} />
      ) : props.result.kind === "user" ? (
        <UserRowItem row={props.result.row} active={props.active} />
      ) : (
        <ClipRowItem row={props.result.row} active={props.active} />
      )}
    </button>
  )
}

function SearchMediaThumb(props: {
  seed: string | number
  blurHash?: string | null
  src?: string | null
  class?: string
}) {
  const image = useImageLoaded(() => props.src)
  const activeSrc = () =>
    props.src && image.status() !== "error" ? props.src : null

  return (
    <div
      class={cn(
        CLIP_MEDIA_VIEWPORT_CLASS,
        "shrink-0 rounded-sm bg-surface-sunken",
        props.class,
      )}
    >
      <MediaPlaceholder seed={props.seed} blurHash={props.blurHash} />
      <Show when={activeSrc()}>
        {(src) => (
          <img
            src={src()}
            alt=""
            loading="lazy"
            class={CLIP_MEDIA_CLASS}
            onError={image.markError}
          />
        )}
      </Show>
    </div>
  )
}

function SearchItemText(props: {
  title: string
  active: boolean
  children?: JSX.Element
}) {
  return (
    <div class="min-w-0 flex-1">
      <div
        class={cn(
          "truncate text-sm font-medium",
          props.active ? "text-accent" : "text-foreground",
        )}
      >
        {props.title}
      </div>
      {props.children}
    </div>
  )
}

function ClipRowItem(props: { active: boolean; row: Clip }) {
  const label = () => clipGameLabel(props.row)
  return (
    <>
      <SearchMediaThumb
        seed={props.row.gameId ?? props.row.id}
        blurHash={props.row.thumbBlurHash}
        src={clipThumbnail(props.row, SEARCH_THUMBNAIL_WIDTH)}
        class="w-16"
      />
      <SearchItemText title={props.row.title} active={props.active}>
        <div class="text-foreground-muted flex items-center gap-2 text-xs font-semibold">
          <span class="flex min-w-0 items-center gap-1">
            <GameIcon
              src={props.row.gameRef?.iconUrl ?? props.row.gameRef?.logoUrl}
              name={label()}
              size="sm"
            />
            <span class="truncate">{label()}</span>
          </span>
          <span class="flex min-w-0 items-center gap-1">
            <PersonAvatar
              avatar={clipAuthor(props.row).avatar}
              size="sm"
              class="!size-3.5"
            />
            <span class="truncate">{props.row.authorUsername}</span>
          </span>
          <span>
            {formatCount(props.row.viewCount)}{" "}
            {tp(props.row.viewCount, "view", "views")}
          </span>
        </div>
      </SearchItemText>
    </>
  )
}

function GameRowItem(props: { active: boolean; row: GameListItem }) {
  return (
    <>
      <GameIcon
        src={props.row.iconUrl ?? props.row.logoUrl}
        name={props.row.name}
        class="size-9"
      />
      <SearchItemText title={props.row.name} active={props.active}>
        <div class="text-foreground-muted truncate text-xs font-semibold">
          {formatCount(props.row.clipCount)}{" "}
          {tp(props.row.clipCount, "clip", "clips")}
        </div>
      </SearchItemText>
    </>
  )
}

function UserRowItem(props: { active: boolean; row: UserListItem }) {
  const chip = () => userChipData(props.row)
  return (
    <>
      <PersonAvatar avatar={chip().avatar} size="lg" class="rounded-full" />
      <SearchItemText title={chip().name} active={props.active}>
        <div class="text-foreground-muted flex items-center gap-2 truncate text-xs font-semibold">
          <span>{props.row.username}</span>
          <span>
            {formatCount(props.row.clipCount)}{" "}
            {tp(props.row.clipCount, "clip", "clips")}
          </span>
        </div>
      </SearchItemText>
    </>
  )
}

/**
 * Thin indeterminate bar pinned to the top edge of the results popover. It
 * conveys "a fresh search is in flight" without shifting layout or replacing
 * already-rendered results, so typing stays visually quiet.
 */
export function SearchLoadingBar() {
  return (
    <div
      class="pointer-events-none absolute inset-x-0 top-0 z-10 h-0.5 overflow-hidden"
      aria-hidden="true"
    >
      <div class="animate-indeterminate bg-accent h-full w-1/4 rounded-full" />
    </div>
  )
}

/**
 * Placeholder rows shown only on the first paint of a query — when there are
 * no prior results to keep visible. Reads as "content arriving" rather than a
 * spinner, which makes the popover feel instant while the request lands.
 */
export function SearchResultsSkeleton() {
  return (
    <div class="flex flex-col py-1" aria-hidden="true">
      <For each={[0, 1, 2, 3, 4]}>
        {() => (
          <div class="flex items-center gap-3 px-3 py-2">
            <Skeleton class="aspect-video w-16 shrink-0 rounded-sm" />
            <div class="flex min-w-0 flex-1 flex-col gap-1.5">
              <Skeleton class="h-3.5 w-2/5" />
              <Skeleton class="h-3 w-3/5" />
            </div>
          </div>
        )}
      </For>
    </div>
  )
}

export function EmptyBlock(props: {
  icon: JSX.Element
  title: string
  hint: string
}) {
  return (
    <div class="flex items-start gap-3 px-3 py-4">
      <span class="text-foreground-muted mt-0.5 [&_svg]:size-4">
        {props.icon}
      </span>
      <div class="flex flex-col gap-0.5">
        <span class="text-foreground text-sm font-semibold">{props.title}</span>
        <span class="text-foreground-muted text-xs font-semibold">
          {props.hint}
        </span>
      </div>
    </div>
  )
}
