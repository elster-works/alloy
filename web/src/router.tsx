import {
  createRouter,
  defineRoutes,
  intentPreload,
  type RoutePreloadFunc,
  type RouteSectionProps,
} from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { lazy } from "solid-js"

import { preloadGamePage } from "@/components/routes/game-detail/game-page-search"
import { preloadHomeFeed } from "@/components/routes/home/home-feed"
import { preloadLibraryPage } from "@/components/routes/library/library-data"
import { preloadTagPage } from "@/components/routes/tags/tag-page-search"
import { hasNoAccess } from "@/lib/auth-access"
import {
  allGuards,
  browseGate,
  redirectSignedIn,
  redirectSignedInUnlessLinking,
  redirectSignedInUnlessShowingRecoveredKey,
  requirePasskeys,
  requireLibrary,
  requireSetupPending,
  requireSignedIn,
  requireSignUpOpen,
} from "@/lib/auth-guards"
import { getClip, getProfileMediaPage } from "@/lib/clip-queries"
import { requireDeviceSignIn } from "@/lib/device-authorize"
import { getGamesList } from "@/lib/game-queries"
import { parseProfileClipSearch } from "@/lib/profile-all-search"
import { settingsHistory } from "@/lib/settings-location"
import {
  getProfileGamesPage,
  getUserProfile,
  getUserProfileViewer,
} from "@/lib/user-queries"

/**
 * The route table: every URL of the app, one module per route under
 * `src/routes`, each loaded on first use (`lazy`) so it is its own chunk.
 * A file is named after its layout and path (`_app.games.$gameId.tsx`).
 *
 * Guards. A route that needs a signed-in user, a signed-out visitor, a
 * pending setup or the browse gate says so in `info.guard` (functions in
 * `@/lib/auth-guards`). `<RouteGuard>` in the root layout runs them, with
 * `redirectToSetup` first, before anything below renders, and re-runs them
 * whenever the session, the public config or the location changes. That is
 * the guard mechanism, chosen over the alternatives:
 * - a route `preload` runs once per navigation (and on link hover), so it
 *   would not move a page on when the session ends while it is open;
 * - a `query` that throws `redirect()` suits auth state that has to be
 *   fetched, but ours is loaded before the first render (`main.tsx`), so a
 *   guard is a synchronous function of two signals and a memo is enough.
 *
 * Data. A route that should start its reads before its code and the reads
 * of its components arrive gets a `preload` here that calls the same
 * `query` functions the screen reads (`preload: ({ params }) => void
 * getGame(params.gameId)`); link preloading on hover/focus (`intentPreload`)
 * runs it too, and the `query` cache hands the result to the screen.
 */
/**
 * A route component. Modules type their props with the pattern they are
 * mounted at (`RouteProps<"/games/:gameId">`, so `props.params.gameId` is a
 * string); declaring this as a method type keeps its parameter bivariant,
 * which lets those narrower props fit the router's general ones.
 */
type RoutePage = { render(props: RouteSectionProps): JSX.Element }["render"]

/** Starts a clip's read; a failure is the page's to report, not the preload's. */
function preloadClip(clipId: string | undefined): void {
  if (clipId) getClip(clipId).catch(() => undefined)
}

/** A lazily loaded route module (its default export is the component). */
function page(load: () => Promise<{ default: RoutePage }>) {
  return lazy(load)
}

// Preloads run before the layout can replace the page with the no-access screen.
function preloadPage(load: RoutePreloadFunc<void>): RoutePreloadFunc<void> {
  return (args) => {
    if (!hasNoAccess()) load(args)
  }
}

const AppLayout = page(() => import("./routes/(app)/_app"))
const HomePage = page(() => import("./routes/(app)/_app.index"))

const routes = defineRoutes([
  {
    component: AppLayout,
    info: { guard: browseGate },
    children: [
      {
        path: "/",
        component: HomePage,
        preload: preloadPage(({ location }) =>
          preloadHomeFeed(location.search, "video"),
        ),
      },
      {
        path: "/screenshots",
        component: page(() => import("./routes/(app)/_app.screenshots")),
        preload: preloadPage(({ location }) =>
          preloadHomeFeed(location.search, "image"),
        ),
      },
      {
        path: "/games",
        children: [
          {
            path: "/",
            component: page(() => import("./routes/(app)/_app.games.index")),
            preload: preloadPage(() => void getGamesList()),
          },
          {
            path: "/:gameId",
            component: page(() => import("./routes/(app)/_app.games.$gameId")),
            preload: preloadPage(({ params, location }) =>
              preloadGamePage(params.gameId, location.search),
            ),
            children: [
              // The game page alone; it renders no outlet content.
              { path: "/" },
              {
                path: "/clips/:clipId",
                component: page(
                  () =>
                    import("./routes/(app)/_app.games.$gameId.clips.$clipId"),
                ),
                // `getClip`, not the permalink read: a hover preload of an
                // unavailable clip stays silent, and the page reuses the fetch.
                preload: preloadPage(({ params }) =>
                  preloadClip(params.clipId),
                ),
              },
            ],
          },
        ],
      },
      {
        path: "/library",
        info: { guard: requireLibrary },
        children: [
          {
            path: "/",
            component: page(() => import("./routes/(app)/_app.library.index")),
            preload: preloadPage(({ location }) =>
              preloadLibraryPage(location.search),
            ),
          },
          {
            path: "/clips/:clipId",
            component: page(
              () => import("./routes/(app)/_app.library.clips.$clipId"),
            ),
            preload: preloadPage(({ params }) => preloadClip(params.clipId)),
          },
        ],
      },
      {
        // `/settings` too: the splat may be empty.
        path: "/settings/*rest",
        info: { guard: requireSignedIn },
        component: page(() => import("./routes/(app)/_app.settings.$")),
      },
      {
        path: "/tags/:tag",
        component: page(() => import("./routes/(app)/_app.tags.$tag")),
        preload: preloadPage(({ params, location }) =>
          preloadTagPage(params.tag, location.search),
        ),
      },
      {
        path: "/u/:username",
        component: page(() => import("./routes/(app)/_app.u.$username")),
        preload: preloadPage(({ params }) => {
          const username = params.username
          if (!username) return
          void getUserProfile(username)
          void getUserProfileViewer(username)
        }),
        children: [
          {
            path: "/",
            component: page(
              () => import("./routes/(app)/_app.u.$username.index"),
            ),
          },
          {
            path: "/all",
            component: page(
              () => import("./routes/(app)/_app.u.$username.all"),
            ),
            preload: preloadPage(({ params, location }) => {
              const username = params.username
              if (!username) return
              const search = parseProfileClipSearch(
                Object.fromEntries(new URLSearchParams(location.search)),
              )
              void getProfileMediaPage(
                username,
                {
                  tab: "all",
                  media: search.media ?? "all",
                  sort: search.sort ?? "recent",
                  game: search.game,
                },
                null,
              )
              void getProfileGamesPage(username, null)
            }),
          },
          {
            path: "/games",
            component: page(
              () => import("./routes/(app)/_app.u.$username.games"),
            ),
            preload: preloadPage(({ params }) => {
              if (params.username)
                void getProfileGamesPage(params.username, null)
            }),
          },
          {
            path: "/screenshots",
            component: page(
              () => import("./routes/(app)/_app.u.$username.screenshots"),
            ),
          },
        ],
      },
    ],
  },
  {
    component: page(() => import("./routes/(auth)/_auth")),
    children: [
      {
        path: "/login",
        info: { guard: redirectSignedInUnlessLinking },
        component: page(() => import("./routes/(auth)/_auth.login")),
      },
      {
        path: "/device/authorize",
        info: { guard: requireDeviceSignIn },
        component: page(() => import("./routes/(auth)/_auth.device.authorize")),
      },
      {
        path: "/sign-up",
        info: { guard: allGuards(redirectSignedIn, requireSignUpOpen) },
        component: page(() => import("./routes/(auth)/_auth.sign-up")),
      },
      {
        path: "/enroll",
        component: page(() => import("./routes/(auth)/_auth.enroll")),
      },
      {
        // The signed-in redirect waits while the page shows the key a
        // recovery just made (the recovery signs the visitor in).
        path: "/recover",
        info: {
          guard: allGuards(
            redirectSignedInUnlessShowingRecoveredKey,
            requirePasskeys("/login"),
          ),
        },
        component: page(() => import("./routes/(auth)/_auth.recover")),
      },
      {
        path: "/recovery-key",
        info: { guard: allGuards(requireSignedIn, requirePasskeys("/")) },
        component: page(() => import("./routes/(auth)/_auth.recovery-key")),
      },
    ],
  },
  {
    path: "/setup",
    info: { guard: requireSetupPending },
    component: page(() => import("./routes/(auth)/setup")),
  },
  {
    // Outside the shell. The browse gate still applies, so an unknown path
    // goes to /login while browsing needs a sign-in.
    path: "*404",
    info: { guard: browseGate },
    component: page(() => import("./routes/(app)/_app.not-found")),
  },
])

/** First path segments under the `(app)` layout ("" is the home feed). */
const appSections = new Set(
  routes[0].children.map((child) => child.path.split("/")[1]),
)

/**
 * Starts downloading the code of the layout and page that `pathname` opens
 * on. `main.tsx` calls it before it waits for the session, so the chunks
 * arrive alongside that read instead of after it.
 */
export function preloadRouteCode(pathname: string): void {
  if (!appSections.has(pathname.split("/")[1] ?? "")) return
  void AppLayout.preload().catch(() => undefined)
  if (pathname === "/") void HomePage.preload().catch(() => undefined)
}

export const Router = createRouter({
  routes,
  // Browser history plus the address masking the settings overlay uses
  // (`settingsHistory`). A custom history opts out of scroll restoration by
  // default, so it is turned back on.
  history: settingsHistory(),
  scrollRestoration: true,
  // Hovering, focusing or touching a link loads the target route's code and
  // runs its preload.
  preloadLinks: intentPreload(),
})
