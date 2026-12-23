import type { Clip } from "@/api/schema.gen"

import { createChannel } from "./channel"
import type { ListEdit } from "./infinite-list"

/**
 * In-place edits for every mounted clip list (feeds, tags, profiles, the
 * library). Emit after a write:
 *
 *   clipListEdits.emit({ id, patch: { title } })
 *   clipListEdits.emit({ id, remove: true })
 */
export const clipListEdits = createChannel<ListEdit<Clip>>()
