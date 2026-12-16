import type { Accessor } from "solid-js"

import { hasPermission } from "@/lib/auth-access"
import { currentSession } from "@/lib/session"

/**
 * What the session may do with a clip: moderators manage any clip, owners
 * their own as far as their permissions go. The server re-checks every action.
 */
export function useClipAccess(authorId: Accessor<string>) {
  return clipAccess(() => currentSession()?.user.id === authorId())
}

/** Library and storage operations only target the signed-in user's clips. */
export function useOwnClipAccess() {
  return clipAccess(() => true)
}

function clipAccess(isOwner: Accessor<boolean>) {
  const moderator = () => hasPermission("clips:moderate")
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
