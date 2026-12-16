import type { ComponentProps, JSX } from "@solidjs/web"
import { Show } from "solid-js"

import { t } from "@/i18n"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { PencilIcon, Trash2Icon } from "@/ui/icons"

/** Renders the menu's trigger; spread the props onto the element. */
type ClipActionsMenuTrigger = NonNullable<
  ComponentProps<typeof DropdownMenuTrigger>["render"]
>

/**
 * Overflow menu for the clip viewer: download for anyone who can access the
 * clip, then edit, admin actions and delete for owners and admins. Renders
 * nothing when the viewer has none of these.
 */
export function ClipActionsMenu(props: {
  renderTrigger: ClipActionsMenuTrigger
  canEdit: boolean
  canDelete: boolean
  deleting: boolean
  /** Whether `downloadAction` renders an item. */
  canDownload: boolean
  downloadAction?: JSX.Element
  /** Extra items between Edit and Delete; callers gate them on admin. */
  adminActions?: JSX.Element
  onEdit: () => void
  onDelete: () => void
}) {
  const canManage = () => props.canEdit || props.canDelete
  return (
    <Show when={canManage() || props.canDownload}>
      <DropdownMenu>
        <DropdownMenuTrigger render={props.renderTrigger} />
        <DropdownMenuContent
          align="end"
          class="w-max max-w-[calc(100dvw-2rem)] min-w-56"
        >
          <Show when={props.canDownload}>{props.downloadAction}</Show>
          <Show when={canManage() && props.canDownload}>
            <DropdownMenuSeparator />
          </Show>
          <Show when={props.canEdit}>
            <DropdownMenuItem onSelect={() => props.onEdit()}>
              <PencilIcon /> {t("Edit")}
            </DropdownMenuItem>
            {props.adminActions}
          </Show>
          <Show when={props.canEdit && props.canDelete}>
            <DropdownMenuSeparator />
          </Show>
          <Show when={props.canDelete}>
            <DropdownMenuItem
              variant="destructive"
              disabled={props.deleting}
              onSelect={() => props.onDelete()}
            >
              <Trash2Icon /> {t("Delete")}
            </DropdownMenuItem>
          </Show>
        </DropdownMenuContent>
      </DropdownMenu>
    </Show>
  )
}
