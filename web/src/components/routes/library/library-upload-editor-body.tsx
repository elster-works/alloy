import { createSignal, Show } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import {
  MediaStage,
  mediaAspectRatio,
} from "@/components/clip-editor/media-stage"
import { TrimTransportControls } from "@/components/clip-editor/transport-controls"
import { TrimBar } from "@/components/clip-editor/trim-bar"
import { useClipMetadataDraft } from "@/components/clip-editor/use-clip-metadata-draft"
import {
  MIN_TRIM_MS,
  type TrimRange,
  useTrimPlayback,
} from "@/components/clip-editor/use-trim-playback"
import { ClipMetadataEditor } from "@/components/clip/clip-metadata-editor"
import {
  DEFAULT_SCREENSHOT_EDIT,
  type ScreenshotEdit,
} from "@/components/media/screenshot-edit"
import { ScreenshotEditor } from "@/components/media/screenshot-editor"
import {
  type SelectedFile,
  stripExtension,
} from "@/components/upload/new-clip-helpers"
import { useGameIdentification } from "@/components/upload/use-game-identification"
import type {
  WebUploadAction,
  WebUploadMetadata,
} from "@/components/upload/web-upload-action"
import {
  useExternalVideoVolume,
  VideoPlayer,
} from "@/components/video/video-player"
import { t } from "@/i18n"
import { ownClipCapabilities } from "@/lib/clip-capabilities"
import { CLIP_TITLE_MAX, type ClipMetadata } from "@/lib/clip-fields"
import { useMediaWaveform } from "@/lib/media-waveform"
import { truncateCodePoints } from "@/lib/text-length"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { Card } from "@/ui/components/card"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { FeedbackButton } from "@/ui/components/feedback-button"
import {
  ChevronUpIcon,
  CircleAlertIcon,
  Link2Icon,
  LockIcon,
  UploadIcon,
} from "@/ui/icons"

import { EditorVolumeControl } from "./library-clip-editor-media"

type UploadEditorBodyProps = {
  uploadAction: WebUploadAction
  selected: SelectedFile
  previewUrl: string
}

type UploadAttempt = {
  privacy: ClipPrivacy
  metadata: ClipMetadata
  edit: ScreenshotEdit
  trim: TrimRange
}

/**
 * The editor for a file picked to upload. Its state is seeded from
 * `selected` once; mount it again (keyed by the file) for another pick.
 */
export function UploadEditorBody(props: UploadEditorBodyProps) {
  const isImage = () => props.selected.contentType.startsWith("image/")
  const [screenshotEdit, setScreenshotEdit] = createSignal(
    DEFAULT_SCREENSHOT_EDIT,
  )
  const playback = useTrimPlayback({
    initialDurationMs: () => props.selected.durationMs,
  })
  const playerVolume = useExternalVideoVolume(playback.player)
  const waveform = useMediaWaveform(
    () => (isImage() ? null : props.selected.file),
    () => `upload:${props.previewUrl}`,
    () => props.selected.durationMs,
  )
  const aspectRatio = () =>
    mediaAspectRatio(props.selected.width, props.selected.height)
  const metadata = useClipMetadataDraft(() => ({
    title: truncateCodePoints(
      stripExtension(props.selected.name).trim(),
      CLIP_TITLE_MAX,
    ),
    description: "",
    game: null,
    mentions: [],
    tags: [],
  }))
  const gameIdentification = useGameIdentification(
    () => props.selected,
    () => metadata.game() === null && !props.uploadAction.publishing,
  )
  const canPublish = () =>
    !props.uploadAction.publishing &&
    !metadata.invalid() &&
    (isImage() || playback.rangeMs() >= MIN_TRIM_MS)
  // What the last publish sent. Its failure stands until one of these
  // changes, so "Try again" repeats the same upload with the same privacy.
  const [attempt, setAttempt] = createSignal<UploadAttempt | null>(null)
  const failedPrivacy = () => {
    const last = attempt()
    return props.uploadAction.error &&
      last?.metadata === metadata.normalized() &&
      last.edit === screenshotEdit() &&
      last.trim === playback.trim()
      ? last.privacy
      : null
  }
  const error = () => (failedPrivacy() ? props.uploadAction.error : null)
  const feedbackState = () =>
    props.uploadAction.publishing ? "pending" : error() ? "error" : "idle"

  const publish = (privacy: ClipPrivacy) => {
    if (!canPublish()) return
    const image = isImage()
    const trim = playback.trim()
    setAttempt({
      privacy,
      metadata: metadata.normalized(),
      edit: screenshotEdit(),
      trim,
    })
    const metadataInput: WebUploadMetadata = {
      ...metadata.normalized(),
      privacy,
      trim: { startMs: trim.startMs, endMs: trim.endMs },
      trimmed: !image && playback.trimmed(),
      screenshotEdit: image ? screenshotEdit() : undefined,
    }
    void props.uploadAction.publish(metadataInput)
  }

  return (
    <section class="flex w-full flex-col lg:h-full lg:min-h-0">
      <div class="grid w-full grid-cols-1 items-start gap-6 lg:h-full lg:min-h-0 lg:grid-cols-[minmax(0,1fr)_400px] lg:grid-rows-1 lg:items-stretch">
        <section class="relative flex min-w-0 flex-col gap-3 lg:min-h-0">
          <Show
            when={isImage()}
            fallback={
              <>
                <MediaStage aspectRatio={aspectRatio()}>
                  <VideoPlayer
                    src={props.previewUrl}
                    sourceIdentity={props.previewUrl}
                    fallbackSeed={props.selected.name}
                    aspectRatio={aspectRatio()}
                    maxDisplayHeight="100%"
                    controls={false}
                    onVideoClick={() => playback.togglePlayback()}
                    playerRef={playback.playerRef}
                    onTimeUpdate={playback.handleTimeUpdate}
                    onPlayingChange={playback.setPlaying}
                    onEnded={playback.handleEnded}
                  />
                </MediaStage>

                <TrimTransportControls
                  playback={playback}
                  trailing={<EditorVolumeControl playerVolume={playerVolume} />}
                />

                <TrimBar waveform={waveform()} playback={playback} />
              </>
            }
          >
            <ScreenshotEditor
              file={props.selected.file}
              value={screenshotEdit()}
              onChange={setScreenshotEdit}
              disabled={props.uploadAction.publishing}
            />
          </Show>
        </section>

        <Card
          role="complementary"
          class="min-w-0 gap-5 self-stretch overflow-visible p-4 lg:min-h-0 lg:overflow-y-auto"
        >
          <ClipMetadataEditor
            draft={metadata}
            disabled={props.uploadAction.publishing}
            gameIdentification={gameIdentification()}
          />
          <Show when={error()}>
            {(message) => (
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <span>{message()}</span>
              </Callout>
            )}
          </Show>

          <div class="border-border mt-auto flex items-center justify-between gap-2 border-t pt-4">
            <Button
              type="button"
              variant="ghost"
              disabled={props.uploadAction.publishing}
              onClick={() => props.uploadAction.discard()}
            >
              {t("Cancel")}
            </Button>
            <Show
              when={ownClipCapabilities().publish}
              fallback={
                <FeedbackButton
                  type="button"
                  variant="primary"
                  disabled={!canPublish()}
                  state={feedbackState()}
                  pendingLabel={t("Uploading...")}
                  errorLabel={t("Try again")}
                  onClick={() => publish("private")}
                >
                  <LockIcon />
                  {t("Save as draft")}
                </FeedbackButton>
              }
            >
              <div class="flex items-center">
                <FeedbackButton
                  type="button"
                  variant="primary"
                  disabled={!canPublish()}
                  state={feedbackState()}
                  pendingLabel={t("Uploading...")}
                  errorLabel={t("Try again")}
                  class="rounded-r-none"
                  onClick={() => publish(failedPrivacy() ?? "public")}
                >
                  <UploadIcon />
                  {t("Post")}
                </FeedbackButton>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={(triggerProps) => (
                      <Button
                        {...triggerProps}
                        type="button"
                        variant="primary"
                        size="icon"
                        disabled={!canPublish()}
                        aria-label={t("More post options")}
                        class="border-l-accent-hover size-9 rounded-l-none sm:size-8"
                      />
                    )}
                  >
                    <ChevronUpIcon />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" side="top" class="w-52">
                    <DropdownMenuItem onSelect={() => publish("unlisted")}>
                      <Link2Icon class="size-4" />
                      {t("Create Link")}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => publish("private")}>
                      <LockIcon class="size-4" />
                      {t("Save as draft")}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            </Show>
          </div>
        </Card>
      </div>
    </section>
  )
}
