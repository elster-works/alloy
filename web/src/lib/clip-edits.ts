import type { Clip } from "@/api/schema.gen"

import { createChannel } from "./channel"
import { createEditHistory } from "./edit-history"
import type { ListEdit } from "./infinite-list"

/**
 * In-place edits for every clip list (feeds, tags, profiles, the library).
 * Emit after a write:
 *
 *   clipListEdits.emit({ id, patch: { title } })
 *   clipListEdits.emit({ id, remove: true })
 */
export const clipListEdits = createChannel<ListEdit<Clip>>()

/** Every query for a page of clips reads it through `clipEdits.read`. */
export const clipEdits = createEditHistory<Clip>()
clipListEdits.subscribe(clipEdits.record)
