import { createDeferred, createMemo, Errored, Loading, Show } from "solid-js"

import { DeleteClipDialog, useClipDelete } from "@/components/clip/clip-delete"
import {
  ClipPlayback,
  clipPageAspectRatio,
} from "@/components/clip/clip-player"
import { useClipAccess } from "@/components/clip/use-clip-access"
import { EmptyState } from "@/components/feedback/empty-state"
import { t } from "@/i18n"
import { type ClipRow, getClip, useClipEncodePolling } from "@/lib/clip-queries"
import { clipThumbnailUrl } from "@/lib/clip-urls"
import { isHttpNotFound } from "@/lib/http-not-found"
import { usePageTitle } from "@/lib/page-title"
import { AppMain } from "@/ui/components/app-shell"
import { Card } from "@/ui/components/card"
import { LoadingState } from "@/ui/components/loading-state"
import { useMediaQuery } from "@/ui/hooks/use-media-query"
import { VideoOffIcon } from "@/ui/icons"

import {
  ClipEditorDetails,
  type ClipDetailsProps,
  useClipRowMetadataDraft,
} from "./library-clip-editor-details"
import {
  ClipEditorStage,
  useClipEditorMedia,
} from "./library-clip-editor-media"
import { MobileClipEditor } from "./library-clip-editor-mobile"
import { useClipTrim } from "./library-clip-trim"
import {
  BackToLibraryButton,
  LibraryEditorLeaveGuard,
} from "./library-editor-shared"
import {
  useLibraryEditorShortcuts,
  useLibraryEntryNavigation,
  type LibraryNavigation,
} from "./library-entry-navigation"
import {
  LibraryScreenshotEditor,
  useLibraryScreenshotEdit,
} from "./library-screenshot-editor"

/**
 * Edit view for an uploaded clip: the stage and trimmer on the left, and a
 * details sheet on the right. Saving the trim cuts the clip's media on the
 * server and reprocesses it in place.
 */
export function LibraryClipEditorPage(props: { clipId: string }) {
  return (
    <Errored fallback={<ClipNotFound />}>
      <Loading
        on={props.clipId}
        fallback={
          <AppMain>
            <LoadingState class="py-16" />
          </AppMain>
        }
      >
        <LibraryClipEditorContent clipId={props.clipId} />
      </Loading>
    </Errored>
  )
}

function ClipNotFound() {
  usePageTitle(() => t("Clip not found"))

  return (
    <AppMain>
      <EmptyState
        icon={VideoOffIcon}
        size="lg"
        fill
        title={t("Clip not found")}
        hint={t("It may have been deleted, or you may not have access to it.")}
        action={<BackToLibraryButton />}
      />
    </AppMain>
  )
}

function LibraryClipEditorContent(props: { clipId: string }) {
  // Deferred: a poll's refetch keeps the clip on screen (and readable from
  // handlers and microtasks) until the fresh row lands. If that refetch
  // fails, the clip and its unsaved edits stay; only a clip that is gone
  // closes the editor.
  const clip = createDeferred<ClipRow>((shown) => {
    const { clipId } = props
    return getClip(clipId).catch((cause: unknown) => {
      if (shown?.id === clipId && !isHttpNotFound(cause)) return shown
      throw cause
    })
  })
  // Follows a trim or re-encode until the new media is published.
  useClipEncodePolling(clip)
  usePageTitle(() => clip().title)
  const navigation = useLibraryEntryNavigation(() => props.clipId)
  const clipId = createMemo(() => clip().id)

  return (
    <AppMain class="p-4 md:p-6">
      {/* One editor per clip. Its unsaved edits outlive processing, new media
          and background refetches. */}
      <Show when={clipId()} keyed>
        {(_clipId) => <ClipEditorBody row={clip()} navigation={navigation} />}
      </Show>
    </AppMain>
  )
}

function ClipEditorBody(props: {
  row: ClipRow
  navigation: LibraryNavigation
}) {
  const row = () => props.row
  const isImage = () => props.row.mediaKind === "image"
  const mediaPending = () => props.row.status !== "ready"
  const processing = () => mediaPending() || props.row.encodeActive
  // Matches the app shell's mobile breakpoint (the bottom nav takes over
  // below md), so the touch editor and the mobile chrome appear together.
  const desktopLayout = useMediaQuery("(min-width: 768px)")
  const access = useClipAccess(() => props.row.authorId)
  const canReplaceMedia = () => access.isOwner() && access.canEdit()
  const canTrim = () => canReplaceMedia() && !processing() && !isImage()
  const screenshot = useLibraryScreenshotEdit({
    row,
    disabled: () => !canReplaceMedia() || processing() || !isImage(),
  })
  // A trim or re-encode, here or elsewhere, replaces the media under the
  // player. Only the playback and trim state belong to it and start over.
  const mediaKey = createMemo(() =>
    JSON.stringify([
      processing(),
      props.row.sourceVersion,
      props.row.trimStartMs,
      props.row.trimEndMs,
    ]),
  )
  const trim = createMemo(() => {
    mediaKey()
    return useClipTrim({ row, mediaPending, canTrim })
  })
  // A ready clip keeps its committed server media during a background
  // re-encode.
  const media = useClipEditorMedia(row, mediaPending)
  const deleteFlow = useClipDelete({
    row,
    neighbor: () => props.navigation.next() ?? props.navigation.prev(),
    onDeleted: (neighbor) => props.navigation.afterDelete(neighbor),
  })

  const metadata = useClipRowMetadataDraft(row)
  const mediaDirty = () => (isImage() ? screenshot.changed() : trim().changed())
  const hasUnsavedEdits = () => metadata.dirty() || mediaDirty()

  useLibraryEditorShortcuts({
    navigation: props.navigation,
    hasUnsavedEdits,
    onDelete: () => {
      if (access.canDelete()) deleteFlow.openDialog()
    },
    togglePlayback: () => trim().playback.togglePlayback(),
  })

  const details: ClipDetailsProps = {
    navigation: props.navigation,
    get row() {
      return props.row
    },
    get canManage() {
      return access.canEdit()
    },
    get canDelete() {
      return access.canDelete()
    },
    onRequestDelete: deleteFlow.openDialog,
    get deleting() {
      return deleteFlow.pending()
    },
    get canSaveMedia() {
      return isImage() ? screenshot.changed() : trim().canSave()
    },
    get mediaPending() {
      return isImage() ? screenshot.saving() : trim().pending()
    },
    get mediaError() {
      return isImage() ? screenshot.error() : trim().error()
    },
    onSaveMedia: () => (isImage() ? screenshot.save() : trim().save()),
    metadata,
  }

  return (
    <section class="flex w-full flex-col lg:h-full lg:min-h-0">
      <Show
        when={desktopLayout() || isImage()}
        fallback={
          <MobileClipEditor
            media={media}
            playback={trim().playback}
            processing={processing()}
            canTrim={canTrim()}
            initialTrim={trim().initialTrim()}
            details={details}
          />
        }
      >
        <div class="grid w-full grid-cols-1 items-start gap-6 lg:h-full lg:min-h-0 lg:grid-cols-[minmax(0,1fr)_400px] lg:grid-rows-1 lg:items-stretch">
          <Show
            when={isImage()}
            fallback={
              <Show when={trim().playback} keyed>
                {(playback) => (
                  <ClipEditorStage
                    row={props.row}
                    media={media}
                    playback={playback}
                    processing={processing()}
                    canManage={access.canEdit()}
                    navigation={props.navigation}
                  />
                )}
              </Show>
            }
          >
            <Show
              when={props.row.status === "ready"}
              fallback={
                <ClipPlayback
                  row={{
                    id: props.row.id,
                    playbackContentType: props.row.sourceContentType,
                    sourceVersion: props.row.sourceVersion,
                    status: props.row.status,
                    failureReason: props.row.failureReason,
                  }}
                  poster={clipThumbnailUrl(props.row.id)}
                  aspectRatio={clipPageAspectRatio(props.row)}
                />
              }
            >
              <Show when={`${props.row.id}:${props.row.sourceVersion}`} keyed>
                {(_source) => (
                  <LibraryScreenshotEditor
                    navigation={props.navigation}
                    state={screenshot}
                    disabled={!canReplaceMedia() || processing()}
                  />
                )}
              </Show>
            </Show>
          </Show>

          <Card role="complementary" class="min-w-0 self-stretch lg:min-h-0">
            <ClipEditorDetails {...details} />
          </Card>
        </div>
      </Show>

      <DeleteClipDialog flow={deleteFlow} />
      <LibraryEditorLeaveGuard
        navigation={props.navigation}
        hasUnsavedEdits={hasUnsavedEdits()}
      />
    </section>
  )
}
