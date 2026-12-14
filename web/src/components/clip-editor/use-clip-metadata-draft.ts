import { createMemo, createSignal, type Accessor } from "solid-js"

import type { UpdateClipRequest } from "@/api/schema.gen"
import { CLIP_DESCRIPTION_MAX, type ClipMetadata } from "@/lib/clip-fields"

/** Follow the saved field until edited. A cleared game (null) is an edit. */
function draftField<T>(initial: Accessor<T>) {
  const [edit, setEdit] = createSignal<{ value: T } | null>(null)
  const value = () => {
    const current = edit()
    return current ? current.value : initial()
  }
  return [value, (next: T) => setEdit({ value: next })] as const
}

/**
 * Editors remount per clip. Untouched fields keep following the latest row
 * while edits survive a refresh. New uploads use the normalized values directly.
 */
export function useClipMetadataDraft(initial: Accessor<ClipMetadata>) {
  const saved = createMemo(initial)
  const [title, setTitle] = draftField(() => saved().title)
  const [description, setDescription] = draftField(() => saved().description)
  const [gameValue, setGame] = draftField(() => saved().game)
  const [mentions, setMentions] = draftField(() => saved().mentions)
  const [tags, setTags] = draftField(() => saved().tags)
  // The combobox needs a stable reference when a refetch returns the same game.
  const game = createMemo(gameValue, { equals: (a, b) => a?.id === b?.id })

  const normalized = createMemo(() => ({
    title: title().trim(),
    description: description().trim(),
    game: game(),
    mentions: mentions(),
    tags: tags(),
  }))

  // The pending PATCH also drives the unsaved-changes guard. An empty title
  // is invalid and cannot be saved on its own.
  const changes = createMemo(() => {
    const base = saved()
    const value = normalized()
    const patch: UpdateClipRequest = {}
    if (value.title && value.title !== base.title.trim()) {
      patch.title = value.title
    }
    if (value.description !== base.description.trim()) {
      patch.description = value.description
    }
    if (value.game?.id !== base.game?.id) patch.gameId = value.game?.id ?? null
    const ids = value.mentions.map((user) => user.id)
    const savedIds = base.mentions.map((user) => user.id)
    if (!sameIdSet(ids, savedIds)) patch.mentionedUserIds = ids
    if (!sameIdSet(value.tags, base.tags)) patch.tags = value.tags
    return Object.keys(patch).length ? patch : null
  })

  return {
    title,
    setTitle,
    description,
    setDescription,
    game,
    setGame,
    mentions,
    setMentions,
    tags,
    setTags,
    normalized,
    titleInvalid: () => !normalized().title,
    descriptionInvalid: () =>
      normalized().description.length > CLIP_DESCRIPTION_MAX,
    changes,
    dirty: () => changes() !== null,
  }
}

export type ClipMetadataDraft = ReturnType<typeof useClipMetadataDraft>

function sameIdSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const set = new Set(a)
  for (const id of b) if (!set.has(id)) return false
  return true
}
