import { createUniqueId } from "solid-js"

import type { ClipMetadataDraft } from "@/components/clip-editor/use-clip-metadata-draft"
import type { GameIdentificationState } from "@/components/upload/use-game-identification"
import { t } from "@/i18n"
import { Input } from "@/ui/components/input"
import { Textarea } from "@/ui/components/textarea"

import { ClipGameField } from "./clip-game-field"
import { HashtagPicker, PeoplePicker } from "./clip-metadata-pickers"
import { ClipMetadataSection } from "./clip-metadata-section"

/** The fields of a clip, for new uploads and the library editor alike. */
export function ClipMetadataEditor(props: {
  draft: ClipMetadataDraft
  disabled: boolean
  /** Suggestions for a new upload, shown in the game field while it is empty. */
  gameIdentification?: GameIdentificationState
}) {
  const id = createUniqueId()
  const errors = () => props.draft.errors()
  return (
    <div class="flex min-w-0 flex-col gap-5">
      <ClipMetadataSection
        label={t("Title")}
        for={`${id}-title`}
        error={errors().title}
        errorId={`${id}-title-error`}
      >
        <Input
          id={`${id}-title`}
          value={props.draft.title()}
          onInput={(event) => props.draft.setTitle(event.currentTarget.value)}
          disabled={props.disabled}
          placeholder={t("Untitled")}
          aria-invalid={errors().title ? "true" : undefined}
          aria-describedby={errors().title ? `${id}-title-error` : undefined}
        />
      </ClipMetadataSection>

      <ClipMetadataSection
        label={t("Description")}
        for={`${id}-description`}
        error={errors().description}
        errorId={`${id}-description-error`}
      >
        <Textarea
          id={`${id}-description`}
          value={props.draft.description()}
          onInput={(event) =>
            props.draft.setDescription(event.currentTarget.value)
          }
          disabled={props.disabled}
          placeholder={t("Add a description…")}
          aria-invalid={errors().description ? "true" : undefined}
          aria-describedby={
            errors().description ? `${id}-description-error` : undefined
          }
          class="min-h-18 resize-none px-3 py-1.5 sm:text-sm"
        />
      </ClipMetadataSection>

      <ClipGameField
        value={props.draft.game()}
        onChange={props.draft.setGame}
        disabled={props.disabled}
        identification={props.gameIdentification}
      />

      <ClipMetadataSection label={t("People")} error={errors().mentions}>
        <PeoplePicker
          value={props.draft.mentions()}
          onChange={props.draft.setMentions}
          disabled={props.disabled}
        />
      </ClipMetadataSection>

      <ClipMetadataSection label={t("Hashtags")} error={errors().tags}>
        <HashtagPicker
          value={props.draft.tags()}
          onChange={props.draft.setTags}
          disabled={props.disabled}
        />
      </ClipMetadataSection>
    </div>
  )
}
