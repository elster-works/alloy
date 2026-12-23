import { Dynamic } from "@solidjs/web"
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
import { ClipMetadataSection } from "@/components/clip/clip-metadata-section"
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
import {
  CLIP_TITLE_MAX,
  type ClipMetadata,
  PRIVACY_BY_VALUE,
} from "@/lib/clip-fields"
import { useMediaWaveform } from "@/lib/media-waveform"
import { truncateCodePoints } from "@/lib/text-length"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { Card } from "@/ui/components/card"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SegmentedControl } from "@/ui/components/segmented-control"
import { CircleAlertIcon, Link2Icon, LockIcon, UploadIcon } from "@/ui/icons"

import { EditorVolumeControl } from "./library-clip-editor-media"

type UploadEditorBodyProps = {
  uploadAction: WebUploadAction
  selected: SelectedFile
  previewUrl: string
}

/** What the publish button says and shows for a visibility. */
function publishActionFor(privacy: ClipPrivacy) {
  switch (privacy) {
    case "public":
      return { label: t("Post"), icon: UploadIcon }
    case "unlisted":
      return { label: t("Create Link"), icon: Link2Icon }
    case "private":
      return { label: t("Save as draft"), icon: LockIcon }
  }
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
  const [chosenPrivacy, setChosenPrivacy] = createSignal<ClipPrivacy>("public")
  // An account that may only upload drafts has nothing to choose.
  const privacy = (): ClipPrivacy =>
    ownClipCapabilities().publish ? chosenPrivacy() : "private"
  const publishAction = () => publishActionFor(privacy())
  // What the last publish sent. Its failure stands until one of these
  // changes, so "Try again" repeats the same upload.
  const [attempt, setAttempt] = createSignal<UploadAttempt | null>(null)
  const error = () => {
    const last = attempt()
    return last?.privacy === privacy() &&
      last.metadata === metadata.normalized() &&
      last.edit === screenshotEdit() &&
      last.trim === playback.trim()
      ? props.uploadAction.error
      : null
  }
  const feedbackState = () =>
    props.uploadAction.publishing ? "pending" : error() ? "error" : "idle"

  const publish = () => {
    if (!canPublish()) return
    const image = isImage()
    const trim = playback.trim()
    setAttempt({
      privacy: privacy(),
      metadata: metadata.normalized(),
      edit: screenshotEdit(),
      trim,
    })
    const metadataInput: WebUploadMetadata = {
      ...metadata.normalized(),
      privacy: privacy(),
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
                <MediaStage class="lg:bg-black" aspectRatio={aspectRatio()}>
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

                <TrimBar
                  src={props.previewUrl}
                  sourceKey={`upload:${props.previewUrl}`}
                  waveform={waveform()}
                  playback={playback}
                />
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
          class="min-w-0 self-stretch overflow-visible lg:min-h-0 lg:overflow-hidden"
        >
          <div class="flex min-h-0 flex-1 flex-col gap-5 p-4 lg:overflow-y-auto">
            <ClipMetadataEditor
              draft={metadata}
              disabled={props.uploadAction.publishing}
              gameIdentification={gameIdentification()}
            />
            <Show when={ownClipCapabilities().publish}>
              <ClipMetadataSection label={t("Visibility")}>
                <SegmentedControl
                  label={t("Visibility")}
                  options={Object.values(PRIVACY_BY_VALUE)}
                  value={chosenPrivacy()}
                  onChange={setChosenPrivacy}
                  disabled={props.uploadAction.publishing}
                />
              </ClipMetadataSection>
            </Show>
          </div>

          <div class="border-border flex flex-col gap-4 border-t p-4">
            <Show when={error()}>
              {(message) => (
                <Callout tone="destructive" class="text-xs">
                  <CircleAlertIcon />
                  <span>{message()}</span>
                </Callout>
              )}
            </Show>
            <div class="flex items-center justify-between gap-2">
              <Button
                type="button"
                variant="ghost"
                disabled={props.uploadAction.publishing}
                onClick={() => props.uploadAction.discard()}
              >
                {t("Cancel")}
              </Button>
              <FeedbackButton
                type="button"
                variant="primary"
                disabled={!canPublish()}
                state={feedbackState()}
                pendingLabel={t("Uploading...")}
                errorLabel={t("Try again")}
                onClick={publish}
              >
                <Dynamic component={publishAction().icon} />
                {publishAction().label}
              </FeedbackButton>
            </div>
          </div>
        </Card>
      </div>
    </section>
  )
}
