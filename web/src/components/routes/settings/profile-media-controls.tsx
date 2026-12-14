import type { JSX } from "@solidjs/web"
import { createSignal, Show } from "solid-js"

import { t } from "@/i18n"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { ImageIcon, Trash2Icon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import type { MediaKind, useProfileMedia } from "./use-profile-media"

export function MediaEditOverlay(props: { children?: JSX.Element }) {
  return (
    // Inherits the container's radius so the mask always matches the
    // avatar/banner shape.
    <div class="absolute inset-0 flex items-center justify-center rounded-[inherit] bg-[oklch(12%_0.01_250)]/50 opacity-0 transition-opacity group-hover:opacity-100">
      <span class="inline-flex size-8 items-center justify-center rounded-full">
        {props.children}
      </span>
    </div>
  )
}

type ProfileMedia = ReturnType<typeof useProfileMedia>

// A clickable region in the live profile preview. When the element already
// has an image, clicking opens the change/remove menu; otherwise it opens the
// file picker directly. `children` is the rendered element, `overlay` the
// visible edit control.
export function EditZone(zone: {
  media: ProfileMedia
  kind: MediaKind
  hasImage: boolean
  class: string
  overlay: JSX.Element
  children: JSX.Element
}) {
  // Position the change/remove menu at the click, even on a wide banner.
  const [open, setOpen] = createSignal(false)
  const [point, setPoint] = createSignal<{ x: number; y: number }>()
  const anchor = {
    getBoundingClientRect: () =>
      DOMRect.fromRect({ ...point(), width: 1, height: 1 }),
  }
  const upload = () => zone.media.openFilePicker(zone.kind)
  const surface = () =>
    cn(
      "group focus-visible:outline-accent focus-visible:outline-2 focus-visible:-outline-offset-2",
      zone.class,
    )
  return (
    <Show
      when={zone.hasImage}
      fallback={
        <button
          type="button"
          disabled={zone.media.uploading()}
          onClick={upload}
          class={surface()}
        >
          {zone.children}
          {zone.overlay}
        </button>
      }
    >
      <DropdownMenu open={open()} onOpenChange={setOpen}>
        <DropdownMenuTrigger
          disabled={zone.media.uploading()}
          class={surface()}
          onKeyDown={() => setPoint(undefined)}
          onPointerDown={(event) => {
            if (!open()) setPoint({ x: event.clientX, y: event.clientY })
          }}
        >
          {zone.children}
          {zone.overlay}
        </DropdownMenuTrigger>
        <DropdownMenuContent
          anchor={point() ? anchor : undefined}
          class="text-foreground w-max min-w-44"
        >
          <DropdownMenuItem onSelect={upload}>
            <ImageIcon />
            <span>
              {zone.kind === "avatar"
                ? t("Upload new avatar")
                : t("Upload new banner")}
            </span>
          </DropdownMenuItem>
          <DropdownMenuItem
            variant="destructive"
            onSelect={() => zone.media.remove(zone.kind)}
          >
            <Trash2Icon />
            <span>
              {zone.kind === "avatar" ? t("Remove avatar") : t("Remove banner")}
            </span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </Show>
  )
}
