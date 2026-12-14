import { Show } from "solid-js"

import { ClipBrowserDownloadMenuItem } from "@/components/clip/clip-download-button"
import { ClipMetadataSection } from "@/components/clip/clip-metadata-editor"
import { t } from "@/i18n"
import type { ClipRow } from "@/lib/clip-queries"
import { formatBytes } from "@/lib/storage-format"
import { Chip } from "@/ui/components/chip"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { ChevronDownIcon, CloudIcon, Trash2Icon } from "@/ui/icons"

export function ClipFileLocation(props: {
  row: ClipRow
  onDelete?: () => void
  deleting: boolean
  disabled: boolean
}) {
  const sizeBytes = () => {
    const size = props.row.sourceSizeBytes
    return size !== null && size > 0 ? size : null
  }

  return (
    <ClipMetadataSection label={t("File Location")}>
      <div class="flex flex-col items-start gap-1.5">
        <DropdownMenu>
          <DropdownMenuTrigger
            render={(triggerProps) => (
              <Chip {...triggerProps} class="max-w-full justify-start" />
            )}
          >
            <CloudIcon />
            <span class="min-w-0 truncate">{t("On Server")}</span>
            <Show when={sizeBytes()}>
              {(size) => (
                <span class="text-foreground-faint font-normal">
                  {"("}
                  {formatBytes(size())}
                  {")"}
                </span>
              )}
            </Show>
            <ChevronDownIcon class="text-foreground-faint" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" class="min-w-56">
            <ClipBrowserDownloadMenuItem row={props.row} />
            <Show when={props.onDelete}>
              {(onDelete) => (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    disabled={props.disabled}
                    onSelect={onDelete()}
                  >
                    <Trash2Icon />
                    {props.deleting ? t("Deleting...") : t("Delete clip")}
                  </DropdownMenuItem>
                </>
              )}
            </Show>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </ClipMetadataSection>
  )
}
