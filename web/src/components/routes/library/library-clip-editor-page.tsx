import {
  createDeferred,
  createMemo,
  createSignal,
  Errored,
  Loading,
  Show,
} from "solid-js"

import {
  MIN_TRIM_MS,
  sameTrimRange,
  toPersistedTrimRange,
  type TrimRange,
  useTrimPlayback,
} from "@/components/clip-editor/use-trim-playback"
import { DeleteClipDialog, useClipDelete } from "@/components/clip/clip-delete"
import {
  ClipPlayback,
  clipPageAspectRatio,
} from "@/components/clip/clip-player"
import { useClipAccess } from "@/components/clip/use-clip-access"
import { EmptyState } from "@/components/feedback/empty-state"
import { t } from "@/i18n"
import {
  type ClipRow,
  getClip,
  trimClip,
  useClipEncodePolling,
} from "@/lib/clip-queries"
import { clipThumbnailUrl } from "@/lib/clip-urls"
import { errorMessage } from "@/lib/error-message"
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
    <Errored
      fallback={
        <AppMain>
          <EmptyState
            icon={VideoOffIcon}
            size="lg"
            fill
            title={t("Clip not found")}
            hint={t(
              "It may have been deleted, or you may not have access to it.",
            )}
            action={<BackToLibraryButton />}
          />
        </AppMain>
      }
    >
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

function LibraryClipEditorContent(props: { clipId: string }) {
  // Deferred: a poll's refetch keeps the clip on screen (and readable from
  // handlers and microtasks) until the fresh row lands.
  const clip = createDeferred(() => getClip(props.clipId))
  // Follows a trim or re-encode until the new media is published.
  useClipEncodePolling(clip)
  // Outside the keyed body, so a processing flip doesn't rebuild the list.
  const navigation = useLibraryEntryNavigation(() => props.clipId)
  const mediaPending = () => clip().status !== "ready"
  const processing = () => mediaPending() || clip().encodeActive
  // Keyed by clip id: edits reset when navigating between clips, but survive
  // background detail refetches. The processing key also resets playback
  // when a newly published server preview takes over or a background
  // re-encode commits replacement media.
  const bodyKey = createMemo(
    () => `${clip().id}:${processing() ? "processing" : "ready"}`,
  )

  return (
    <AppMain class="p-4 md:p-6">
      <Show when={bodyKey()} keyed>
        {(_key) => (
          <ClipEditorBody
            row={clip()}
            processing={processing()}
            mediaPending={mediaPending()}
            navigation={navigation}
          />
        )}
      </Show>
    </AppMain>
  )
}

function ClipEditorBody(props: {
  row: ClipRow
  processing: boolean
  mediaPending: boolean
  navigation: LibraryNavigation
}) {
  const row = () => props.row
  const isImage = () => props.row.mediaKind === "image"
  // Matches the app shell's mobile breakpoint (the bottom nav takes over
  // below md), so the touch editor and the mobile chrome appear together.
  const desktopLayout = useMediaQuery("(min-width: 768px)")
  const access = useClipAccess(() => props.row.authorId)
  const canTrim = () => access.isOwner() && !props.processing && !isImage()
  const screenshot = useLibraryScreenshotEdit({
    row,
    disabled: () => !access.isOwner() || props.processing || !isImage(),
  })
  // Persisted trim bounds are in the ready server source's timeline.
  const initialTrim = createMemo<TrimRange | undefined>(() =>
    !props.mediaPending &&
    props.row.trimStartMs !== null &&
    props.row.trimEndMs !== null
      ? { startMs: props.row.trimStartMs, endMs: props.row.trimEndMs }
      : undefined,
  )
  const playback = useTrimPlayback({
    // The editor timeline is the uncut source's. durationMs (the cut's
    // length) understates it, so when the source duration is missing the
    // seeded trim must still fit — clamping bounds into the cut's shorter
    // timeline would corrupt them.
    initialDurationMs: () =>
      Math.max(
        props.row.sourceDurationMs ?? props.row.durationMs ?? 0,
        initialTrim()?.endMs ?? 0,
      ),
    initialTrim,
    canTrim,
  })
  const [trimPending, setTrimPending] = createSignal(false)
  const [trimFailure, setTrimFailure] = createSignal<unknown>(null)
  const trimChanged = () =>
    !sameTrimRange(
      toPersistedTrimRange(playback.trim(), playback.trimmed()),
      initialTrim() ?? null,
    )
  const canSaveTrim = () =>
    canTrim() &&
    trimChanged() &&
    playback.rangeMs() >= MIN_TRIM_MS &&
    !trimPending()
  // A ready clip keeps its committed server media during a background
  // re-encode.
  const media = useClipEditorMedia(row, () => props.mediaPending)
  const deleteFlow = useClipDelete({
    row,
    neighbor: () => props.navigation.next() ?? props.navigation.prev(),
    onDeleted: (neighbor) => props.navigation.afterDelete(neighbor),
  })

  const metadata = useClipRowMetadataDraft(row)
  const mediaDirty = () =>
    isImage() ? screenshot.changed() : canTrim() && trimChanged()
  const hasUnsavedEdits = () => metadata.dirty() || mediaDirty()

  useLibraryEditorShortcuts({
    navigation: props.navigation,
    hasUnsavedEdits,
    onDelete: () => {
      if (access.canDelete()) deleteFlow.openDialog()
    },
    togglePlayback: playback.togglePlayback,
  })

  // Resolves true only when the trim was persisted, so callers that leave a
  // trim UI on save (the mobile trim view) can stay put on failure.
  const handleSaveTrim = async (): Promise<boolean> => {
    if (!canSaveTrim()) return false
    playback.player()?.pause()
    const { startMs, endMs } = playback.trim()
    setTrimPending(true)
    setTrimFailure(null)
    try {
      await trimClip(props.row.id, {
        startMs: Math.round(startMs),
        endMs: Math.round(endMs),
      })
      playback.setTrim({ startMs: 0, endMs: 0 })
      playback.setCurrentMs(0)
      return true
    } catch (cause) {
      setTrimFailure(() => cause)
      return false
    } finally {
      setTrimPending(false)
    }
  }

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
      return isImage() ? screenshot.changed() : canSaveTrim()
    },
    get mediaPending() {
      return isImage() ? screenshot.saving() : trimPending()
    },
    get mediaError() {
      if (isImage()) return screenshot.error()
      const cause = trimFailure()
      return cause ? errorMessage(cause, t("Couldn't trim the clip")) : null
    },
    onSaveMedia: () => (isImage() ? screenshot.save() : handleSaveTrim()),
    metadata,
  }

  return (
    <section class="flex w-full flex-col lg:h-full lg:min-h-0">
      <Show
        when={desktopLayout() || isImage()}
        fallback={
          <MobileClipEditor
            media={media}
            playback={playback}
            processing={props.processing}
            canTrim={canTrim()}
            initialTrim={initialTrim()}
            details={details}
          />
        }
      >
        <div class="grid w-full grid-cols-1 items-start gap-6 lg:h-full lg:min-h-0 lg:grid-cols-[minmax(0,1fr)_400px] lg:grid-rows-1 lg:items-stretch">
          <Show
            when={isImage()}
            fallback={
              <ClipEditorStage
                row={props.row}
                media={media}
                playback={playback}
                processing={props.processing}
                canManage={access.canEdit()}
                navigation={props.navigation}
              />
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
                    disabled={!access.isOwner() || props.processing}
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
