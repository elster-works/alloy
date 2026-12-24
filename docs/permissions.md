# Permissions, groups, and storage quotas

Funkbild uses permission groups to control what accounts can do and how much clip
storage they can hold. The same permission names scope device sessions (such as
`funkbild-sync`) and personal API tokens.

## Permissions

Every account's effective permissions are the union of its assigned permission
groups.

| Permission           | Grants                                                                                                                      |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `clips:read`         | View clips, media, downloads, own library, queue, storage usage, and browse gated instances                                 |
| `clips:upload_draft` | Upload private-only drafts (with deferred renditions), look up games, check and cancel own unfinished uploads               |
| `clips:upload`       | Upload clips with any privacy (`private`, `unlisted`, `public`); implies `clips:upload_draft`                               |
| `clips:write`        | Edit own clips (metadata, privacy/publish, trim, poster, screenshot edit, re-encode, queue dismissal)                       |
| `clips:delete`       | Delete own clips                                                                                                            |
| `profile:write`      | Edit own profile, avatar/banner, themes, and user blocks                                                                    |
| `clips:moderate`     | View, edit, delete, re-encode, and re-announce any user's clips                                                             |
| `games:manage`       | Manage the game catalog and custom game artwork                                                                             |
| `users:manage`       | List, update, suspend, and delete users; set quotas; assign groups within own permissions; create invites and passkey links |
| `instance:manage`    | Manage instance configuration, webhooks, and permission groups                                                              |

An account counts as an admin (for last-admin lockout protection and OIDC
first-run bootstrap) when it holds both `instance:manage` and `users:manage`.

## Built-in groups

Four groups ship out of the box and can be inspected or customized under
**Settings → Administration → Groups**:

| Slug        | Default for new users | Default quota | Permissions                                                                                                    |
| ----------- | --------------------- | ------------- | -------------------------------------------------------------------------------------------------------------- |
| `admin`     | No (system group)     | `unlimited`   | All permissions                                                                                                |
| `moderator` | No                    | `inherit`     | `clips:read`, `clips:upload`, `clips:write`, `clips:delete`, `profile:write`, `clips:moderate`, `games:manage` |
| `member`    | Yes                   | `inherit`     | `clips:read`, `clips:upload`, `clips:write`, `clips:delete`, `profile:write`                                   |
| `viewer`    | No                    | `inherit`     | `clips:read`, `profile:write`                                                                                  |

Admins can create custom groups (for example, a draft-only uploader group or a
higher-quota group), mark which group(s) apply to new users by default, and set
an optional **OIDC claim value** on each group for SSO mapping (see
[`oidc.md`](oidc.md#syncing-groups-usernames-and-quotas)).

## Device sessions and personal API tokens

Native clients (like `funkbild-sync`) sign in with a browser-approved device
session; scripts and integrations can use personal API tokens (`funkbild_pat_...`),
created under **Settings → Account → API tokens**.

- **Intersection rule:** A Bearer token's effective permissions are the
  intersection of the permissions granted to the token and the user's current
  group permissions. Removing a permission from a user's groups immediately caps
  all of their existing tokens.
- **Draft-only downgrade:** Because `clips:upload` implies `clips:upload_draft`,
  a token granted `clips:upload_draft` stays draft-only even when the user holds
  `clips:upload`, and a token granted `clips:upload` drops down to
  `clips:upload_draft` if the user is downgraded to draft-only uploads.
- **Browser-only security operations:** Managing passkeys, recovery keys, linked
  OIDC accounts, active sessions, API tokens, and self-disable/delete always
  requires a browser cookie session. Bearer tokens cannot call those endpoints.

## Storage quotas

Storage quotas can be configured at three levels:

1. **Per-user override** (under **Settings → Administration → Users**, or synced
   from OIDC when `FUNKBILD_OIDC_MANAGE_QUOTAS=true`).
2. **Permission groups** (under **Settings → Administration → Groups**).
3. **Instance default** (`FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES` or **Settings →
   Administration → Limits**; unset means unlimited).

Each user override and permission group uses one of three modes:

- `inherit`: fall through to the next level.
- `limit`: enforce an explicit byte cap.
- `unlimited`: grant unlimited storage.

### Resolution order

**Per-user override > most generous group > instance default.**

- If the user override is `limit` or `unlimited`, it wins regardless of group
  quotas.
- Otherwise, Funkbild checks all of the user's permission groups: `unlimited` beats
  any finite limit, and among finite limits the largest one wins.
- If every group is set to `inherit` (or the user has no groups), Funkbild falls
  back to the instance default.

### When a quota change applies

Funkbild resolves the quota each time it checks one and stores no copy with the
account. A change to the instance default therefore applies at once to every
account that inherits it, existing accounts included. The same holds for a group
quota and its members.

The check runs when an upload starts and again when it is finalized. An upload
in progress fails if the quota was lowered meanwhile and it no longer fits.
Lowering a quota never deletes clips: an account over its quota keeps them, but
cannot upload until it is below the quota again.

### What counts toward quota

Only the **source file size** (`source_size_bytes`) of a user's clips and
screenshots counts against their quota. Transcoded renditions, trimmed cuts,
thumbnails, posters, avatars, and banners do not count.

A failed clip counts while Funkbild keeps its source file or its staged upload
for a re-encode. Deleting the failed clip frees that space. A clip whose upload
never finished keeps neither and does not count.

Editing a screenshot replaces its source file. The edit is refused when the new
file is larger and the difference does not fit the quota.
