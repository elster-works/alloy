# Alloy web app

The web client: SolidJS 2, `@solidjs/router`, UI SDK (`@ui-sdk/solid`) for
component behaviour, Tailwind 4, built with Vite. It talks to the server
through `/api/v1` only (`api/openapi.yaml`), and its build output is served
by the server as described in `api/web-serving.md`.

## Commands

Run from the repository root, inside the Nix dev shell (`nix develop`):

```sh
pnpm --filter @alloy/web dev        # http://localhost:5173, proxies /api
pnpm --filter @alloy/web build      # writes web/dist
pnpm --filter @alloy/web typecheck
pnpm --filter @alloy/web gen:api    # after api/openapi.yaml changes
pnpm verify                         # format, lint, typecheck
pnpm test:e2e                       # production build and Chromium workflows
```

The dev server proxies `/api` to `VITE_SERVER_URL` (default
`http://localhost:2552`). The server must trust the dev origin,
`http://localhost:5173`, in `TRUSTED_ORIGINS`; the dev shell and
`.env.example` set it. `pnpm dev` from the root starts the server and this
dev server together.

## Browser tests

Run `pnpm test:e2e` with PostgreSQL, FFmpeg and Chromium available. In the
Nix dev shell, use a Nix build of Chromium for this command only.

```sh
nix shell nixpkgs#chromium -c bash -c 'CHROMIUM_PATH="$(command -v chromium)" pnpm test:e2e'
```

Outside Nix, Playwright uses Google Chrome by default. Set `CHROMIUM_PATH`
to use another Chromium executable with H.264 and AAC support.
The [Go test setup](../server/README.md) describes the database requirements.

The Go fixture builds a fresh database from the migrated test template,
uses temporary media storage, and serves the production build on a free
loopback port. It creates an account through the setup API and shares its
session with Playwright. SteamGridDB is stubbed. The browser uses the real
API, including uploads and media processing.

Add workflows in [e2e](e2e). Drive them through visible controls, and check
the result a user sees. Failure screenshots and traces are in
`web/test-results/`. Run `pnpm --filter @alloy/web exec playwright show-trace`
with the absolute path to a trace zip to inspect it locally.

## Dependencies

Every runtime dependency needs a reason. The whole list:

| Package                         | Why                                               |
| ------------------------------- | ------------------------------------------------- |
| `solid-js`, `@solidjs/web`      | The framework and its DOM renderer.               |
| `@solidjs/router`               | Routing, link handling, the `query` read cache.   |
| `@ui-sdk/core`, `@ui-sdk/solid` | Behaviour and accessibility of interactive parts. |

Icons, toasts' look, BlurHash decoding, class-name merging, forms, message
catalogs and the API client are owned code in `src/`. Do not add a package for something a
short module can do; if a new dependency seems necessary, say why in the PR.

## Layout

```
src/main.tsx          boot: locale, theme, public config + session, render
src/router.tsx        the route table (one `createRouter`) and its guards
src/routes/           one module per route, lazy-loaded; layouts and seams
src/components/       feature components, grouped by feature
src/lib/              non-visual logic: queries, state, formatting
src/api/              typed client; schema.gen.ts is generated
src/i18n/             `t()`/`tp()`, the locale registry, message catalogs
src/ui/components/    design-system components (styled UI SDK parts)
src/ui/lib, hooks/    theme, class names, toasts, small DOM helpers
src/ui/icons/         inline SVG icons
src/ui/styles/        Tailwind entry, tokens, fonts
```

`@/` is `src/`. Import siblings by path (`@/ui/components/button`), not
through barrel files.

### Routes

`src/router.tsx` lists every URL; each points at a module in `src/routes`
loaded with `lazy`, so every route is its own chunk. A file is named after
its layout and path, with dots for slashes and `$` for a parameter
(`(app)/_app.games.$gameId.tsx`). A route module's default export is the
page; type its props with its pattern:

```tsx
export default function GamePage(props: RouteProps<"/games/:gameId">) {
  const search = useRouteSearch(parseGameSearch)
  return <GameView gameId={props.params.gameId} sort={search().sort} />
}
```

- Layouts: `__root.tsx` (error screen, root `<Loading>`, route guard, toasts,
  end of the boot splash), `(app)/_app.tsx` (app shell, clip viewer on
  `?clip=`, settings dialog, welcome prompt) and `(auth)/_auth.tsx`.
- Query strings: each route has a `parse<Route>Search` in
  `src/lib/<route>-search.ts` that keeps only valid values; components read
  it with `useRouteSearch(parse)` and write with `useSearchParams()`
  (`undefined` removes a key).
- Guards: a route that needs a signed-in user, a signed-out visitor, a
  pending setup or the browse gate sets `info: { guard }` with a function
  from `@/lib/auth-guards` (`requireSignedIn`, `redirectSignedIn`,
  `allGuards(a, b)`, ...). `<RouteGuard>` runs them before the route
  renders and again whenever the session, config or URL changes, so an
  ended session moves a protected page to `/login` by itself.
- Data preloading: give a route `preload: ({ params }) => void
  getGame(params.gameId)` with the same `query` the page reads; hover and
  focus on links run it too (`intentPreload`).
- Settings opens over the current page with `useOpenSettings(page)`. The
  address bar shows `/settings/<page>` while the page underneath stays
  mounted (`settingsHistory` in `@/lib/settings-location`); Back closes it.
- `routes/layout-slots.tsx` is where the `(app)` layout places the shell,
  the upload flow and the dialogs (`AppChrome`, `ClipViewerSlot`,
  `SettingsDialogSlot`, ...). Only that layout imports it, and the dialogs
  load on first open, which keeps them out of the entry chunk.
- Error states: a failed read in a page lands in the layout's
  `RouteBoundary` (an API 404 shows the not-found state); a page that wants
  its own wording ("Game not found") wraps its reads in its own `<Errored>`.

## Solid 2

Solid 2 differs from Solid 1 and from React. Before writing components,
read `node_modules/solid-js/CHEATSHEET.md` (from `web/`); the diagnostics
guide is `node_modules/solid-js/skills/reactivity-diagnostics/SKILL.md`.
The rules that matter most here:

- Read props as `props.x`; never destructure them. Pass values
  (`value={count()}`), not accessors.
- `createEffect(compute, apply)`: the first function tracks, the second
  does the side effect. Component setup and teardown is
  `onSettled(() => { ...; return cleanup })`.
- No signal writes in a component body, memo or effect compute. Write from
  event handlers, `onSettled`, or actions.
- No reactive reads at the top of a component body. Read in JSX, a memo, or
  an effect's compute. Hooks take accessors: `useThing(() => props.id)`.
- Classes use the array/object form: `class={["card", props.class, { active: on() }]}`.
- Attributes are lowercase HTML (`tabindex`, `for`, `readonly`); handlers
  stay camelCase (`onClick`).
- Fix dev-mode diagnostics (`[CODE] message` in the console) at the cause.
  Never silence one with `untrack`.

Shared client state is a module-level signal or store in `src/lib`
(this app never renders on the server). Memos and effects at module scope
need `createRoot`.

## Components

Interactive behaviour comes from UI SDK: dialogs, menus, popovers, selects,
comboboxes, tabs, tooltips, sliders, switches, toasts. Its docs
ship with the package: start at `node_modules/@ui-sdk/solid/docs/llms.txt`,
then the page for the component (`docs/components/<name>.md`). Feature code
does not import `@ui-sdk/solid` directly; it uses the styled wrappers in
`src/ui/components`, which keep the class names and variants of the design
system. Style state through the data attributes UI SDK sets (`data-open`,
`data-pressed`, `data-highlighted`, ...).

If UI SDK has no primitive for something, write it in `src/ui/components`
rather than adding a component library.

Icons are components in `src/ui/icons` named after the Lucide icon they
draw (`ChevronDownIcon`). Add an icon there when a screen needs a new one.

## Session and config

`main.tsx` loads the public auth config and the session before the first
render (the boot splash covers it), so both are plain synchronous reads:

```ts
import { isAdmin } from "@/lib/auth-access"
import { publicConfig } from "@/lib/public-config"
import { currentSession, currentUser } from "@/lib/session"

publicConfig().openRegistrations
currentUser()?.username // null when signed out
isAdmin()
```

A request that answers 401 while signed in rechecks the session
(`onUnauthorized` → `@/lib/session`); once the server no longer
knows it, the session is cleared and cached reads are revalidated. Sign-in
helpers in `@/lib/auth-client` store the new session. Pass a navigation
callback to `signOut` from `@/lib/auth-flow` so it runs as the session clears.

When the web dev server runs without an API server, the config falls back
to a fixed signed-out one (DEV only; the branch is not in builds).

## Desktop app

The separate `alloy-desktop` client loads this same web build. It opens
[desktop sign-in](../api/README.md#desktop-sign-in) in the system browser
and installs the resulting HttpOnly session cookie in its own window.
Leave the code exchange and token storage to the native host.

The desktop app ships its own controls and library. Its isolated preload
sets `data-alloy-desktop` on the top-level `<html>` before the web app starts.
The value is a space-separated list of the slots the app supplies. The web
app [reads it once](src/lib/desktop.ts) and ignores unknown names. These
hints affect presentation only. The session and existing API authorization
rules determine which data the user can access.

| Slot              | Where the web app supplies an empty `<div data-alloy-slot="…">` |
| ----------------- | --------------------------------------------------------------- |
| `window-controls` | Right edge of the header or sign-in title bar                   |
| `reconnect`       | Sign-in page when the desktop needs a new session               |
| `recording`       | Sidebar immediately above the account menu                      |
| `settings`        | Desktop panel in the settings dialog at `/settings/desktop`     |
| `library`         | Main content of `/library`                                      |
| `library-search`  | Header search on `/library`                                     |

The last four slots require an active account. A desktop app may mount
into a closed shadow root, use the page's CSS variables and read the
language from `html.lang`. Follow hosts as they enter and leave the DOM
during navigation. For each of the two library slots, set
`data-alloy-mounted` on its host once ready. The web app then replaces
the corresponding web UI. Removing the attribute restores the fallback.
The two slots work independently.

The desktop can dispatch a cancelable `alloy:open-settings` event on
`window`. The app cancels it when it handles navigation to the Desktop
panel, preserving the page underneath. A direct link works too. Remote
clips still open at `/library/clips/{clipId}` in the web editor.

Keep native IPC, local paths, local queries and access tokens private to
the desktop app. Use opaque URLs for local image and video previews. The
[page policy](../api/web-serving.md) keeps fetch requests same-origin, so
the native client handles uploads and exports of local files. Never use page
events or attributes to authorize a native operation.

Fetch the signed-in user's remote library through the
[versioned HTTP API](../api/README.md) using `listUserClips`. Joining it to
local files belongs in the desktop app.

[The desktop browser tests](e2e/desktop.spec.ts) exercise approval,
revocation, slot lifecycles and loopback media with the production web
build and a real Go server. They require no native installation.

## Talking to the API

`src/api/client.ts` exposes every operation by its `operationId`:

```ts
import { api, apiUrl, isApiError } from "@/api/client"
import type { Clip } from "@/api/schema.gen"

const clip = await api.getClip({ path: { clipId } })
const page = await api.listFeed({ query: { sort: "top", cursor } })
await api.putMyAvatar({ body: file }) // raw bytes, Content-Type from the Blob
const poster = apiUrl("getClipThumbnail", { path: { clipId }, query: { v } })
```

- Errors reject with `ApiError` (`status`, `code`, `message`, `details`).
  Branch on `code` (`isApiError(error, "username_taken")`), and show
  `errorMessage(error)` from `@/lib/error-message` to people.
- Lists are `{ items, nextCursor }`. Actions without a result resolve with
  `undefined` (HTTP 204).
- Never call an unversioned `/api/...` URL, and never build an API URL by
  hand; use `api` or `apiUrl`.

**Reads** are wrapped in the router's `query` so identical calls are shared
and can be invalidated by key. Define them in `src/lib/<feature>-queries.ts`:

```ts
export const getClip = query(
  (clipId: string) => api.getClip({ path: { clipId } }),
  "clip",
)
```

Consume them with Solid's async primitives under a `<Loading>` boundary;
failures go to the nearest `<Errored>`:

```tsx
const clip = createMemo(() => getClip(props.clipId))
return (
  <Loading fallback={<ClipSkeleton />}>
    <h1>{clip().title}</h1>
  </Loading>
)
```

Content that has rendered once stays on screen while a new value loads;
use `isPending(() => clip())` for an "updating" hint.

**Writes** are Solid `action`s. Show the expected result at once with an
optimistic store or signal, then invalidate what the write changed:

```ts
const rename = action(function* (title: string) {
  setOptimisticClip((clip) => {
    clip.title = title
  })
  yield api.updateClip({ path: { clipId }, body: { title } })
  revalidate(getClip.keyFor(clipId))
})
```

**Lists** use `createInfiniteList` from `@/lib/infinite-list` and
`ListFooter` from `@/components/feedback/list-footer`. The footer offers
a button and shows failures with a retry action. Add `auto` to fetch the
next page as the footer approaches the viewport. Automatic loading pauses
on failure.

```tsx
const list = createInfiniteList({
  page: (cursor) => getFeedPage(props.sort, cursor), // a `query`
  id: (clip) => clip.id,
  edits: clipListEdits,
})
// <For each={list.items()} keyed={(c) => c.id}>…</For>
// <ListFooter list={list} auto errorTitle={t("Couldn't load more clips")} />
```

A changed input or a revalidated first page starts the list over from page
one. An older request cannot replace the new pages or report an error on
the new list. Show `list.refreshing()` while the first page loads again.

To change an item in place after a write, emit on the feature's channel.
Every mounted list holding that item applies the change.

```ts
export const clipListEdits = createChannel<ListEdit<ClipRow>>()
clipListEdits.emit({ id, patch: { viewerHasLiked: true, likeCount } })
clipListEdits.emit({ id, remove: true })
```

Revalidate a detail query after a write; revalidate a list's key only when
membership or order changed (it resets to page one).

**Polling and focus.** Nothing refetches when the tab regains focus; the
`query` cache reuses a value while it is read and for a few seconds after.
Poll while something is in progress with `usePolling` from
`@/lib/use-polling`; a revalidated query refetches quietly:

```ts
usePolling(
  () => clip().status === "processing",
  2500,
  () => revalidate(getClip.keyFor(props.clipId)),
)
```

**Forms** use `createForm` from `@/lib/form` (values in a store, sync and
async validators, touched/dirty, submit state):

```tsx
const form = createForm({
  defaultValues: { username: "" },
  validators: { username: { onChange: validateUsername } },
  onSubmit: async (values) => {
    await api.updateMe({ body: values })
  },
})
// <form onSubmit={form.handleSubmit}>
//   <input value={form.values.username}
//     onInput={(e) => form.setValue("username", e.currentTarget.value)}
//     onBlur={() => form.blur("username")} />
//   <p role="alert">{form.shownError("username")}</p>
//   <Button type="submit" disabled={!form.canSubmit()}>Save</Button>
```

Errors show once a field was changed or left, or a submit was tried;
`form.submitError()` holds what `onSubmit` threw.

## Text

All user-facing text goes through `t()` / `tp()` from `@/i18n` with the
English sentence as the key; a message without a translation shows as its
key. Use named placeholders instead of building sentences, and give both
plural forms:

```ts
t("Hello {name}", { name })
tp(count, "{count} game", "{count} games")
const label = message("Resolution") // translated later: translate(locale, label)
```

Only `one` and `other` plurals exist, which covers English and German.

- **Add a message**: write the literal English key, then add its
  translation to each catalog in `src/i18n/catalogs/<language>/`. A key lives
  in exactly one file per language, chosen by what the message describes:
  `common` (reusable actions and labels), `account` (profiles, sign-in,
  passkeys), `settings` (general settings, appearance, themes), `media`
  (clips, uploads, editing, playback), `admin` (server configuration,
  moderation, games, webhooks), `errors` (shared failure UI and
  runtime/server errors). Entries are sorted by key; `mergeCatalogs` throws
  on a key that two files define.
- **The check**: `pnpm lint` runs `scripts/check-catalogs.ts`
  (`pnpm --filter @alloy/web check:catalogs`). It collects the literal keys
  passed to `t()`, `tp()`, `translate()` and `message()` in `src` and fails
  if a non-English catalog lacks one. Keys built at runtime, such as server error messages,
  are invisible to it, so check those by hand in each language.
- **Add a language**: create `src/i18n/catalogs/<language>/` with the same
  files as `de/` (each `satisfies TranslationCatalog`, combined in its
  `index.ts`), and register it in `src/i18n/locales.ts` with its label and
  formatting tag. The locale type, the language picker and detection derive
  from that registry. The check then lists every missing entry.

## Lint rules worth knowing

- Every `as` assertion (except `as const`) needs a `// SAFETY:` comment
  directly above its statement. For `export const x = y as T`, declare the
  constant first and export it separately so the comment attaches.
- No `Record<string, unknown>`-style dictionaries and no `object` parameters:
  name the type.
- No `console.*`; no conditional `...(cond ? {...} : {})` spreads.
