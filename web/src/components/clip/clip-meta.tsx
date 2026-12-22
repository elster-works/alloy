import { useNavigate } from "@solidjs/router"
import { Dynamic, type JSX } from "@solidjs/web"
import { createSignal, Match, Show, Switch } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import { t, tp } from "@/i18n"
import { gameHref, userProfileHref } from "@/lib/app-paths"
import { PRIVACY_BY_VALUE } from "@/lib/clip-fields"
import { clipAuthor, clipGameLabel } from "@/lib/clip-format"
import { reEncodeClip, type ClipRow } from "@/lib/clip-queries"
import { formatRelativeTime } from "@/lib/date-format"
import { formatCount } from "@/lib/number-format"
import { TintedAvatar } from "@/ui/components/avatar"
import { Button } from "@/ui/components/button"
import { DropdownMenuItem } from "@/ui/components/dropdown-menu"
import { GameIcon } from "@/ui/components/game-icon"
import {
  CheckIcon,
  CircleAlertIcon,
  MoreVerticalIcon,
  RefreshCwIcon,
  Share2Icon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { ClipActionsMenu } from "./clip-actions-menu"
import {
  clipBrowserDownloadActionSupported,
  ClipBrowserDownloadMenuItem,
} from "./clip-download-button"
import { ClipMentionsRow } from "./clip-mentions-row"
import { ClipReannounceMenuItem } from "./clip-reannounce-menu-item"
import { ClipTagsRow } from "./clip-tags-row"
import { renderHashtagTokens } from "./description-tokens"
import { useClipAccess } from "./use-clip-access"
import { useClipShare } from "./use-clip-share"

interface ClipMetaProps {
  row: ClipRow
  onRequestDelete: () => void
  deletePending: boolean
  /** Viewer dialog close button, level with the title. */
  closeAction?: JSX.Element
}

function ClipMeta(props: ClipMetaProps) {
  const author = () => props.row.authorUsername
  const views = () => props.row.viewCount

  return (
    <section class="flex flex-col gap-3">
      {/* Who posted it and in which game on the left, everything you can do
          on the right, then the clip itself: its title, views and age, then
          the author's words. */}
      <div class="flex min-w-0 items-center gap-3">
        <a
          href={userProfileHref(author())}
          aria-label={t("Open {name}'s profile", { name: author() })}
          class="focus-visible:ring-ring flex shrink-0 rounded-full focus-visible:ring-2 focus-visible:outline-none"
        >
          <TintedAvatar size="lg" avatar={clipAuthor(props.row).avatar} />
        </a>
        <div class="flex min-w-0 flex-1 flex-col">
          {/* Two 18px lines, so the pair is exactly the avatar's height. */}
          <a
            href={userProfileHref(author())}
            tabindex={-1}
            class="text-foreground hover:text-accent min-w-0 truncate text-[14px] leading-[18px] font-semibold underline-offset-2 hover:underline"
          >
            {author()}
          </a>
          <ClipGameLink row={props.row} />
        </div>
        <div class="flex shrink-0 items-center gap-0.5">
          <ClipMetaActions {...props} />
          {props.closeAction}
        </div>
      </div>
      <div class="flex min-w-0 flex-col gap-1 pt-1">
        <ClipTitleWithVisibility
          title={props.row.title}
          privacy={props.row.privacy}
          heading="h1"
          class="min-w-0"
          titleClassName="text-foreground min-w-0 text-lg leading-6 font-semibold tracking-[-0.01em] wrap-break-word"
        />
        <div class="text-foreground-dim flex items-center gap-x-1.5 text-xs leading-5">
          <span class="tabular-nums">
            {formatCount(views())} {tp(views(), "view", "views")}
          </span>
          <span aria-hidden="true" class="text-foreground-faint shrink-0">
            ·
          </span>
          <span>
            {formatRelativeTime(props.row.publishedAt ?? props.row.createdAt)}
          </span>
        </div>
      </div>

      <ClipMentionsRow mentions={props.row.mentions ?? []} />

      <Show when={props.row.description?.trim()}>
        <p class="text-foreground-muted text-sm leading-relaxed wrap-break-word whitespace-pre-wrap">
          {renderHashtagTokens(props.row.description ?? "")}
        </p>
      </Show>

      <ClipTagsRow tags={props.row.tags} class="pt-0.5" />
    </section>
  )
}

/** Share and the ⋮ menu next to the title. */
function ClipMetaActions(props: ClipMetaProps) {
  const navigate = useNavigate()
  const access = useClipAccess(() => props.row.authorId)
  const [reEncodePending, setReEncodePending] = createSignal(false)
  const share = useClipShare(() => props.row)
  // Icon-only, so the glyph carries the outcome and the label names it.
  const shareState = () => share.feedback().state
  const shareLabel = () =>
    props.row.privacy === "private"
      ? t("Clip link is disabled")
      : shareState() === "success"
        ? t("Link copied")
        : t("Share clip")

  const reEncode = () => {
    setReEncodePending(true)
    // `reEncodeClip` toasts its own failure and never rejects.
    void reEncodeClip(props.row.id).finally(() => setReEncodePending(false))
  }

  return (
    <>
      <Button
        variant="ghost"
        size="icon"
        onClick={() => void share.share()}
        disabled={props.row.privacy === "private" || shareState() === "pending"}
        aria-label={shareLabel()}
        title={shareLabel()}
      >
        <Switch fallback={<Share2Icon class="size-4" />}>
          <Match when={shareState() === "success"}>
            <CheckIcon class="text-success size-4" />
          </Match>
          <Match when={shareState() === "error"}>
            <CircleAlertIcon class="text-danger size-4" />
          </Match>
        </Switch>
      </Button>
      <span class="sr-only" role="status">
        {shareState() === "success"
          ? t("Link copied")
          : shareState() === "error"
            ? t("Try again")
            : ""}
      </span>
      <ClipActionsMenu
        renderTrigger={(triggerProps) => (
          <Button
            {...triggerProps}
            variant="ghost"
            size="icon"
            aria-label={t("Clip actions")}
          >
            <MoreVerticalIcon class="size-4" />
          </Button>
        )}
        canEdit={access.canEdit()}
        canDelete={access.canDelete()}
        deleting={props.deletePending}
        canDownload={clipBrowserDownloadActionSupported(props.row)}
        downloadAction={<ClipBrowserDownloadMenuItem row={props.row} />}
        adminActions={
          <Show when={access.isAdmin()}>
            <Show
              when={
                props.row.status === "failed" || props.row.status === "ready"
              }
            >
              <DropdownMenuItem
                onSelect={reEncode}
                disabled={props.row.encodeActive || reEncodePending()}
              >
                <RefreshCwIcon
                  class={cn(props.row.encodeActive && "animate-spin")}
                />
                {props.row.encodeActive ? t("Re-encoding") : t("Re-encode")}
              </DropdownMenuItem>
            </Show>
            <Show
              when={
                props.row.status === "ready" && props.row.privacy === "public"
              }
            >
              <ClipReannounceMenuItem
                clipId={props.row.id}
                disabled={props.row.encodeActive}
              />
            </Show>
          </Show>
        }
        onEdit={() => navigate(`/library/clips/${props.row.id}`)}
        onDelete={props.onRequestDelete}
      />
    </>
  )
}

function ClipGameLink(props: { row: ClipRow }) {
  const game = () => clipGameLabel(props.row)
  const gameRef = () => props.row.gameRef
  const body = () => (
    <>
      <GameIcon
        src={gameRef()?.iconUrl ?? gameRef()?.logoUrl ?? null}
        name={game()}
        size="md"
      />
      <span class="truncate">{game()}</span>
    </>
  )
  const className =
    "text-foreground-dim inline-flex min-w-0 self-start items-center gap-1.5 text-[13px] leading-[18px] font-normal"
  return (
    <Show when={gameRef()} fallback={<span class={className}>{body()}</span>}>
      {(ref) => (
        <a
          href={gameHref(ref().slug)}
          class={cn(
            className,
            "rounded-sm hover:text-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
          )}
          title={game()}
        >
          {body()}
        </a>
      )}
    </Show>
  )
}

function ClipVisibilityBadge(props: { privacy: ClipPrivacy; class?: string }) {
  const display = () => PRIVACY_BY_VALUE[props.privacy]

  return (
    <span
      class={cn(
        "text-foreground-muted inline-flex h-5 shrink-0 items-center gap-1.5 rounded-sm bg-surface-raised px-1.5 text-xs leading-none font-semibold",
        props.class,
      )}
      title={display().label}
      aria-label={display().label}
    >
      <Dynamic component={display().icon} class="size-3" aria-hidden="true" />
      {display().label}
    </span>
  )
}

function ClipTitleWithVisibility(props: {
  title: string
  privacy: ClipPrivacy
  heading?: "h1" | "h2"
  class?: string
  titleClassName: string
}) {
  return (
    <div
      class={cn(
        "flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1",
        props.class,
      )}
    >
      <Dynamic component={props.heading ?? "h2"} class={props.titleClassName}>
        {props.title}
      </Dynamic>
      <Show when={props.privacy !== "public"}>
        <ClipVisibilityBadge privacy={props.privacy} />
      </Show>
    </div>
  )
}

export { ClipMeta, ClipTitleWithVisibility, ClipVisibilityBadge }
