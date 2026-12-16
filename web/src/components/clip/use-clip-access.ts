import type { Accessor } from "solid-js"

import { hasPermission } from "@/lib/auth-access"
import { currentSession } from "@/lib/session"

/**
 * What the session may do with a clip: moderators manage any clip, owners
 * their own as far as their permissions go. The server re-checks every action.
 */
export function useClipAccess(authorId: Accessor<string>) {
  const moderator = () => hasPermission("clips:moderate")
  const isOwner = () => currentSession()?.user.id === authorId()
  const canEdit = () =>
    moderator() || (isOwner() && hasPermission("clips:write"))
  const canDelete = () =>
    moderator() || (isOwner() && hasPermission("clips:delete"))
  return {
    isAdmin: moderator,
    isOwner,
    canEdit,
    canDelete,
    /** Whether any manage action applies, so the manage menu has content. */
    canManage: () => canEdit() || canDelete(),
  }
}
