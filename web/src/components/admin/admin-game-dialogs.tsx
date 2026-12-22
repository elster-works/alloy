import { useLocation, useNavigate } from "@solidjs/router"
import { action, createMemo, createSignal, Show } from "solid-js"

import { api } from "@/api/client"
import type { UpdateAdminGameRequest } from "@/api/schema.gen"
import { LimitedInput } from "@/components/form/limited-field"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { createForm } from "@/lib/form"
import { retryRateLimited } from "@/lib/retry-rate-limited"
import { Button } from "@/ui/components/button"
import { DatePicker } from "@/ui/components/date-picker"
import { Field, FieldError, FieldLabel } from "@/ui/components/field"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
  ResponsiveDialogTrigger,
} from "@/ui/components/responsive-dialog"
import { useDialogSession } from "@/ui/hooks/use-dialog-session"
import { PencilIcon, PlusIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { AdminDialogFooter } from "./admin-dialog-footer"
import {
  dateInputValue,
  GAME_ASSET_URL,
  invalidateAdminGames,
  markAdminGameCreated,
  releaseDatePayload,
  type AdminGameRow,
} from "./admin-game-data"
import { createGameArtwork } from "./game-artwork"
import { GameArtworkEditor } from "./game-artwork-editor"

type GameValues = { name: string; slug: string; releaseDate: string }

export function GameDialog(props: { game?: AdminGameRow }) {
  const [open, setOpen] = createSignal(false)
  const session = useDialogSession(open, () => setOpen(false))

  return (
    <ResponsiveDialog open={open()} onOpenChange={setOpen}>
      <ResponsiveDialogTrigger
        render={(triggerProps) => (
          <Button
            {...triggerProps}
            type="button"
            variant={props.game ? "ghost" : "secondary"}
            size={props.game ? "icon" : "default"}
            aria-label={props.game ? t("Edit game") : t("Add game")}
          >
            {props.game ? (
              <PencilIcon class="size-3.5" />
            ) : (
              <>
                <PlusIcon />
                {t("Add game")}
              </>
            )}
          </Button>
        )}
      />
      <ResponsiveDialogContent class="md:max-w-[640px]">
        <Show when={session()} keyed>
          {(opening) => <GameDraft game={props.game} onSaved={opening.close} />}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

type GameFormProps = { game?: AdminGameRow; onSaved: () => void }

function GameDraft(props: GameFormProps) {
  // Seed once per opening. Refetching after a partial save must keep the draft.
  const seed = createMemo(
    () => ({
      name: props.game?.name ?? "",
      slug: props.game?.slug ?? "",
      releaseDate: dateInputValue(props.game?.releaseDate ?? null),
    }),
    { equals: () => true },
  )
  return (
    <Show when={seed()} keyed>
      {(initial) => (
        <GameForm initial={initial} game={props.game} onSaved={props.onSaved} />
      )}
    </Show>
  )
}

function GameForm(props: GameFormProps & { initial: GameValues }) {
  const location = useLocation()
  const navigate = useNavigate()
  const [savedGame, setSavedGame] = createSignal<AdminGameRow | null>(null)
  const game = () => savedGame() ?? props.game
  const artwork = createGameArtwork()
  const idPrefix = () => (props.game ? `game-${props.game.id}` : "new-game")

  // Creation commits the game and its files together and waits for the list.
  const createGame = action(async function* (body: FormData) {
    const created = await retryRateLimited(() => api.createAdminGame({ body }))
    yield
    markAdminGameCreated(created.id)
    invalidateAdminGames()
  })

  const form = createForm<GameValues>({
    defaultValues: props.initial,
    onSubmit: async (values) => {
      if (!canSave()) return
      const current = game()
      if (current) await updateGame(current.id)
      else {
        const body = new FormData()
        body.append("name", values.name.trim())
        const releaseDate = releaseDatePayload(values.releaseDate)
        if (releaseDate) body.append("releaseDate", releaseDate)
        for (const [role, file] of artwork.changes().files)
          body.append(role, file)
        await createGame(body)
      }
      props.onSaved()
    },
  })

  // Only send changes. Any write stops automatic SteamGridDB refreshes.
  const details = createMemo(() => {
    const current = game()
    const changes: UpdateAdminGameRequest = {}
    if (!current) return changes
    const name = form.values.name.trim()
    const slug = form.values.slug.trim()
    if (name !== current.name) changes.name = name
    if (slug !== current.slug) changes.slug = slug
    if (form.values.releaseDate !== dateInputValue(current.releaseDate)) {
      changes.releaseDate = releaseDatePayload(form.values.releaseDate)
    }
    return changes
  })
  const canSave = () => {
    if (!form.values.name.trim()) return false
    if (!game()) return true
    if (!form.values.slug.trim()) return false
    return (
      Object.keys(details()).length > 0 ||
      Object.keys(artwork.staged()).length > 0
    )
  }

  // Commit each successful step immediately. If an upload fails, retry only
  // what remains. An action would roll back the earlier steps on failure.
  async function updateGame(gameId: string) {
    const slug = game()?.slug
    const { files, urls } = artwork.changes()
    const patch = { ...details() }
    for (const [role, url] of urls) patch[GAME_ASSET_URL[role]] = url
    let saved: AdminGameRow | null = null
    try {
      if (Object.keys(patch).length) {
        saved = await retryRateLimited(() =>
          api.updateAdminGame({ path: { gameId }, body: patch }),
        )
        setSavedGame(saved)
        for (const [role] of urls) artwork.stage(role, null)
      }
      for (const [role, file] of files) {
        saved = await retryRateLimited(() =>
          api.replaceAdminGameAsset({ path: { gameId, role }, body: file }),
        )
        setSavedGame(saved)
        artwork.stage(role, null)
      }
    } finally {
      if (saved && slug && saved.slug !== slug) {
        const prefix = `/games/${encodeURIComponent(slug)}`
        const { pathname, search, hash, state } = location
        if (pathname === prefix || pathname.startsWith(`${prefix}/`)) {
          const next = `/games/${encodeURIComponent(saved.slug)}${pathname.slice(prefix.length)}`
          navigate(next + search + hash, {
            // Keeps settings open over the page (see `settingsOverPage`).
            state: state ? { ...state } : undefined,
            replace: true,
            scroll: false,
            resolve: false,
          })
        }
      }
      // The last step that worked, which is the edited game on success too.
      invalidateAdminGames(saved)
    }
  }

  const error = () => {
    const cause = form.submitError()
    return cause
      ? errorMessage(
          cause,
          props.game ? t("Couldn't save changes") : t("Couldn't create game"),
        )
      : null
  }

  return (
    <form onSubmit={form.handleSubmit}>
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>
          {props.game ? t("Edit game") : t("New custom game")}
        </ResponsiveDialogTitle>
        <Show when={game()?.source === "steamgriddb"}>
          <ResponsiveDialogDescription>
            {t(
              "Customizations stop automatic SteamGridDB updates for this game.",
            )}
          </ResponsiveDialogDescription>
        </Show>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-4 md:my-3 md:max-h-[70vh] md:overflow-y-auto md:py-1">
        <div class="grid grid-cols-2 gap-3 md:grid-cols-[1.4fr_1fr_1fr]">
          <Field class={cn("col-span-2", props.game && "md:col-span-1")}>
            <FieldLabel for={`${idPrefix()}-name`}>{t("Name")}</FieldLabel>
            <LimitedInput
              id={`${idPrefix()}-name`}
              value={form.values.name}
              onInput={(event) =>
                form.setValue("name", event.currentTarget.value)
              }
              maxCharacters={120}
              required
            />
          </Field>
          <Show when={props.game}>
            <Field>
              <FieldLabel for={`${idPrefix()}-slug`}>{t("Slug")}</FieldLabel>
              <LimitedInput
                id={`${idPrefix()}-slug`}
                value={form.values.slug}
                onInput={(event) =>
                  form.setValue("slug", event.currentTarget.value)
                }
                maxCharacters={64}
                required
                autocapitalize="none"
                spellcheck={false}
              />
            </Field>
          </Show>
          <Field class={cn(!props.game && "col-span-2 md:col-span-1")}>
            <FieldLabel for={`${idPrefix()}-release`}>
              {t("Release date")}
            </FieldLabel>
            <DatePicker
              id={`${idPrefix()}-release`}
              value={form.values.releaseDate}
              onValueChange={(value) => form.setValue("releaseDate", value)}
            />
          </Field>
        </div>
        <GameArtworkEditor
          game={game()}
          artwork={artwork}
          disabled={form.isSubmitting()}
        />
      </ResponsiveDialogBody>
      {/* Keep the error beside the save button even when the artwork scrolls. */}
      <Show when={error()}>
        <FieldError class="px-4 pb-3 md:px-6">{error()}</FieldError>
      </Show>
      <AdminDialogFooter
        pending={form.isSubmitting()}
        failed={Boolean(error())}
        disabled={!canSave()}
        pendingLabel={props.game ? t("Saving…") : t("Creating…")}
      >
        {props.game ? t("Save") : t("Create")}
      </AdminDialogFooter>
    </form>
  )
}
