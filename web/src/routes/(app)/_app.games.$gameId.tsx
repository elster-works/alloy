import { useMatch, type RouteProps } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  createSignal,
  Errored,
  Loading,
  Show,
} from "solid-js"

import { RouteNotFoundState } from "@/components/feedback/route-state"
import { GameDetailPageInner } from "@/components/routes/game-detail/game-detail-page-inner"
import { LoadErrorState } from "@/components/routes/load-error"
import { t } from "@/i18n"
import { GAME_BANNER_HEIGHT_CLASS } from "@/lib/banner-layout"
import { GamePageRevealContext } from "@/lib/game-page-reveal"
import { parseGameSearch } from "@/lib/game-search"
import { isHttpNotFound } from "@/lib/http-not-found"
import { usePageTitle } from "@/lib/page-title"
import { useRouteSearch } from "@/lib/route-search"
import { AppMain } from "@/ui/components/app-shell"
import { Spinner } from "@/ui/components/spinner"
import { cn } from "@/ui/lib/utils"

/**
 * `/games/:gameId`: a game's page (`gameId` is the slug), and the layout of
 * its clip permalink (`props.children` is the clip modal at
 * `/games/:gameId/clips/:clipId`, or nothing).
 *
 * Opened at a clip's permalink (a shared link), the page waits under the
 * modal: the viewer covers it, so its reads, grid and thumbnails start only
 * when the viewer closes. Once shown, a game's page stays; the route is
 * reused for another game, whose page waits again.
 */
export default function GameDetailPage(props: RouteProps<"/games/:gameId">) {
  const search = useRouteSearch(parseGameSearch)
  const clipMatch = useMatch(() => "/games/:gameId/clips/:clipId")
  const gameSlug = () => props.params.gameId
  // The clip permalink whose viewer was closed while the URL stayed on it.
  // Keyed by clip id so renaming the game underneath does not hide the page.
  const [revealedClip, setRevealedClip] = createSignal<string | null>(null)
  const shownGame = createMemo<string | null>((shown) => {
    const game = gameSlug()
    const clipId = clipMatch()?.params.clipId
    return !clipId || shown === game || revealedClip() === clipId ? game : null
  })

  return (
    <>
      <Show when={shownGame() !== null} fallback={<AppMain />}>
        <Errored fallback={gameFailure(gameSlug)}>
          <Loading fallback={<GameLoading />}>
            <GameDetailPageInner gameId={gameSlug()} search={search()} />
          </Loading>
        </Errored>
      </Show>
      <GamePageRevealContext
        value={() => setRevealedClip(clipMatch()?.params.clipId ?? null)}
      >
        {props.children}
      </GamePageRevealContext>
    </>
  )
}

/**
 * The `<Errored>` fallback; kept outside the component so it isn't remade.
 * A 404 is "Game not found"; anything else offers a retry.
 */
function gameFailure(gameId: () => string) {
  return (error: () => unknown, reset: () => void) => (
    <ResetOnChange on={gameId()} reset={reset}>
      <Show
        when={isHttpNotFound(error())}
        fallback={<GameLoadFailed onRetry={() => reset()} />}
      >
        <GameNotFound />
      </Show>
    </ResetOnChange>
  )
}

/** Another game's URL retries instead of keeping this game's failure. */
function ResetOnChange(props: {
  on: string
  reset: () => void
  children: JSX.Element
}) {
  createEffect(
    () => props.on,
    () => props.reset(),
    { defer: true },
  )
  return props.children
}

function GameLoading() {
  return (
    <AppMain class="!px-0 !pt-0">
      <div
        class={cn(
          GAME_BANNER_HEIGHT_CLASS,
          "flex w-full items-center justify-center",
        )}
      >
        <Spinner class="size-6" />
      </div>
    </AppMain>
  )
}

function GameLoadFailed(props: { onRetry: () => void }) {
  usePageTitle(() => t("Couldn't load this game"))

  return (
    <AppMain class="!px-0 !pt-0">
      <LoadErrorState
        title={t("Couldn't load this game")}
        onRetry={props.onRetry}
      />
    </AppMain>
  )
}

function GameNotFound() {
  return (
    <AppMain>
      <RouteNotFoundState
        variant="panel"
        title={t("Game not found")}
        description={t("This game doesn't exist.")}
      />
    </AppMain>
  )
}
