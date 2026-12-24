# First-run setup and configuration

Once Funkbild is running, open it in a browser to create the first admin account.

## Creating the first admin

- **With OIDC (`FUNKBILD_OIDC_*`).** Setup skips the setup token and uses your
  identity provider alone. The first user whose `funkbild_groups` claim
  (`FUNKBILD_OIDC_GROUPS_CLAIM`) contains `admin` becomes admin. Everyone else
  is turned away until setup finishes. In Pocket ID, assign a group such as
  `funkbild-admins` a custom claim `funkbild_groups` with the value `admin`.
  Claim values match permission group slugs. Enable
  `FUNKBILD_OIDC_MANAGE_GROUPS` to apply them on every sign-in.
- **Without OIDC.** Enter the setup token logged at startup, or set a fixed one
  with `FUNKBILD_SETUP_TOKEN`, and create the admin account with a username and
  passkey.

## Adding users

Additional users can get accounts in three ways:

- Open passkey sign-up via `FUNKBILD_OPEN_REGISTRATIONS`.
- One-time invite links created under **Settings → Administration → Users**.
- First-time OIDC sign-in via `FUNKBILD_OIDC_ALLOW_SIGN_UP`.

## Passkey recovery

Passkey accounts receive a one-time recovery key at creation. Users can enter it
under "Lost your passkey?" on the sign-in page to register a new passkey and
rotate the key. If a user loses the recovery key, an admin can generate a
passkey link from that user's menu.

## Live configuration

Sign-in, OIDC, branding, upload limits, transcoding, and game suggestions are
configured through `FUNKBILD_*` environment variables, or under
`services.funkbild-server.environment` on NixOS. Each variable sets a default.
Admins can override those defaults live under **Settings → Administration** and
reset any setting back to its environment default at any time.

For OIDC, register `<public URL>/api/v1/auth/oauth/callback/oidc` as the
redirect URI and keep `FUNKBILD_OIDC_CLIENT_SECRET` in your environment file
rather than the database. See [`oidc.md`](oidc.md) for provider examples.

See [`.env.example`](../.env.example) for common options and
[`environment.md`](environment.md) for every variable.
