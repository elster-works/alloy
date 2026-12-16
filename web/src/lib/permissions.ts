import type { Permission } from "@/api/schema.gen"
import { message, t } from "@/i18n"

export type PermissionCategory = "clips" | "profile" | "admin"

export interface PermissionMeta {
  id: Permission
  category: PermissionCategory
  label: string
  description: string
}

/** Categories in display order. `admin` reaches beyond the user's own account. */
export const PERMISSION_CATEGORIES: readonly {
  id: PermissionCategory
  label: string
}[] = [
  { id: "clips", label: message("Clips") },
  { id: "profile", label: message("Profile") },
  { id: "admin", label: message("Administration") },
]

export const PERMISSION_META: readonly PermissionMeta[] = [
  {
    id: "clips:read",
    category: "clips",
    label: message("Read clips & library"),
    description: message(
      "Browse clips, search games, read your library, queue, storage, and download media.",
    ),
  },
  {
    id: "clips:upload_draft",
    category: "clips",
    label: message("Upload private drafts"),
    description: message(
      "Upload private draft clips, match games, check storage usage, and poll your own uploads.",
    ),
  },
  {
    id: "clips:upload",
    category: "clips",
    label: message("Upload & publish clips"),
    description: message(
      "Upload clips with any visibility (private, unlisted, or public).",
    ),
  },
  {
    id: "clips:write",
    category: "clips",
    label: message("Edit clips"),
    description: message(
      "Edit clip details, publish drafts, trim videos, change posters, and re-encode.",
    ),
  },
  {
    id: "clips:delete",
    category: "clips",
    label: message("Delete clips"),
    description: message("Permanently delete your clips."),
  },
  {
    id: "profile:write",
    category: "profile",
    label: message("Edit profile & preferences"),
    description: message(
      "Update your profile, avatar, banner, themes, and blocked users.",
    ),
  },
  {
    id: "clips:moderate",
    category: "admin",
    label: message("Moderate clips"),
    description: message(
      "View, edit, delete, re-encode, and re-announce any user's clips.",
    ),
  },
  {
    id: "games:manage",
    category: "admin",
    label: message("Manage games"),
    description: message(
      "Create, edit, and delete games and manage custom game artwork.",
    ),
  },
  {
    id: "users:manage",
    category: "admin",
    label: message("Manage users"),
    description: message(
      "Manage user accounts, quotas, bans, invites, and passkey links, and assign groups up to your own permissions.",
    ),
  },
  {
    id: "instance:manage",
    category: "admin",
    label: message("Manage instance"),
    description: message(
      "Configure server settings, webhooks, and permission groups. Changing single sign-on also needs Manage users.",
    ),
  },
] as const

export const ALL_PERMISSIONS: readonly Permission[] = PERMISSION_META.map(
  (p) => p.id,
)

const PERMISSION_SET = new Set<string>(ALL_PERMISSIONS)
const META_BY_ID = new Map<Permission, PermissionMeta>(
  PERMISSION_META.map((meta) => [meta.id, meta]),
)

export function isPermission(value: string): value is Permission {
  return PERMISSION_SET.has(value)
}

export function permissionMeta(perm: Permission): PermissionMeta {
  const meta = META_BY_ID.get(perm)
  if (!meta) throw new Error(`Unknown permission: ${perm}`)
  return meta
}

/** Whether `perm` reaches beyond the holder's own account. */
export function isAdminPermission(perm: Permission): boolean {
  return permissionMeta(perm).category === "admin"
}

export function permissionLabel(perm: Permission): string {
  return t(permissionMeta(perm).label)
}

export function permissionDescription(perm: Permission): string {
  return t(permissionMeta(perm).description)
}

export function hasPermissionInList(
  held: readonly Permission[] | undefined,
  perm: Permission,
): boolean {
  if (!held || held.length === 0) return false
  if (held.includes(perm)) return true
  if (perm === "clips:upload_draft" && held.includes("clips:upload")) {
    return true
  }
  return false
}

export function coversAllPermissions(
  held: readonly Permission[] | undefined,
  required: readonly Permission[],
): boolean {
  return required.every((perm) => hasPermissionInList(held, perm))
}

export function canonicalPermissions(
  values: readonly Permission[],
): Permission[] {
  const set = new Set(values)
  return ALL_PERMISSIONS.filter((p) => set.has(p))
}
