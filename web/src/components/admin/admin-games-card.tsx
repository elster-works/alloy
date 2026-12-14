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
import { SettingsEmpty } from "@/components/routes/settings/settings-empty"
import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { Card } from "@/ui/components/card"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { GameIcon } from "@/ui/components/game-icon"
import { LoadingState } from "@/ui/components/loading-state"
import { Gamepad2Icon, SearchXIcon, Trash2Icon } from "@/ui/icons"

import { AdminCollectionToolbar } from "./admin-collection-toolbar"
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
      <div class="flex flex-col gap-4">
        <Errored fallback={adminLoadError(t("Couldn't load games"))}>
          <Show
            when={games().length > 0}
            fallback={
              <SettingsEmpty
                icon={Gamepad2Icon}
                title={t("No games yet")}
                description={t(
                  "Add a game to organize clips and choose its artwork.",
                )}
              >
                <GameDialog />
              </SettingsEmpty>
            }
          >
            <AdminCollectionToolbar
              count={summary()}
              label={t("Search games")}
              search={search()}
              onSearch={setSearch}
            >
              <GameDialog />
            </AdminCollectionToolbar>
            <Show
              when={filteredGames().length > 0}
              fallback={
                <SettingsEmpty icon={SearchXIcon} title={t("No games found")}>
                  <Button variant="secondary" onClick={() => setSearch("")}>
                    {t("Clear search")}
                  </Button>
                </SettingsEmpty>
              }
            >
              <div class="border-border bg-surface divide-border flex flex-col divide-y overflow-hidden rounded-xl border">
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
    <div class="flex items-center gap-3 px-4 py-3">
      <div class="bg-surface-raised flex size-12 shrink-0 items-center justify-center rounded-lg p-1">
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
    </div>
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
