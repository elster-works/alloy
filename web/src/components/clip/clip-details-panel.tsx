import { useNavigate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"

import { clipGameLabel } from "@/lib/clip-format"
import type { ClipRow } from "@/lib/clip-queries"
import { formatRelativeTime } from "@/lib/date-format"
import { formatCount } from "@/lib/number-format"
import { userAvatar } from "@/lib/user-display"

import {
  clipBrowserDownloadActionSupported,
  ClipBrowserDownloadMenuItem,
} from "./clip-download-button"
import { ClipMeta } from "./clip-meta"

export function ClipDetailsPanel(props: {
  row: ClipRow
  onRequestDelete: () => void
  deletePending: boolean
  /** Viewer dialog close button, level with the title. */
  closeAction?: JSX.Element
  /**
   * The player or image. It fills the left column and sets the sheet's
   * height; the clip's panel runs beside it.
   */
  media: JSX.Element
}) {
  const navigate = useNavigate()
  return (
    <div class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,1fr)_var(--clip-modal-sidebar)] lg:grid-rows-[minmax(0,1fr)]">
      <div class="min-w-0 self-center">{props.media}</div>
      {/* Size containment keeps the panel from setting the sheet's height:
          the media decides it. */}
      <aside class="border-border flex min-h-0 [scrollbar-width:thin] [scrollbar-color:var(--border-strong)_transparent] flex-col overflow-y-auto overscroll-contain border-l max-lg:border-t max-lg:border-l-0 lg:[contain:size]">
        <div class="px-5 pt-4 pb-5">
          <ClipMeta
            clipId={props.row.id}
            status={props.row.status}
            encodeActive={props.row.encodeActive}
            authorId={props.row.authorId}
            title={props.row.title}
            game={clipGameLabel(props.row)}
            gameRef={props.row.gameRef}
            views={formatCount(props.row.viewCount)}
            viewCount={props.row.viewCount}
            postedAt={formatRelativeTime(
              props.row.publishedAt ?? props.row.createdAt,
            )}
            privacy={props.row.privacy}
            description={props.row.description}
            mentions={props.row.mentions ?? []}
            tags={props.row.tags}
            uploader={{
              handle: props.row.authorUsername,
              name: props.row.authorUsername,
              avatar: userAvatar({
                id: props.row.authorId,
                username: props.row.authorUsername,
                image: props.row.authorImage,
              }),
            }}
            canDownload={clipBrowserDownloadActionSupported(props.row)}
            downloadAction={<ClipBrowserDownloadMenuItem row={props.row} />}
            onEdit={() => navigate(`/library/clips/${props.row.id}`)}
            closeAction={props.closeAction}
            onRequestDelete={props.onRequestDelete}
            deletePending={props.deletePending}
          />
        </div>
      </aside>
    </div>
  )
}
