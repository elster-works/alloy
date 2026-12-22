import type { Permission } from "@/api/schema.gen"

import { hasPermissionInList } from "./permissions"
import { currentSession } from "./session"

/**
 * What an account may do with its own clips. The upload picker, the upload
 * editor and the queue all ask this one map, so none of them offers an action
 * the server refuses. The server checks every action again.
 */
export interface ClipCapabilities {
  /** Open clips that nobody else can see. */
  read: boolean
  /** Upload at all. Without `publish`, only as a private draft. */
  upload: boolean
  /** Upload as public or unlisted. */
  publish: boolean
  /** Process a clip again. */
  edit: boolean
  /** Take a finished clip out of the queue. */
  dismiss: boolean
  /** Delete a saved clip. */
  delete: boolean
}

export function clipCapabilities(
  permissions: readonly Permission[] | undefined,
): ClipCapabilities {
  const has = (permission: Permission) =>
    hasPermissionInList(permissions, permission)
  const moderate = has("clips:moderate")
  return {
    read: moderate || has("clips:read"),
    upload: has("clips:upload_draft"),
    publish: has("clips:upload"),
    edit: moderate || has("clips:write"),
    // The queue belongs to its owner, so moderation doesn't cover it.
    dismiss: has("clips:write"),
    delete: moderate || has("clips:delete"),
  }
}

/** The signed-in account's capabilities. Reactive inside JSX and memos. */
export function ownClipCapabilities(): ClipCapabilities {
  return clipCapabilities(currentSession()?.user.permissions)
}
