import { createSignal, createUniqueId, For, Show } from "solid-js"

import { ImageCropDialog } from "@/components/media/image-crop-dialog"
import type { CropMode } from "@/components/media/image-crop-utils"
import { createImagePicker } from "@/components/media/image-file-picker"
import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { ImageIcon, Trash2Icon, UploadIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import {
  GAME_ASSET_FIELDS,
  GAME_ASSET_ROLES,
  GAME_ASSET_URL,
  type AdminGameRow,
  type GameAssetRole,
} from "./admin-game-data"
import type { createGameArtwork } from "./game-artwork"
import { SteamGridDBArtworkGrid } from "./steamgriddb-artwork-grid"

/**
 * Crop frames matching the sizes the server renders each role to. The logo is
 * missing on purpose: it is a transparent wordmark of any aspect, which the
 * server fits rather than crops, so it uploads untouched.
 */
const ROLE_CROP_MODE = {
  hero: "gameHero",
  grid: "gameGrid",
  icon: "gameIcon",
  logo: null,
} satisfies Record<GameAssetRole, CropMode | null>

export function GameArtworkEditor(props: {
  game?: AdminGameRow
  artwork: ReturnType<typeof createGameArtwork>
  disabled: boolean
}) {
  const [role, setRole] = createSignal<GameAssetRole>("grid")
  const [cropping, setCropping] = createSignal<{
    role: GameAssetRole
    file: File
  } | null>(null)
  const { fileInput, openFilePicker } = createImagePicker<GameAssetRole>(
    (file, role) => {
      if (ROLE_CROP_MODE[role]) setCropping({ role, file })
      else props.artwork.stageFile(role, file)
    },
  )
  const headingId = createUniqueId()
  const sourceId = () =>
    props.game?.steamgriddbId != null ? props.game.id : null
  const liveUrl = (item: GameAssetRole) =>
    props.game?.[GAME_ASSET_URL[item]] ?? null
  const src = (item: GameAssetRole) => {
    const change = props.artwork.staged()[item]
    if (!change) return liveUrl(item)
    return change.kind === "remove" ? null : change.preview
  }
  const selectedUrl = () => {
    const change = props.artwork.staged()[role()]
    if (!change) return liveUrl(role())
    return change.kind === "url" ? change.url : null
  }

  return (
    <div role="group" aria-labelledby={headingId} class="flex flex-col gap-2">
      <span id={headingId} class="text-sm leading-4 font-medium">
        {t("Artwork")}
      </span>
      <div class="grid grid-cols-4 gap-2">
        <For each={GAME_ASSET_ROLES}>
          {(item) => (
            <ArtworkTile
              label={GAME_ASSET_FIELDS[item].label}
              src={src(item)}
              changed={!!props.game && !!props.artwork.staged()[item]}
              selected={item === role()}
              disabled={props.disabled}
              onSelect={() => {
                setRole(item)
                // With nothing to browse, an empty slot has one possible next
                // step, so selecting it goes straight to the file picker.
                if (!sourceId() && !src(item)) {
                  openFilePicker(item)
                }
              }}
            />
          )}
        </For>
      </div>

      <div class="flex min-h-7 items-center justify-between gap-3">
        <span class="text-foreground-muted min-w-0 text-xs">
          {GAME_ASSET_FIELDS[role()].description}
        </span>
        <div class="flex shrink-0 items-center gap-1.5">
          <Show when={src(role())}>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={props.disabled}
              onClick={() =>
                props.artwork.stage(
                  role(),
                  liveUrl(role()) ? { kind: "remove" } : null,
                )
              }
            >
              <Trash2Icon />
              {t("Remove")}
            </Button>
          </Show>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            disabled={props.disabled}
            onClick={() => openFilePicker(role())}
          >
            <UploadIcon />
            {src(role()) ? t("Replace") : t("Upload")}
          </Button>
        </div>
      </div>

      <Show when={sourceId()}>
        {(id) => (
          <SteamGridDBArtworkGrid
            gameId={id()}
            role={role()}
            selectedUrl={selectedUrl()}
            disabled={props.disabled}
            onPick={(asset) =>
              // Picking the stored image undoes the staged change.
              props.artwork.stage(
                role(),
                asset.url === liveUrl(role())
                  ? null
                  : {
                      kind: "url",
                      url: asset.url,
                      preview: asset.thumb ?? asset.url,
                    },
              )
            }
          />
        )}
      </Show>

      {fileInput()}
      <ImageCropDialog
        file={cropping()?.file ?? null}
        // Only roles with a crop mode ever open the dialog; the fallback keeps
        // it mounted (and animating out) once the pending crop clears.
        mode={ROLE_CROP_MODE[cropping()?.role ?? "grid"] ?? "gameGrid"}
        onCancel={() => setCropping(null)}
        onApply={async (blob) => {
          const pending = cropping()
          if (!pending) return
          props.artwork.stageFile(
            pending.role,
            new File([blob], pending.file.name, {
              type: blob.type,
            }),
          )
          setCropping(null)
        }}
      />
    </div>
  )
}

function ArtworkTile(props: {
  label: string
  src: string | null
  changed: boolean
  selected: boolean
  disabled: boolean
  onSelect: () => void
}) {
  return (
    <button
      type="button"
      aria-pressed={props.selected ? "true" : "false"}
      disabled={props.disabled}
      onClick={() => props.onSelect()}
      class={cn(
        "flex min-w-0 flex-col gap-1.5 rounded-lg border p-1.5 text-left",
        "transition-colors duration-[var(--duration-fast)] ease-[var(--ease-out)]",
        "focus-visible:ring-ring focus-visible:ring-offset-background focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none",
        "disabled:pointer-events-none disabled:opacity-60",
        props.selected
          ? "border-accent-border bg-surface-raised text-foreground"
          : "border-border text-foreground-muted hover:border-border-strong hover:text-foreground",
      )}
    >
      <span
        class={cn(
          "bg-surface-sunken flex h-14 items-center justify-center overflow-hidden rounded-md sm:h-16",
          // An empty slot reads as an outline waiting to be filled.
          props.src ? null : "border-border-strong border border-dashed",
        )}
      >
        <Show
          when={props.src}
          fallback={
            <ImageIcon
              class="text-foreground-faint size-4"
              aria-hidden="true"
            />
          }
        >
          {(src) => (
            <img
              src={src()}
              alt=""
              class="block max-h-full max-w-full object-contain"
            />
          )}
        </Show>
      </span>
      <span class="flex min-w-0 items-center gap-1.5 px-0.5 text-xs leading-4 font-semibold">
        <span class="truncate">{props.label}</span>
        <Show when={props.changed}>
          <span
            title={t("Unsaved")}
            class="bg-accent size-1.5 shrink-0 rounded-full"
          >
            <span class="sr-only">{t("Unsaved")}</span>
          </span>
        </Show>
      </span>
    </button>
  )
}
