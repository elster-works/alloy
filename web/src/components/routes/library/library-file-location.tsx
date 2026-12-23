import { Show } from "solid-js"

import { ClipBrowserDownloadMenuItem } from "@/components/clip/clip-download-button"
import { ClipMetadataSection } from "@/components/clip/clip-metadata-section"
import { t } from "@/i18n"
import type { ClipRow } from "@/lib/clip-queries"
import { formatBytes } from "@/lib/storage-format"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { ChevronDownIcon, CloudIcon, Trash2Icon } from "@/ui/icons"
import { fieldControlClassName } from "@/ui/lib/field-control"
import { cn } from "@/ui/lib/utils"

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
      <DropdownMenu>
        <DropdownMenuTrigger
          render={(triggerProps) => (
            <button
              {...triggerProps}
              type="button"
              class={cn(
                fieldControlClassName,
                "flex h-9 w-full min-w-0 items-center gap-2 pr-2.5 pl-3 text-left text-base leading-4 sm:h-8 sm:text-sm",
                "[&_svg]:text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0",
              )}
            />
          )}
        >
          <CloudIcon />
          <span class="min-w-0 truncate">{t("On Server")}</span>
          <Show when={sizeBytes()}>
            {(size) => (
              <span class="text-foreground-faint shrink-0">
                {"("}
                {formatBytes(size())}
                {")"}
              </span>
            )}
          </Show>
          <ChevronDownIcon class="ml-auto" />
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
    </ClipMetadataSection>
  )
}
