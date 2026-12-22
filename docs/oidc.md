# OpenID Connect (OIDC)

Funkbild supports OpenID Connect for sign-in, first-run admin bootstrap, group
synchronization, and storage quota claims. All `FUNKBILD_OIDC_*` variables are
listed in [`environment.md`](environment.md#openid-connect); keep
`FUNKBILD_OIDC_CLIENT_SECRET` in your environment file rather than the database.

## Provider settings

Register one confidential OIDC client with your identity provider:

- **Redirect URI:** `<PUBLIC_SERVER_URL>/api/v1/auth/oauth/callback/oidc`
- **Grant type:** Authorization Code
- **PKCE:** Enabled (`S256`) by default (`FUNKBILD_OIDC_PKCE=true`)
- **Token endpoint auth:** `client_secret_post` by default (switch to
  `client_secret_basic` with `FUNKBILD_OIDC_TOKEN_AUTH_METHOD` if your provider
  requires HTTP Basic auth)
- **Scopes:** `openid profile` by default (`FUNKBILD_OIDC_SCOPES`). `openid` is
  required

Set `FUNKBILD_OIDC_ISSUER_URL` to your provider's issuer URL (or the full
`.well-known/openid-configuration` URL). Funkbild discovers the authorization,
token, and userinfo endpoints automatically.

Every sign-in needs an ID token. Funkbild does not support plain OAuth 2.0
providers, which send none.

For an OpenID Connect provider without discovery, leave the issuer empty and set
`FUNKBILD_OIDC_AUTHORIZATION_URL`, `FUNKBILD_OIDC_TOKEN_URL`, and
`FUNKBILD_OIDC_USERINFO_URL` (unless `FUNKBILD_OIDC_FETCH_USERINFO=false`). Its ID
tokens must be signed with `RS256`, and their `iss` claim must be the origin of
the authorization URL, such as `https://id.example.com`.

The admin settings refuse to save an enabled provider without the `openid` scope
or a required `http(s)` URL. The server still starts with such settings from the
environment or an earlier version, and logs an error that names the setting to
fix.

## Claims

Funkbild merges claims from the ID token and the userinfo endpoint (userinfo wins
when `FUNKBILD_OIDC_FETCH_USERINFO=true`).

| Purpose  | Default claim        | Override variable              | Format                                                           |
| -------- | -------------------- | ------------------------------ | ---------------------------------------------------------------- |
| User ID  | `sub`                | `FUNKBILD_OIDC_UID_CLAIM`      | Stable opaque string, compared exactly                           |
| Username | `preferred_username` | `FUNKBILD_OIDC_USERNAME_CLAIM` | String; only synced on every login if manage is enabled          |
| Avatar   | `picture`            | `FUNKBILD_OIDC_AVATAR_CLAIM`   | `http(s)` URL (fetched through SSRF guard)                       |
| Groups   | `funkbild_groups`    | `FUNKBILD_OIDC_GROUPS_CLAIM`   | String or string array                                           |
| Quota    | `funkbild_quota`     | `FUNKBILD_OIDC_QUOTA_CLAIM`    | Positive GiB number/string (e.g. `25`, `"2.5"`) or `"unlimited"` |

Pick the user ID claim before anyone signs in and keep it. A link remembers the
claim it was made with, so a change has the effects of
[changing the provider](#changing-the-provider).

If your provider hosts avatars on a private or loopback IP, set
`FUNKBILD_OAUTH_AVATAR_ALLOW_PRIVATE_URLS=true`.

## First-run bootstrap

When OIDC is enabled before setup completes, Funkbild skips the setup token and
uses OIDC alone:

1. Open the server in a browser and sign in with your OIDC provider.
2. The first user whose groups claim matches an admin group (a group holding
   both `instance:manage` and `users:manage`, such as the built-in `admin`
   group) creates the first admin account and completes setup.
3. Anyone else who signs in before that happens is turned away.

## Syncing groups, usernames, and quotas

Three opt-in flags control whether OIDC claims overwrite local changes on every
sign-in. All three default to `false` so enabling SSO never unexpectedly renames
accounts or replaces manual group and quota assignments:

- `FUNKBILD_OIDC_MANAGE_USERNAMES`: updates the username from the username claim on
  every sign-in and locks manual username edits.
- `FUNKBILD_OIDC_MANAGE_GROUPS`: replaces the user's permission groups from the
  groups claim on every sign-in.
- `FUNKBILD_OIDC_MANAGE_QUOTAS`: updates the user's per-user storage quota override
  from the quota claim on every sign-in. See
  [`permissions.md`](permissions.md#storage-quotas) for quota precedence.

Each permission group matches a claim value against its **OIDC claim value**
field if set (configured under **Settings → Administration → Groups**), or
otherwise against its slug (case-insensitively). The built-in `member` group
also matches `"user"` when no group explicitly claims `"user"`.

To let new users create accounts automatically on their first OIDC sign-in, set
`FUNKBILD_OIDC_ALLOW_SIGN_UP=true`.

## Account links

Funkbild links an account to the issuer of the ID token, the name of the user ID
claim, and its value. A sign-in finds the account only when all three match
exactly, because two providers may use the same user ID for different people.

### Changing the provider

When the configured issuer changes, links made at the old issuer stop working:

- Their owners cannot sign in with them. If
  `FUNKBILD_OIDC_ALLOW_SIGN_UP=true`, a sign-in at the new issuer creates a
  second account.
- The links no longer count as a sign-in method, and usernames, groups, and
  quotas of accounts without another link are no longer managed by OIDC.
- Funkbild keeps the links. They work again when the old issuer does.

Users who can still sign in with a passkey link the new provider under
**Settings → Account → Linked accounts**. If it is the same provider under a new
address and its user IDs stayed the same, move all links at once:

```sql
UPDATE auth_account SET issuer = '<new issuer>'
WHERE provider_id = 'oidc' AND issuer = '<old issuer>';
```

At least one admin must be able to sign in with the new settings. Otherwise the
admin settings refuse the change, and the server refuses to start when the change
comes from the environment. An admin with a passkey avoids both.

Funkbild reads the issuer from the settings for these checks and does not contact
the provider. Some settings do not show it: a discovery document on another host,
an Entra ID tenant given by domain name, and Azure AD B2C. Funkbild still starts
with them. It refuses to switch to such a provider, or to disable the passkeys
that admins sign in with, unless an admin has another sign-in method that
certainly works.

### Upgrade note: links without an issuer

Earlier versions did not store the issuer. Their links match no sign-in until
you add it. The server migrates the database when it starts, so do this after
the first start of the new version and before users sign in. Otherwise
`FUNKBILD_OIDC_ALLOW_SIGN_UP=true` gives them a second account.

1. Back up the database and start the new version once. If no admin can sign in
   with a passkey, the server stops with an error that starts with `Keep at least
   one active admin who can sign in`. The database is migrated at that point.
2. Read the exact issuer from the `issuer` field of the provider's discovery
   document:

   ```sh
   curl -s https://id.example.com/.well-known/openid-configuration | jq -r .issuer
   ```

   Copy it unchanged, including a trailing slash. For Microsoft Entra ID with a
   `common` or `organizations` URL, the document shows a `{tenantid}` template. Use
   the issuer of your users' tenant instead:
   `https://login.microsoftonline.com/<tenant ID>/v2.0`. Without discovery, the
   issuer is the origin of the authorization URL.

3. Add it to the old links:

   ```sql
   UPDATE auth_account SET issuer = '<issuer>' WHERE provider_id = 'oidc' AND issuer IS NULL;
   ```

   If `FUNKBILD_OIDC_UID_CLAIM` or the admin settings name a claim other than `sub`,
   also set `uid_claim = '<claim>'` in this statement.

4. Start the server if it stopped. A running server needs no restart.

If the statement fails with a duplicate key, someone has already linked or signed
up again with the identity named in the error. Delete the link of the account that
should not keep it from `auth_account`, then run the statement again.

## Provider examples

### Pocket ID

See the [Pocket ID documentation](https://pocket-id.org/docs).

1. Create an OIDC client with callback URL
   `https://funkbild.example.com/api/v1/auth/oauth/callback/oidc` and PKCE enabled.
2. On your admin user group (for example, `funkbild-admins`), add a custom claim
   `funkbild_groups` with value `admin`. On your regular user group, add
   `funkbild_groups` with value `member` (or map Pocket ID's `groups` claim by
   setting `FUNKBILD_OIDC_GROUPS_CLAIM=groups` and matching each group's OIDC claim
   value in Funkbild).
3. Configure Funkbild:

```sh
FUNKBILD_OIDC_ENABLED=true
FUNKBILD_OIDC_DISPLAY_NAME=Pocket ID
FUNKBILD_OIDC_ISSUER_URL=https://id.example.com
FUNKBILD_OIDC_CLIENT_ID=<client-id>
FUNKBILD_OIDC_CLIENT_SECRET=<client-secret>
FUNKBILD_OIDC_ALLOW_SIGN_UP=true
FUNKBILD_OIDC_MANAGE_GROUPS=true
```

### Authentik

See the
[Authentik OAuth2/OpenID Provider docs](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/).

1. Create an OAuth2/OpenID Provider (Confidential) and an Application pointing
   at it, with redirect URI
   `https://funkbild.example.com/api/v1/auth/oauth/callback/oidc`.
2. Set `FUNKBILD_OIDC_ISSUER_URL` to
   `https://auth.example.com/application/o/<application-slug>/`.
3. Include the `groups` scope (`FUNKBILD_OIDC_SCOPES=openid profile groups`) and
   either set `FUNKBILD_OIDC_GROUPS_CLAIM=groups` (matching your Authentik group
   names to Funkbild permission groups via **OIDC claim value**) or add a custom
   property mapping that emits `funkbild_groups` containing `"admin"` / `"member"`.

### Authelia

See the
[Authelia OpenID Connect client docs](https://www.authelia.com/configuration/identity-providers/openid-connect/clients/).

1. Add a client in Authelia's `identity_providers.oidc.clients` with
   `redirect_uris: ["https://funkbild.example.com/api/v1/auth/oauth/callback/oidc"]`,
   `scopes: ["openid", "profile", "groups"]`, and `require_pkce: true`.
2. Authelia defaults to `client_secret_basic` unless `token_endpoint_auth_method`
   is set to `client_secret_post`; match `FUNKBILD_OIDC_TOKEN_AUTH_METHOD` to your
   client config.
3. Set `FUNKBILD_OIDC_SCOPES=openid profile groups` and
   `FUNKBILD_OIDC_GROUPS_CLAIM=groups`, then map your Authelia group names to
   Funkbild's permission groups (or emit `funkbild_groups` via a custom claims policy).

### Keycloak

See the
[Keycloak OIDC client docs](https://www.keycloak.org/docs/latest/server_admin/#proc-creating-oidc-client_server_administration_guide).

1. Create an OpenID Connect client with **Client authentication** enabled and
   Valid redirect URI
   `https://funkbild.example.com/api/v1/auth/oauth/callback/oidc`.
2. Set `FUNKBILD_OIDC_ISSUER_URL` to
   `https://keycloak.example.com/realms/<realm>`.
3. Add a **Group Membership** (or Realm Role) client scope mapper with Token
   Claim Name `funkbild_groups` (disable "Full group path" if you want plain group
   names like `admin` and `member`), enabled for ID token and userinfo.
