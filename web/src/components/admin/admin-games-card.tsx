import {
  action,
  createMemo,
  createSignal,
  Errored,
  For,
  Loading,
  onSettled,
  Show,
} from "solid-js"

import { api } from "@/api/client"
import { ListEmpty } from "@/components/feedback/empty-state"
import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Card } from "@/ui/components/card"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { GameIcon } from "@/ui/components/game-icon"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/ui/components/input-group"
import { LoadingState } from "@/ui/components/loading-state"
import { SearchIcon, Trash2Icon } from "@/ui/icons"

import {
  forgetCreatedAdminGames,
  getAdminGames,
  invalidateAdminGames,
  newGamesFirst,
  type AdminGameRow,
} from "./admin-game-data"
import { GameDialog } from "./admin-game-dialogs"
import { adminLoadError } from "./admin-load-error"

export function AdminGamesCard() {
  const serverGames = createMemo(() => getAdminGames())
  const games = createMemo(() => newGamesFirst(serverGames()))
  // The next visit lists every game in the server's order again.
  onSettled(() => forgetCreatedAdminGames)
  const [search, setSearch] = createSignal("")
  const filteredGames = createMemo(() => {
    const normalizedSearch = search().trim().toLocaleLowerCase()
    if (!normalizedSearch) return games()
    return games().filter((game) => {
      const name = game.name.toLocaleLowerCase()
      const slug = game.slug.toLocaleLowerCase()
      return name.includes(normalizedSearch) || slug.includes(normalizedSearch)
    })
  })

  const summary = () => {
    const count = games().length
    if (count === 0) return null
    return count === 1
      ? t("{count} game", { count })
      : t("{count} games", { count })
  }

  return (
    <Loading fallback={<LoadingState variant="panel" />}>
      <div class="flex flex-col gap-3">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <span class="text-foreground-muted text-sm tabular-nums">
            <Errored fallback={null}>{summary()}</Errored>
          </span>
          <div class="flex w-full items-center gap-2 sm:w-auto">
            <InputGroup class="w-full sm:max-w-xs">
              <InputGroupAddon align="inline-start">
                <SearchIcon class="text-foreground-muted size-4" />
              </InputGroupAddon>
              <InputGroupInput
                value={search()}
                onInput={(event) => setSearch(event.currentTarget.value)}
                placeholder={t("Search games")}
                aria-label={t("Search games")}
              />
            </InputGroup>
            <GameDialog />
          </div>
        </div>

        <Errored fallback={adminLoadError(t("Couldn't load games"))}>
          <Show
            when={games().length > 0}
            fallback={<ListEmpty title={t("No games yet")} />}
          >
            <Show
              when={filteredGames().length > 0}
              fallback={<ListEmpty title={t("No games found")} />}
            >
              <div class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,360px),1fr))] gap-3">
                <For each={filteredGames()} keyed={(game) => game.id}>
                  {(game) => <AdminGameCard game={game()} />}
                </For>
              </div>
            </Show>
          </Show>
        </Errored>
      </div>
    </Loading>
  )
}

function AdminGameCard(props: { game: AdminGameRow }) {
  return (
    <Card class="flex-row items-center gap-4 p-4">
      <div class="flex h-16 w-20 shrink-0 items-center justify-center">
        <GameIcon
          src={props.game.logoUrl ?? props.game.iconUrl}
          name={props.game.name}
          class="size-full rounded-none bg-transparent text-3xl [&_img]:object-contain"
        />
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-base font-semibold" title={props.game.name}>
          {props.game.name}
        </div>
        <div
          class="text-foreground-muted truncate text-sm"
          title={props.game.slug}
        >
          {props.game.slug}
        </div>
        <div class="text-foreground-faint mt-1 text-xs tabular-nums">
          {props.game.clipCount}{" "}
          {props.game.clipCount === 1 ? t("clip") : t("clips")}
        </div>
      </div>
      <GameActions game={props.game} />
    </Card>
  )
}

const deleteGame = action(async function* (gameId: string) {
  await api.deleteAdminGame({ path: { gameId } })
  yield
  invalidateAdminGames()
})

function GameActions(props: { game: AdminGameRow }) {
  const [deleteOpen, setDeleteOpen] = createSignal(false)

  return (
    <div class="flex shrink-0 items-center gap-1.5">
      <GameDialog game={props.game} />
      <Button
        type="button"
        variant="ghost"
        size="icon"
        class="text-danger hover:text-danger"
        aria-label={t("Delete game")}
        disabled={props.game.clipCount > 0}
        title={
          props.game.clipCount > 0
            ? t("Only games without clips can be deleted.")
            : t("Delete game")
        }
        onClick={() => setDeleteOpen(true)}
      >
        <Trash2Icon class="size-3.5" />
      </Button>
      <ConfirmDeleteDialog
        open={deleteOpen()}
        onOpenChange={setDeleteOpen}
        title={t("Delete this game?")}
        description={t(
          "The game and its artwork will be removed. This can't be undone.",
        )}
        confirmLabel={t("Delete")}
        pendingLabel={t("Deleting")}
        fallbackError={t("Couldn't delete game")}
        onConfirm={() => deleteGame(props.game.id)}
      >
        <DeleteGamePreview game={props.game} />
      </ConfirmDeleteDialog>
    </div>
  )
}

function DeleteGamePreview(props: { game: AdminGameRow }) {
  const clipCount = () =>
    props.game.clipCount === 1
      ? t("1 linked clip")
      : t("{count} linked clips", { count: props.game.clipCount })

  return (
    <Card class="gap-3 p-3">
      <div class="flex items-center gap-3">
        <GameIcon
          src={props.game.iconUrl ?? props.game.logoUrl ?? props.game.gridUrl}
          name={props.game.name}
          class="size-10 rounded-md [&_img]:object-contain"
        />
        <div class="min-w-0 flex-1">
          <div class="truncate text-sm font-semibold">{props.game.name}</div>
          <div class="text-foreground-muted truncate text-xs">
            {props.game.slug} · {clipCount()}
          </div>
        </div>
      </div>
    </Card>
  )
}
