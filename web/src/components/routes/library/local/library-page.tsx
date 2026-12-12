import { useNavigate } from "@solidjs/router"
import { createMemo, createSignal, For, onSettled, Show } from "solid-js"

import { ClipGrid } from "@/components/clip/clip-grid"
import { MediaFilterControl } from "@/components/clip/media-filter-control"
import { SortDropdown } from "@/components/clip/sort-dropdown"
import { localQuery, setLocalQuery } from "@/components/desktop/local-search"
import { EmptyState } from "@/components/feedback/empty-state"
import { LoadErrorCallout } from "@/components/routes/load-error"
import { t } from "@/i18n"
import { formatRelativeTime } from "@/lib/date-format"
import type { DesktopRecording } from "@/lib/desktop/bridge"
import type { LocalCapture, LocalLibrary } from "@/lib/desktop/library"
import { captureRange, localMediaUrl } from "@/lib/desktop/media"
import { errorMessage } from "@/lib/error-message"
import {
  filterLibraryClips,
  librarySearchHref,
  type LibrarySearch,
} from "@/lib/library-search"
import { formatMediaDurationMs } from "@/lib/media-time"
import { AppMainColumn, AppMainScroll } from "@/ui/components/app-shell"
import { Button } from "@/ui/components/button"
import { ClipCard } from "@/ui/components/clip-card"
import { LoadingState } from "@/ui/components/loading-state"
import { PageToolbar } from "@/ui/components/page-toolbar"
import { MonitorIcon, RefreshCwIcon, SearchXIcon } from "@/ui/icons"

import { buildLibraryGroups } from "../library-data"
import { LIBRARY_SORT_OPTIONS, LibraryToolbar } from "../library-page"
import { CaptureDialog } from "./capture-dialog"
import { ImportCapture } from "./import-capture"

export function LocalLibraryPage(props: {
  recording: DesktopRecording
  search: LibrarySearch
}) {
  const navigate = useNavigate()
  const [snapshot, setSnapshot] = createSignal<LocalLibrary | null>(null)
  const [failure, setFailure] = createSignal<string | null>(null)
  const [refreshing, setRefreshing] = createSignal(false)
  const [selectedId, setSelectedId] = createSignal<string | null>(null)
  const [group, setGroup] = createSignal<string | null>(null)
  const selected = createMemo(() =>
    snapshot()?.items.find((item) => item.id === selectedId()),
  )
  let generation = 0

  async function refresh() {
    const request = ++generation
    setRefreshing(true)
    setFailure(null)
    try {
      const library = await props.recording.getLibrary()
      if (request === generation) setSnapshot(library)
    } catch (cause) {
      if (request === generation) setFailure(errorMessage(cause))
    } finally {
      if (request === generation) setRefreshing(false)
    }
  }

  onSettled(() => {
    const unsubscribe = props.recording.onEvent?.((event) => {
      if (
        event.type === "settings" &&
        event.settings.outputFolder !== snapshot()?.outputFolder
      ) {
        setSnapshot(null)
        setSelectedId(null)
        setGroup(null)
        void refresh()
      } else if (
        event.type === "capture-ready" ||
        (event.type === "library-download" &&
          event.download.status === "completed")
      ) {
        void refresh()
      }
    })
    void refresh()
    return () => {
      generation++
      unsubscribe?.()
      setLocalQuery("")
    }
  })

  const entries = createMemo(() =>
    (snapshot()?.items ?? []).map((item) => ({
      item,
      title: item.title,
      description: item.description,
      game: item.gameName,
      gameRef: null,
      privacy: item.privacy ?? "private",
      mediaKind:
        item.kind === "screenshot" ? ("image" as const) : ("video" as const),
    })),
  )
  const groups = createMemo(() => buildLibraryGroups(entries()))
  const activeGroup = () =>
    groups().some((option) => option.key === group()) ? group() : null
  const rows = createMemo(() => {
    const search = {
      ...props.search,
      group: activeGroup(),
      visibility: "any" as const,
    }
    const result = filterLibraryClips(entries(), search, localQuery())
    const order = search.sort === "oldest" ? 1 : -1
    return result
      .map(({ item }) => item)
      .sort(
        (a, b) => order * (Date.parse(a.createdAt) - Date.parse(b.createdAt)),
      )
  })
  // Only generic filters can enter the address. Local game names, titles
  // and opaque capture IDs stay on the device even on a full reload.
  const href = (changes: Partial<LibrarySearch>) =>
    librarySearchHref("/captures", {
      ...props.search,
      group: null,
      visibility: "any",
      ...changes,
    })

  return (
    <AppMainColumn class="relative">
      <PageToolbar pinned rail={false}>
        <LibraryToolbar
          groups={groups()}
          groupKey={activeGroup()}
          onGroupChange={setGroup}
        />
        <div class="flex shrink-0 items-center gap-2">
          <MediaFilterControl
            value={props.search.media}
            onChange={(media) => navigate(href({ media }))}
          />
          <SortDropdown
            value={props.search.sort}
            options={LIBRARY_SORT_OPTIONS}
            renderOptionLink={(opt, active) => (linkProps) => (
              <a
                {...linkProps}
                href={href({ sort: opt.key })}
                data-active={active ? "true" : undefined}
              />
            )}
          />
          <ImportCapture recording={props.recording} onImported={refresh} />
          <Button
            type="button"
            class="rounded-full"
            variant="ghost"
            size="icon"
            aria-label={t("Refresh local captures")}
            disabled={refreshing()}
            onClick={refresh}
          >
            <RefreshCwIcon class={refreshing() ? "animate-spin" : undefined} />
          </Button>
        </div>
      </PageToolbar>
      <AppMainScroll class="!pt-0">
        <section
          class="flex w-full flex-col gap-6"
          aria-label={t("Local captures")}
        >
          <Show when={failure()}>
            <LoadErrorCallout message={failure()} onRetry={refresh} />
          </Show>
          <Show
            when={snapshot()}
            fallback={
              <Show when={!failure()}>
                <LoadingState class="py-16" />
              </Show>
            }
          >
            <Show
              when={rows().length > 0}
              fallback={
                <EmptyState
                  size="lg"
                  fill
                  icon={entries().length ? SearchXIcon : MonitorIcon}
                  title={
                    entries().length
                      ? t("No captures here")
                      : t("No local captures yet")
                  }
                  hint={
                    entries().length
                      ? t("Try a different search or filter.")
                      : t(
                          "Save a replay, take a screenshot or import a file to see it here.",
                        )
                  }
                />
              }
            >
              <ClipGrid>
                <For each={rows()} keyed={(item) => item.id}>
                  {(item) => (
                    <CaptureCard
                      item={item()}
                      onOpen={() => setSelectedId(item().id)}
                    />
                  )}
                </For>
              </ClipGrid>
            </Show>
          </Show>
        </section>
      </AppMainScroll>
      <Show when={selected()}>
        {(item) => (
          <CaptureDialog
            recording={props.recording}
            capture={item()}
            onClose={() => setSelectedId(null)}
            onChanged={refresh}
          />
        )}
      </Show>
    </AppMainColumn>
  )
}

function CaptureCard(props: { item: LocalCapture; onOpen: () => void }) {
  const video = () => props.item.kind === "replay"
  const duration = () => {
    const range = captureRange(props.item)
    return range
      ? formatMediaDurationMs(range.endMs - range.startMs)
      : undefined
  }
  // The hover player loops the full file. Trimmed replays open in the
  // range-aware player in the dialog instead.
  const untrimmed = () =>
    props.item.trimStartMs == null && props.item.trimEndMs == null
  const url = () => localMediaUrl(props.item.mediaUrl, props.item.id, "media")
  const thumbnail = () =>
    localMediaUrl(props.item.thumbnailUrl, props.item.id, "thumbnail")
  return (
    <ClipCard
      anonymousMedia
      title={props.item.title}
      game={props.item.gameName ?? t("No game")}
      postedAt={formatRelativeTime(props.item.createdAt)}
      thumbnail={thumbnail() ?? (!video() ? url() : undefined)}
      fillThumbnailBands={!video()}
      duration={video() ? duration() : undefined}
      fallbackSeed={props.item.id}
      streamUrl={video() && untrimmed() ? url() : undefined}
      thumbnailLabel={t("Preview {name}", { name: props.item.title })}
      onThumbnailClick={props.onOpen}
      onTitleClick={props.onOpen}
    />
  )
}
