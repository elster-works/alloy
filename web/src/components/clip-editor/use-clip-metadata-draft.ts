import { createEffect, createMemo, createSignal, type Accessor } from "solid-js"

import type { UpdateClipRequest } from "@/api/schema.gen"
import { t } from "@/i18n"
import {
  CLIP_DESCRIPTION_MAX,
  CLIP_MENTIONS_MAX,
  CLIP_TITLE_MAX,
  type ClipMetadata,
} from "@/lib/clip-fields"
import { CLIP_TAGS_MAX } from "@/lib/contracts"
import { codePointLength } from "@/lib/text-length"

type FieldEdit<T> = {
  value: T
  /** Set once the edit is saved: the row's value from before that. */
  savedOver?: { value: T }
}

/** Follow the saved field until edited. A cleared game (null) is an edit. */
function draftField<T>(initial: Accessor<T>, same: (a: T, b: T) => boolean) {
  const [edit, setEdit] = createSignal<FieldEdit<T> | null>(null)
  const value = () => {
    const current = edit()
    return current ? current.value : initial()
  }

  // A saved edit stays on screen until the row it was saved to arrives. The
  // field follows the row from then on, so a later change made elsewhere
  // shows up instead of reading as an unsaved edit.
  createEffect(
    () => {
      const current = edit()
      return current?.savedOver && !same(current.savedOver.value, initial())
        ? current
        : null
    },
    (superseded) => {
      if (superseded)
        setEdit((current) => (current === superseded ? null : current))
    },
  )

  return {
    value,
    set: (next: T) => setEdit({ value: next }),
    /** Notes the edit about to be saved. Call the result once it is. */
    startSave: () => {
      const saving = edit()
      const savedOver = { value: initial() }
      return () =>
        setEdit((current) =>
          current && current === saving
            ? { value: current.value, savedOver }
            : current,
        )
    },
  }
}

/**
 * The metadata being edited. Keep one per clip: untouched fields follow the
 * latest row while edits survive a refresh. New uploads use the normalized
 * values directly.
 */
export function useClipMetadataDraft(initial: Accessor<ClipMetadata>) {
  const saved = createMemo(initial)
  const title = draftField(() => saved().title, Object.is)
  const description = draftField(() => saved().description, Object.is)
  const gameField = draftField(
    () => saved().game,
    (a, b) => a?.id === b?.id,
  )
  const mentions = draftField(
    () => saved().mentions,
    (a, b) => sameIdSet(a.map(byId), b.map(byId)),
  )
  const tags = draftField(() => saved().tags, sameIdSet)
  // The combobox needs a stable reference when a refetch returns the same game.
  const game = createMemo(gameField.value, {
    equals: (a, b) => a?.id === b?.id,
  })

  const normalized = createMemo(() => ({
    title: title.value().trim(),
    description: description.value().trim(),
    game: game(),
    mentions: mentions.value(),
    tags: tags.value(),
  }))

  // The pending PATCH also drives the unsaved-changes guard.
  const changes = createMemo(() => {
    const base = saved()
    const value = normalized()
    const patch: UpdateClipRequest = {}
    if (value.title !== base.title.trim()) patch.title = value.title
    if (value.description !== base.description.trim()) {
      patch.description = value.description
    }
    if (value.game?.id !== base.game?.id) patch.gameId = value.game?.id ?? null
    const ids = value.mentions.map(byId)
    if (!sameIdSet(ids, base.mentions.map(byId))) patch.mentionedUserIds = ids
    if (!sameIdSet(value.tags, base.tags)) patch.tags = value.tags
    return Object.keys(patch).length ? patch : null
  })

  const errors = createMemo(() => clipMetadataErrors(normalized()))

  return {
    title: title.value,
    setTitle: title.set,
    description: description.value,
    setDescription: description.set,
    game,
    setGame: gameField.set,
    mentions: mentions.value,
    setMentions: mentions.set,
    tags: tags.value,
    setTags: tags.set,
    normalized,
    /** Why a field can't be saved, seeded or typed. */
    errors,
    invalid: () => Object.values(errors()).some((error) => error !== null),
    changes,
    dirty: () => changes() !== null,
    /**
     * Notes the edits about to be saved. Call the result once the server has
     * them. Fields edited again in the meantime stay unsaved.
     */
    startSave: () => {
      const finish = [title, description, gameField, mentions, tags].map(
        (field) => field.startSave(),
      )
      return () => {
        for (const field of finish) field()
      }
    },
  }
}

export type ClipMetadataDraft = ReturnType<typeof useClipMetadataDraft>

/** The server's limits on each field, as text to show beside it. */
function clipMetadataErrors(value: ClipMetadata) {
  let title: string | null = null
  if (!value.title) title = t("Enter a title")
  else if (codePointLength(value.title) > CLIP_TITLE_MAX) {
    title = t("Title can be at most {max} characters", { max: CLIP_TITLE_MAX })
  }
  return {
    title,
    description:
      codePointLength(value.description) > CLIP_DESCRIPTION_MAX
        ? t("Description can be at most {max} characters", {
            max: CLIP_DESCRIPTION_MAX,
          })
        : null,
    mentions:
      value.mentions.length > CLIP_MENTIONS_MAX
        ? t("Tag at most {max} people", { max: CLIP_MENTIONS_MAX })
        : null,
    tags:
      value.tags.length > CLIP_TAGS_MAX
        ? t("Add at most {max} hashtags", { max: CLIP_TAGS_MAX })
        : null,
  }
}

const byId = (item: { id: string }) => item.id

function sameIdSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const set = new Set(a)
  for (const id of b) if (!set.has(id)) return false
  return true
}
