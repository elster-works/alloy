export type ProfileIdentity = {
  username: string
  displayName: string
}

export function normalizeProfileIdentity(
  value: ProfileIdentity,
): ProfileIdentity {
  return {
    username: value.username.trim(),
    displayName: value.displayName.trim(),
  }
}

export function profileIdentityPatch(
  current: ProfileIdentity,
  initial: ProfileIdentity,
): Partial<ProfileIdentity> {
  const next = normalizeProfileIdentity(current)
  const previous = normalizeProfileIdentity(initial)
  const patch: Partial<ProfileIdentity> = {}
  // An empty display name clears it. Only omit unchanged fields.
  for (const key of ["username", "displayName"] as const) {
    if (next[key] !== previous[key]) patch[key] = next[key]
  }
  return patch
}
