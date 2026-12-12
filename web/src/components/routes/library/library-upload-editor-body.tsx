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
  useTrimPlayback,
} from "@/components/clip-editor/use-trim-playback"
import { ClipMetadataEditor } from "@/components/clip/clip-metadata-editor"
import { DEFAULT_SCREENSHOT_EDIT } from "@/components/media/screenshot-edit"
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
import { VideoPlayer } from "@/components/video/video-player"
import { t } from "@/i18n"
import { CLIP_DESCRIPTION_MAX, formatTags } from "@/lib/clip-fields"
import { useMediaWaveform } from "@/lib/media-waveform"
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
  CopyIcon,
  Link2Icon,
  UploadIcon,
} from "@/ui/icons"

import { clipMetadataEditorFields } from "./library-editor-metadata"

type UploadEditorBodyProps = {
  uploadAction: WebUploadAction
  selected: SelectedFile
  previewUrl: string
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
  const waveform = useMediaWaveform(
    () => (isImage() ? null : props.selected.file),
    () => `upload:${props.previewUrl}`,
    () => props.selected.durationMs,
  )
  const aspectRatio = () =>
    mediaAspectRatio(props.selected.width, props.selected.height)
  const metadata = useClipMetadataDraft(() => ({
    title:
      props.selected.localDraft?.title ?? stripExtension(props.selected.name),
    description: props.selected.localDraft?.description ?? "",
    game: null,
    mentions: [],
    tags: props.selected.localDraft?.tags ?? [],
  }))
  const gameIdentification = useGameIdentification(
    () => props.selected,
    () =>
      // Opening a local capture must not send frames to the server.
      !props.selected.localDraft &&
      metadata.game() === null &&
      !props.uploadAction.publishing &&
      !props.uploadAction.awaitingLinkCopy,
  )
  const canPublish = () =>
    !props.uploadAction.publishing &&
    !props.uploadAction.awaitingLinkCopy &&
    !metadata.titleInvalid() &&
    !metadata.descriptionInvalid() &&
    (isImage() || playback.rangeMs() >= MIN_TRIM_MS)
  const feedbackState = () =>
    props.uploadAction.publishing
      ? "pending"
      : props.uploadAction.error
        ? "error"
        : "idle"

  const publish = (privacy: ClipPrivacy) => {
    if (!canPublish()) return
    const image = isImage()
    const trim = playback.trim()
    const metadataInput: WebUploadMetadata = {
      title: metadata.normalizedTitle(),
      description: metadata.normalizedDescription(),
      tags: formatTags(metadata.tags()),
      game: metadata.game(),
      privacy,
      mentions: metadata.mentions(),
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

                <TrimTransportControls playback={playback} />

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
            {...clipMetadataEditorFields(metadata)}
            disabled={
              props.uploadAction.publishing ||
              props.uploadAction.awaitingLinkCopy
            }
            titleInvalid={metadata.titleInvalid()}
            gameInvalid={false}
            gameIdentification={gameIdentification()}
          />
          <Show when={metadata.descriptionInvalid()}>
            <p class="text-destructive text-xs">
              {t("Description can be at most {max} characters", {
                max: CLIP_DESCRIPTION_MAX,
              })}
            </p>
          </Show>
          <Show when={props.uploadAction.error}>
            {(error) => (
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <span>{error()}</span>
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
              {props.uploadAction.awaitingLinkCopy ? t("Done") : t("Cancel")}
            </Button>
            <Show
              when={props.uploadAction.awaitingLinkCopy}
              fallback={
                <div class="flex items-center">
                  <FeedbackButton
                    type="button"
                    variant="primary"
                    disabled={!canPublish()}
                    state={feedbackState()}
                    pendingLabel={t("Uploading...")}
                    errorLabel={t("Try again")}
                    class="rounded-r-none"
                    onClick={() => publish("public")}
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
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              }
            >
              <FeedbackButton
                type="button"
                variant="primary"
                state={feedbackState()}
                pendingLabel={t("Copying…")}
                errorLabel={t("Try again")}
                onClick={() => {
                  void props.uploadAction.retryLinkCopy()
                }}
              >
                <CopyIcon />
                {t("Copy link")}
              </FeedbackButton>
            </Show>
          </div>
        </Card>
      </div>
    </section>
  )
}
