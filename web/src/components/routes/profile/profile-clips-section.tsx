import { createMemo, Errored, Loading, Show } from "solid-js"

import { ClipCardList } from "@/components/clip/clip-card-list"
import { ContentEmptyState } from "@/components/feedback/empty-state"
import { ListFooter } from "@/components/feedback/list-footer"
import { LoadErrorState } from "@/components/routes/load-error"
import {
  ClipsFilterBar,
  type GameOption,
} from "@/components/routes/profile/clips-filter-bar"
import { t } from "@/i18n"
import {
  createClipList,
  getProfileMediaPage,
  getUserClipsPage,
  type ProfileMediaParams,
} from "@/lib/clip-queries"
import type { MediaFilter } from "@/lib/contracts"
import type { ProfileClipSort } from "@/lib/profile-all-search"
import { getUserProfileViewer } from "@/lib/user-queries"
import { LoadingState } from "@/ui/components/loading-state"
import { PageToolbar } from "@/ui/components/page-toolbar"

type ProfileClipsSectionProps = {
  username: string
  media: MediaFilter
  errorTitle: string
  emptyTitle: string
  emptyHint: string
  emptySeed: string
  sort: ProfileClipSort
  gameSlug: string | null
}

type GameOptionCount = GameOption & { count: number }

function mediaParams(props: {
  media: MediaFilter
  sort: ProfileClipSort
  gameSlug: string | null
}): ProfileMediaParams {
  return {
    tab: "all",
    media: props.media,
    sort: props.sort,
    game: props.gameSlug ?? undefined,
  }
}

function ClipsToolbar(
  props: ProfileClipsSectionProps & { gameOptions: GameOption[] },
) {
  return (
    <PageToolbar rail={false} class="-mt-4 sm:-mt-6">
      <ClipsFilterBar
        username={props.username}
        media={props.media}
        sort={props.sort}
        gameSlug={props.gameSlug}
        gameOptions={props.gameOptions}
      />
    </PageToolbar>
  )
}

function ProfileClipsSectionBody(props: ProfileClipsSectionProps) {
  const list = createClipList((cursor) =>
    getProfileMediaPage(props.username, mediaParams(props), cursor),
  )
  // The newest uploads across every game, which keep the game filter's
  // options listed while one game is selected. Only the first page is used,
  // and a failure here must not take the list down.
  const recentClips = createMemo(async () => {
    try {
      const page = await getUserClipsPage(props.username, "recent", null)
      return page.items
    } catch {
      return []
    }
  })
  const viewer = createMemo(() => getUserProfileViewer(props.username))
  const isSelf = () => viewer().viewer?.isSelf ?? false

  const gameOptions = createMemo(() => {
    const map = new Map<string, GameOptionCount>()
    // Both lists can hold the same clip; count each one once.
    const seen = new Set<string>()
    for (const clip of [...recentClips(), ...list.items()]) {
      if (seen.has(clip.id)) continue
      seen.add(clip.id)
      const ref = clip.gameRef
      if (!ref) continue
      const existing = map.get(ref.slug)
      if (existing) {
        existing.count += 1
        continue
      }
      map.set(ref.slug, {
        slug: ref.slug,
        name: ref.name,
        iconUrl: ref.iconUrl,
        logoUrl: ref.logoUrl,
        count: 1,
      })
    }
    // Most-posted first, like the home and Library chip rows.
    return [...map.values()].sort(
      (a, b) => b.count - a.count || a.name.localeCompare(b.name),
    )
  })

  const selectedGame = createMemo(() => {
    if (!props.gameSlug) return null
    return gameOptions().find((game) => game.slug === props.gameSlug) ?? null
  })

  const visible = () => list.items()
  // With no posts and no game or media filter to clear, the toolbar has
  // nothing to do.
  const showToolbar = () =>
    props.gameSlug !== null || props.media !== "all" || visible().length > 0

  return (
    <section>
      <Show when={showToolbar()}>
        <ClipsToolbar {...props} gameOptions={gameOptions()} />
      </Show>
      <Show
        when={visible().length > 0 || list.hasMore()}
        fallback={
          <ContentEmptyState
            size="lg"
            seed={`${props.emptySeed}-${props.gameSlug ?? "none"}`}
            title={
              props.gameSlug
                ? t("No clips for {game} yet", {
                    game: selectedGame()?.name ?? t("this game"),
                  })
                : props.media === "image"
                  ? t("No screenshots yet")
                  : props.media === "video"
                    ? t("No clips uploaded yet")
                    : props.emptyTitle
            }
            hint={
              props.gameSlug
                ? t("Try a different game or clear the filter.")
                : props.emptyHint
            }
          />
        }
      >
        <ClipCardList
          rows={visible()}
          more={list}
          isOwnedByViewer={isSelf}
          hide="author"
        />
      </Show>
      <ListFooter list={list} errorTitle={t("Couldn't load more posts")} />
    </section>
  )
}

export function ProfileClipsSection(props: ProfileClipsSectionProps) {
  function failure(_error: () => unknown, reset: () => void) {
    return (
      <section>
        <ClipsToolbar {...props} gameOptions={[]} />
        <LoadErrorState title={props.errorTitle} onRetry={reset} />
      </section>
    )
  }
  return (
    <Errored fallback={failure}>
      <Loading
        fallback={
          <section>
            <ClipsToolbar {...props} gameOptions={[]} />
            <LoadingState />
          </section>
        }
      >
        <ProfileClipsSectionBody {...props} />
      </Loading>
    </Errored>
  )
}
