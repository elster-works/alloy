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
  const onClip = useMatch(() => "/games/:gameId/clips/:clipId")
  // The game whose viewer closed while the address stayed on its clip. It
  // holds for that visit only: another game forgets it, so a later clip
  // address of this game waits again.
  const [revealed, setRevealed] = createSignal<string | null>(null)
  createEffect(
    () => props.params.gameId,
    () => {
      setRevealed(null)
    },
    { defer: true },
  )
  // The game whose page shows, or null while it waits under the viewer.
  const shownGame = createMemo<string | null>((shown) => {
    const game = props.params.gameId
    return !onClip() || shown === game || revealed() === game ? game : null
  })

  return (
    <>
      <Show when={shownGame() !== null} fallback={<AppMain />}>
        <Errored fallback={gameFailure(() => props.params.gameId)}>
          <Loading fallback={<GameLoading />}>
            <GameDetailPageInner
              gameId={props.params.gameId}
              search={search()}
            />
          </Loading>
        </Errored>
      </Show>
      <GamePageRevealContext value={() => setRevealed(props.params.gameId)}>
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
        fallback={
          <AppMain class="!px-0 !pt-0">
            <LoadErrorState
              title={t("Couldn't load this game")}
              onRetry={() => reset()}
            />
          </AppMain>
        }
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
