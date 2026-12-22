import type { JSX } from "@solidjs/web"
import { Match, Show, Switch } from "solid-js"

import {
  mobileDrawerContentClass,
  MobileDrawerHandle,
} from "@/components/app/mobile-drawer-surface"
import { t } from "@/i18n"
import { userProfileHref } from "@/lib/app-paths"
import { clipAuthor } from "@/lib/clip-format"
import type { ClipRow } from "@/lib/clip-queries"
import { PersonAvatar } from "@/ui/components/avatar"
import {
  Drawer,
  DrawerClose,
  DrawerContent,
  DrawerTitle,
  DrawerTrigger,
} from "@/ui/components/drawer"
import {
  CheckIcon,
  CircleAlertIcon,
  DownloadIcon,
  LoaderCircleIcon,
  MegaphoneIcon,
  MoreHorizontalIcon,
  PencilIcon,
  Share2Icon,
  Trash2Icon,
} from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

export function ClipAuthorLink(props: {
  row: ClipRow
  class: string
  textClassName: string
}) {
  const handle = () => props.row.authorUsername
  return (
    <a href={userProfileHref(handle())} class={props.class}>
      <PersonAvatar
        size="md"
        avatar={clipAuthor(props.row).avatar}
        alt={handle()}
      />
      <span class={props.textClassName}>{handle()}</span>
    </a>
  )
}

type MobileActionButtonProps = {
  icon: JSX.Element
  onClick: () => void
  disabled?: boolean
  class?: string
  ariaLabel: string
  title?: string
}

function MobileActionButton(props: MobileActionButtonProps) {
  return (
    <button
      type="button"
      onClick={() => props.onClick()}
      disabled={props.disabled}
      class={props.class ?? "flex flex-col items-center gap-0.5"}
      aria-label={props.ariaLabel}
      title={props.title}
    >
      {props.icon}
    </button>
  )
}

type MobileActionsRailProps = {
  clipTitle: string
  canEdit: boolean
  canDelete: boolean
  deleting: boolean
  /** The clip can be downloaded through the browser. */
  canDownload: boolean
  /** Admin-only: queue the clip's announcement webhooks again. */
  reannounce: { onReannounce: () => void; disabled: boolean } | null
  shareState: "idle" | "pending" | "success" | "error"
  shareError: string | null
  shareDisabled: boolean
  iconSizeClassName: string
  onShare: () => void
  onDownload: () => void
  onEdit: () => void
  onDelete: () => void
}

export function MobileActionsRail(props: MobileActionsRailProps) {
  return (
    <>
      <MobileActionButton
        onClick={props.onShare}
        disabled={props.shareDisabled || props.shareState === "pending"}
        class="flex flex-col items-center"
        ariaLabel={t("Share")}
        title={
          props.shareDisabled
            ? t("Clip link is disabled")
            : (props.shareError ?? undefined)
        }
        icon={
          <Switch
            fallback={
              <Share2Icon class={cn(props.iconSizeClassName, "text-white")} />
            }
          >
            <Match when={props.shareState === "pending"}>
              <LoaderCircleIcon
                class={cn(props.iconSizeClassName, "animate-spin text-white")}
              />
            </Match>
            <Match when={props.shareState === "success"}>
              <CheckIcon class={cn(props.iconSizeClassName, "text-success")} />
            </Match>
            <Match when={props.shareState === "error"}>
              <CircleAlertIcon
                class={cn(props.iconSizeClassName, "text-destructive")}
              />
            </Match>
          </Switch>
        }
      />
      <Show when={props.canEdit || props.canDelete || props.canDownload}>
        <Drawer>
          <DrawerTrigger
            render={(triggerProps) => (
              <button
                {...triggerProps}
                type="button"
                class="flex flex-col items-center"
                aria-label={t("Clip actions")}
              >
                {/* Same white as the rail's other glyphs; the rotation makes the
                    horizontal dots read as the usual vertical overflow menu. */}
                <MoreHorizontalIcon
                  class={cn(props.iconSizeClassName, "rotate-90 text-white")}
                />
              </button>
            )}
          />
          {/* A bottom sheet, like the share and overflow sheets of other
              phone apps: full-width rows within thumb reach instead of a small
              menu anchored to the rail. Rendered on the body, so it takes
              the page's theme instead of the viewer's forced dark one. */}
          <DrawerContent
            container={document.body}
            class={mobileDrawerContentClass}
          >
            <MobileDrawerHandle />
            <DrawerTitle class="truncate px-4 pt-3 pb-2 text-base">
              {props.clipTitle}
            </DrawerTitle>
            <div class="flex flex-col px-2 pb-[max(1rem,env(safe-area-inset-bottom))]">
              <Show when={props.canDownload}>
                <DrawerClose
                  type="button"
                  class={sheetRowClass}
                  onClick={() => props.onDownload()}
                >
                  <DownloadIcon />
                  {t("Download")}
                </DrawerClose>
              </Show>
              <Show when={props.canEdit}>
                <DrawerClose
                  type="button"
                  class={sheetRowClass}
                  onClick={() => props.onEdit()}
                >
                  <PencilIcon />
                  {t("Edit")}
                </DrawerClose>
              </Show>
              <Show when={props.reannounce}>
                {(reannounce) => (
                  <DrawerClose
                    type="button"
                    class={sheetRowClass}
                    disabled={reannounce().disabled}
                    onClick={() => reannounce().onReannounce()}
                  >
                    <MegaphoneIcon />
                    {t("Reannounce")}
                  </DrawerClose>
                )}
              </Show>
              <Show when={props.canDelete}>
                <DrawerClose
                  type="button"
                  class={cn(
                    sheetRowClass,
                    "text-destructive [&>svg]:text-destructive",
                  )}
                  disabled={props.deleting}
                  onClick={() => props.onDelete()}
                >
                  <Trash2Icon />
                  {t("Delete")}
                </DrawerClose>
              </Show>
            </div>
          </DrawerContent>
        </Drawer>
      </Show>
    </>
  )
}

const sheetRowClass = cn(
  "flex min-h-12 w-full items-center gap-3 rounded-lg px-3 text-left text-base font-medium outline-none",
  "hover:bg-surface-raised focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50",
  "[&>svg]:size-5 [&>svg]:shrink-0 [&>svg]:text-foreground-dim",
)
