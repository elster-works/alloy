import { Dynamic } from "@solidjs/web"
import { createSignal, Show, type Accessor } from "solid-js"

import type { ClipPrivacy } from "@/api/schema.gen"
import {
  type ClipMetadataDraft,
  useClipMetadataDraft,
} from "@/components/clip-editor/use-clip-metadata-draft"
import { ClipMetadataEditor } from "@/components/clip/clip-metadata-editor"
import { t } from "@/i18n"
import { absoluteClipHref } from "@/lib/app-paths"
import { type ClipRow, updateClip } from "@/lib/clip-queries"
import { copyTextToClipboard } from "@/lib/clipboard"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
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
  EyeOffIcon,
  GlobeIcon,
  Link2Icon,
  Link2OffIcon,
  SaveIcon,
} from "@/ui/icons"
import { isPlainPrimaryClick } from "@/ui/lib/link-click"

import {
  profileVisibilityIntent,
  type VisibilityIntent,
  visibilityFeedbackIntent,
} from "./library-clip-visibility"
import type { LibraryNavigation } from "./library-entry-navigation"
import { ClipFileLocation } from "./library-file-location"

type VisibilityAction = {
  label: string
  pendingLabel: string
  privacy: ClipPrivacy
  copyLink: boolean
  icon: typeof GlobeIcon
  success: string
  copyFailure?: string
}

const VISIBILITY_ACTIONS = {
  post: {
    label: t("Post"),
    pendingLabel: t("Posting..."),
    privacy: "public",
    copyLink: true,
    icon: GlobeIcon,
    success: t("Clip posted"),
    copyFailure: t("Posted, but couldn't copy the link"),
  },
  unpost: {
    label: t("Unpost"),
    pendingLabel: t("Unposting..."),
    privacy: "unlisted",
    copyLink: false,
    icon: EyeOffIcon,
    success: t("Clip unposted"),
  },
  "create-link": {
    label: t("Create Link"),
    pendingLabel: t("Creating link..."),
    privacy: "unlisted",
    copyLink: true,
    icon: Link2Icon,
    success: t("Link created"),
    copyFailure: t("Link created, but couldn't copy it"),
  },
  "disable-link": {
    label: t("Disable Link"),
    pendingLabel: t("Disabling link..."),
    privacy: "private",
    copyLink: false,
    icon: Link2OffIcon,
    success: t("Clip link disabled"),
  },
} as const satisfies Record<VisibilityIntent, VisibilityAction>

/** One draft and the same actions for desktop and touch layouts. */
export interface ClipDetailsProps {
  row: ClipRow
  navigation: LibraryNavigation
  /** The viewer may edit the clip: metadata, visibility, poster, trim. */
  canManage: boolean
  canDelete: boolean
  onRequestDelete: () => void
  deleting: boolean
  /** True while the stage holds an unsaved image or trim edit. */
  canSaveMedia: boolean
  /** True while the media edit is being saved. */
  mediaPending: boolean
  mediaError: string | null
  /** The touch trimmer stays open until the edit is saved. */
  onSaveMedia: () => Promise<boolean>
  /**
   * The metadata draft, owned by the editor so its edits outlive this sheet
   * (the touch layout swaps it out for the trimmer) and count as unsaved.
   */
  metadata: ClipMetadataDraft
}

/** The metadata draft for an uploaded clip, measured against the row. */
export function useClipRowMetadataDraft(
  row: Accessor<ClipRow>,
): ClipMetadataDraft {
  return useClipMetadataDraft(() => ({
    title: row().title,
    description: row().description ?? "",
    game: row().gameRef,
    mentions: row().mentions ?? [],
    tags: row().tags,
  }))
}

/** Metadata sheet: the dialog editor's fields and dirty tracking, inline. */
export function ClipEditorDetails(props: ClipDetailsProps) {
  const saveFeedback = useActionFeedback()
  const visibilityFeedback = useActionFeedback()
  const [activeVisibilityIntent, setActiveVisibilityIntent] =
    createSignal<VisibilityIntent | null>(null)
  const saving = () => saveFeedback.feedback().state === "pending"
  const visibilityPending = () =>
    visibilityFeedback.feedback().state === "pending"

  const copyClipLink = (clip: ClipRow) =>
    copyTextToClipboard(
      absoluteClipHref(
        clip.gameRef?.slug ?? null,
        clip.id,
        window.location.origin,
      ),
      {
        action: "copy clip link",
      },
    )

  // Visibility changes save immediately from the action controls — they're
  // publish/link actions, not draft fields like the rest of the form.
  const updateVisibility = (intent: VisibilityIntent) => {
    const action = VISIBILITY_ACTIONS[intent]
    if (visibilityPending() || action.privacy === props.row.privacy) return
    const clipId = props.row.id
    setActiveVisibilityIntent(intent)
    void visibilityFeedback.run(async () => {
      const updated = await updateClip(clipId, { privacy: action.privacy })
      if (action.copyLink && !(await copyClipLink(updated))) {
        throw new Error(
          ("copyFailure" in action ? action.copyFailure : undefined) ??
            t("Visibility updated, but couldn't copy the link"),
        )
      }
    }, t("Couldn't update visibility"))
  }

  // Save commits everything outstanding at once: the field edits and any
  // pending media edit from the stage. The two server calls are independent.
  const handleSave = () => {
    const draft = props.metadata
    if (saving() || props.mediaPending || draft.titleInvalid()) return
    if (props.canSaveMedia) void props.onSaveMedia()
    const input = draft.changes()
    if (!input) return
    const clipId = props.row.id
    void saveFeedback.run(async () => {
      await updateClip(clipId, input)
    }, t("Couldn't save changes"))
  }

  const profileIntent = () => profileVisibilityIntent(props.row.privacy)
  const linkIntent = (): VisibilityIntent =>
    props.row.privacy === "private" ? "create-link" : "disable-link"
  const profileVisibilityAction = () => VISIBILITY_ACTIONS[profileIntent()]
  const linkVisibilityAction = () => VISIBILITY_ACTIONS[linkIntent()]
  const feedbackVisibilityAction = () =>
    VISIBILITY_ACTIONS[
      visibilityFeedbackIntent(
        props.row.privacy,
        activeVisibilityIntent(),
        visibilityFeedback.feedback().state !== "idle",
      )
    ]

  const primaryPublishes = () => !props.metadata.dirty() && !props.canSaveMedia
  const primaryDisabled = () =>
    primaryPublishes()
      ? visibilityPending() || props.deleting
      : props.metadata.titleInvalid() || saving() || props.mediaPending
  const primaryLabel = () =>
    primaryPublishes()
      ? visibilityPending()
        ? feedbackVisibilityAction().pendingLabel
        : profileVisibilityAction().label
      : saving() || props.mediaPending
        ? t("Saving…")
        : t("Save")
  const primaryIcon = () =>
    primaryPublishes() ? profileVisibilityAction().icon : SaveIcon
  const primaryFeedback = () =>
    primaryPublishes() ? visibilityFeedback.feedback() : saveFeedback.feedback()
  const actionError = () =>
    saveFeedback.feedback().message ??
    visibilityFeedback.feedback().message ??
    props.mediaError
  const actionsDisabled = () =>
    props.deleting || saving() || visibilityPending()

  return (
    <div class="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-4">
      <ClipMetadataEditor
        draft={props.metadata}
        disabled={saving() || !props.canManage}
      />

      <Show when={actionError()}>
        {(error) => (
          <Callout tone="destructive" class="text-xs">
            <CircleAlertIcon />
            <span>{error()}</span>
          </Callout>
        )}
      </Show>

      <ClipFileLocation
        row={props.row}
        onDelete={props.canDelete ? props.onRequestDelete : undefined}
        deleting={props.deleting}
        disabled={actionsDisabled()}
      />

      <Show when={props.canManage}>
        <div class="border-border mt-auto flex items-center justify-between gap-2 border-t pt-4">
          <Button
            type="button"
            variant="ghost"
            disabled={actionsDisabled()}
            class={visibilityPending() ? "disabled:opacity-100" : undefined}
            render={(buttonProps) => (
              <a
                {...buttonProps}
                href={props.navigation.gridHref()}
                onClick={(event) => {
                  if (!isPlainPrimaryClick(event)) return
                  event.preventDefault()
                  props.navigation.cancel()
                }}
              />
            )}
          >
            {t("Cancel")}
          </Button>
          <div class="flex items-center">
            <FeedbackButton
              type="button"
              variant="primary"
              disabled={primaryDisabled()}
              state={primaryFeedback().state}
              pendingLabel={primaryLabel()}
              successLabel={
                primaryPublishes()
                  ? feedbackVisibilityAction().success
                  : t("Saved")
              }
              errorLabel={t("Try again")}
              class="rounded-r-none"
              onClick={() => {
                if (primaryPublishes()) updateVisibility(profileIntent())
                else handleSave()
              }}
            >
              <Dynamic component={primaryIcon()} />
              {primaryLabel()}
            </FeedbackButton>
            <DropdownMenu>
              <DropdownMenuTrigger
                render={(triggerProps) => (
                  <Button
                    {...triggerProps}
                    type="button"
                    variant="primary"
                    size="icon"
                    disabled={saving() || props.deleting || visibilityPending()}
                    aria-label={t("More clip options")}
                    class="border-l-accent-hover size-9 rounded-l-none sm:size-8"
                  />
                )}
              >
                <ChevronUpIcon />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" side="top" class="w-52">
                <Show when={!primaryPublishes()}>
                  <DropdownMenuItem
                    disabled={visibilityPending()}
                    onSelect={() => updateVisibility(profileIntent())}
                  >
                    <Dynamic
                      component={profileVisibilityAction().icon}
                      class="size-4"
                    />
                    {profileVisibilityAction().label}
                  </DropdownMenuItem>
                </Show>
                <DropdownMenuItem
                  disabled={visibilityPending()}
                  onSelect={() => updateVisibility(linkIntent())}
                >
                  <Dynamic
                    component={linkVisibilityAction().icon}
                    class="size-4"
                  />
                  {linkVisibilityAction().label}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </Show>
    </div>
  )
}
