import { useBeforeLeave } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import type { Accessor } from "solid-js"
import {
  createEffect,
  createMemo,
  createSignal,
  Errored,
  For,
  Loading,
  onSettled,
  Show,
} from "solid-js"

import { AdminConfigProvider } from "@/components/routes/settings/admin-config-context"
import { SettingsBuildInfo } from "@/components/routes/settings/settings-build-info"
import {
  type SettingsCategory,
  SETTINGS_GROUPS,
  useSettingsCategories,
} from "@/components/routes/settings/settings-categories"
import {
  SettingsSaveProvider,
  useSettingsSave,
} from "@/components/routes/settings/settings-save-context"
import {
  SettingsSaveFooter,
  SettingsSaveHeader,
} from "@/components/routes/settings/settings-save-header"
import { searchSettingsCategories } from "@/components/routes/settings/settings-search"
import { SettingsSectionNav } from "@/components/routes/settings/settings-section-nav"
import { SettingsSectionsProvider } from "@/components/routes/settings/settings-sections-context"
import { t } from "@/i18n"
import { errorMessage } from "@/lib/error-message"
import { currentUser } from "@/lib/session"
import { userChipData } from "@/lib/user-display"
import { Avatar, AvatarFallback, AvatarImage } from "@/ui/components/avatar"
import { Callout } from "@/ui/components/callout"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
} from "@/ui/components/dialog"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/ui/components/input-group"
import { List, ListItemButton } from "@/ui/components/list"
import { LoadingState } from "@/ui/components/loading-state"
import { ScrollArea } from "@/ui/components/scroll-area"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import { ArrowLeftIcon, SearchIcon, XIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

// The phone close/back button of full-screen sheets.
const mobileSurfaceCloseButtonClassName = cn(
  "inline-flex size-9 items-center justify-center rounded-md",
  "text-foreground-muted transition-colors hover:text-foreground",
  "focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
  "[&_svg]:pointer-events-none [&_svg]:size-5 [&_svg]:shrink-0",
)

interface SettingsNavigation {
  /** Switch sections in place, as the sidebar does. */
  onNavigate: (section: string) => void
  /** Open a section from the phone overview. */
  onOpenSection: (section: string) => void
  /** Leave a section for the phone overview. */
  onBack: () => void
}

interface SettingsDialogProps extends SettingsNavigation {
  section: string | null
  onClose: () => void
}

export function SettingsDialog(props: SettingsDialogProps) {
  return (
    <SettingsSaveProvider>
      <SettingsDialogRoot {...props} />
    </SettingsSaveProvider>
  )
}

/**
 * Fetches the code of every visible lazy panel once the browser is idle, so
 * opening settings, even straight onto a lazy section by its address,
 * renders the panel without a loading fallback.
 */
function usePreloadSettingsPanels(categories: Accessor<SettingsCategory[]>) {
  createEffect(categories, (list) => {
    const preload = () => {
      for (const category of list) {
        void category.Panel.preload?.().catch(() => {})
      }
    }
    // Safari has no requestIdleCallback.
    if ("requestIdleCallback" in window) {
      const handle = window.requestIdleCallback(preload, { timeout: 3000 })
      return () => window.cancelIdleCallback(handle)
    }
    const timer = setTimeout(preload, 1500)
    return () => clearTimeout(timer)
  })
}

/**
 * Leaving with unsaved edits is blocked however it is attempted, including the
 * browser's back button and the back gesture phones use to leave a section.
 */
function useBlockUnsavedNavigation() {
  const save = useSettingsSave()
  useBeforeLeave((event) => {
    if (!save.dirty() || event.defaultPrevented) return
    event.preventDefault()
    save.requestAttention()
  })
  createEffect(
    () => save.dirty(),
    (dirty) => {
      if (!dirty) return
      const block = (event: BeforeUnloadEvent) => event.preventDefault()
      window.addEventListener("beforeunload", block)
      return () => window.removeEventListener("beforeunload", block)
    },
  )
}

function SettingsDialogRoot(props: SettingsDialogProps) {
  const categories = useSettingsCategories()
  const open = () => props.section !== null && categories().length > 0
  // Holds the last section while the dialog animates closed.
  const visibleSection = createMemo<string | null>(
    (held) => props.section ?? held ?? null,
  )

  const save = useSettingsSave()
  useBlockUnsavedNavigation()
  // Mounted while closed too, so the panels are ready before it first opens.
  usePreloadSettingsPanels(categories)

  return (
    <Dialog
      open={open()}
      onOpenChange={(next, details) => {
        if (next) return
        // Closing with unsaved edits (Escape, outside click, the X) is
        // blocked; the save bar shakes to point at Save/Cancel instead.
        if (save.dirty()) {
          details.cancel()
          save.requestAttention()
          return
        }
        props.onClose()
      }}
    >
      {/* Opening lands focus on the sheet itself rather than the search
          field, so the first thing on screen is the section, not a focus
          ring. */}
      <DialogContent
        initialFocus="content"
        variant="secondary"
        disableZoom
        class={cn(
          "flex h-[min(780px,92vh)] w-[calc(100vw-2rem)] max-w-5xl gap-0 overflow-hidden bg-background p-0",
          "settings-sheet max-md:top-0 max-md:left-0 max-md:h-dvh max-md:max-h-none max-md:w-screen max-md:max-w-none max-md:translate-x-0 max-md:translate-y-0 max-md:rounded-none max-md:border-0",
        )}
      >
        <DialogTitle class="sr-only">{t("Settings")}</DialogTitle>
        <Show when={categories().length > 0}>
          <SettingsProviders categories={categories()}>
            <SettingsDialogContent
              categories={categories()}
              section={visibleSection()}
              onNavigate={props.onNavigate}
              onOpenSection={props.onOpenSection}
              onBack={props.onBack}
            />
          </SettingsProviders>
        </Show>
      </DialogContent>
    </Dialog>
  )
}

function SettingsProviders(props: {
  categories: SettingsCategory[]
  children?: JSX.Element
}) {
  return (
    <Show
      when={props.categories.some((category) => category.group === "admin")}
      fallback={props.children}
    >
      <AdminConfigProvider>{props.children}</AdminConfigProvider>
    </Show>
  )
}

function SettingsDialogContent(
  props: SettingsNavigation & {
    categories: SettingsCategory[]
    /** Requested section id; anything that is not a category means "none". */
    section: string | null
  },
) {
  const isMobile = useIsMobile()
  // A phone has room for the menu or a section, never both, so without a
  // section it shows the menu. Wider layouts always pair the sidebar with one.
  const active = createMemo(
    () =>
      props.categories.find((category) => category.id === props.section) ??
      (isMobile() ? null : (props.categories[0] ?? null)),
  )

  return (
    <Show
      when={active()}
      fallback={
        <SettingsOverview
          categories={props.categories}
          onOpenSection={props.onOpenSection}
        />
      }
    >
      {(category) => (
        <SettingsSectionView
          isMobile={isMobile()}
          categories={props.categories}
          active={category()}
          onNavigate={props.onNavigate}
          onBack={props.onBack}
        />
      )}
    </Show>
  )
}

const MOBILE_HEADER_TITLE_CLASS_NAME =
  "grid grid-cols-[2.75rem_minmax(0,1fr)_2.75rem] items-center"

/**
 * Title bar for the phone layout: one button, then the title centred. In a
 * section it gives way to the unsaved-changes banner while a form is dirty.
 * The overview has no forms, so it keeps a plain header; otherwise a save
 * that just finished would cover its title and close button.
 */
function SettingsMobileHeader(props: {
  title: string
  leading: JSX.Element
  saveBanner?: boolean
}) {
  const content = () => (
    <>
      <div class="grid place-items-center">{props.leading}</div>
      <h2 class="text-foreground truncate text-center text-lg font-semibold tracking-[var(--tracking-tight)]">
        {props.title}
      </h2>
    </>
  )
  return (
    <Show
      when={props.saveBanner}
      fallback={
        <header
          class={cn(
            "border-border bg-background h-13 shrink-0 border-b px-1",
            MOBILE_HEADER_TITLE_CLASS_NAME,
          )}
        >
          {content()}
        </header>
      }
    >
      <SettingsSaveHeader
        class="h-13 px-1"
        titleClassName={MOBILE_HEADER_TITLE_CLASS_NAME}
        bannerClassName="px-3"
        compact
      >
        {content()}
      </SettingsSaveHeader>
    </Show>
  )
}

/**
 * The phone's settings menu: search, the signed-in profile, then every section
 * grouped the way the sidebar groups them.
 */
function SettingsOverview(props: {
  categories: SettingsCategory[]
  onOpenSection: (section: string) => void
}) {
  const search = useSettingsSearch(() => props.categories)

  return (
    <div class="flex min-w-0 flex-1 flex-col">
      <SettingsMobileHeader
        title={t("Settings")}
        leading={
          <DialogClose
            aria-label={t("Close settings")}
            class={mobileSurfaceCloseButtonClassName}
          >
            <XIcon />
          </DialogClose>
        }
      />
      <div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-5 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
        <SettingsSearchField
          value={search.query()}
          onChange={search.setQuery}
        />
        <For each={search.groups()}>
          {(group) => {
            const profile = () =>
              group.items.find((item) => item.category.id === "profile")
            const rest = () =>
              group.items.filter((item) => item.category.id !== "profile")
            return (
              <section class="flex flex-col gap-4">
                <Show when={group.id !== "account"}>
                  <h3 class="text-foreground-faint -mb-2 px-1 pt-1 text-sm font-medium">
                    {group.label}
                  </h3>
                </Show>
                <Show when={profile()}>
                  {(item) => (
                    <List>
                      <SettingsOverviewProfileRow
                        hint={item().hint}
                        onOpen={() => props.onOpenSection(item().category.id)}
                      />
                    </List>
                  )}
                </Show>
                <Show when={rest().length > 0}>
                  <List>
                    <For each={rest()}>
                      {(item) => (
                        <ListItemButton
                          class="min-h-12 py-2"
                          onClick={() => props.onOpenSection(item.category.id)}
                        >
                          <item.category.icon class="text-foreground-muted size-4.5 shrink-0" />
                          <span class="flex min-w-0 flex-1 flex-col">
                            <span class="text-md truncate font-medium">
                              {item.category.label}
                            </span>
                            <Show when={item.hint}>
                              <span class="text-foreground-dim truncate text-sm">
                                {item.hint}
                              </span>
                            </Show>
                          </span>
                        </ListItemButton>
                      )}
                    </For>
                  </List>
                </Show>
              </section>
            )
          }}
        </For>
        <Show when={search.groups().length === 0}>
          <p class="text-foreground-faint px-1 text-sm">
            {t("No settings found.")}
          </p>
        </Show>
        <SettingsBuildInfo class="px-1" />
      </div>
    </div>
  )
}

function avatarTint(avatar: { bg: string; fg: string }) {
  return { background: avatar.bg, color: avatar.fg }
}

/** The profile section's row on the overview, shown as the account it edits. */
function SettingsOverviewProfileRow(props: {
  hint: string | null
  onOpen: () => void
}) {
  const chip = createMemo(() => userChipData(currentUser()))

  return (
    <ListItemButton class="min-h-16" onClick={() => props.onOpen()}>
      <Avatar
        size="lg"
        class="!size-10 shrink-0"
        style={avatarTint(chip().avatar)}
      >
        <Show when={chip().avatar.src}>
          {(src) => <AvatarImage src={src()} alt="" />}
        </Show>
        <AvatarFallback style={avatarTint(chip().avatar)} />
      </Avatar>
      <span class="flex min-w-0 flex-1 flex-col">
        <span class="text-md truncate font-semibold">{chip().name}</span>
        <span class="text-foreground-dim truncate text-sm">
          {props.hint ?? t("Edit profile")}
        </span>
      </span>
    </ListItemButton>
  )
}

function SettingsSectionView(props: {
  isMobile: boolean
  categories: SettingsCategory[]
  active: SettingsCategory
  onNavigate: (section: string) => void
  onBack: () => void
}) {
  const [scroller, setScroller] = createSignal<HTMLDivElement | null>(null)
  let scrollElement: HTMLDivElement | undefined
  onSettled(() => {
    setScroller(scrollElement ?? null)
  })
  const save = useSettingsSave()
  // Leaving a section unmounts its panel and would silently drop its edits,
  // so it gets the same unsaved-changes guard as closing.
  const guarded = (leave: () => void) => {
    if (save.dirty()) {
      save.requestAttention()
      return
    }
    leave()
  }
  const navigateTo = (sectionId: string) => {
    if (sectionId === props.active.id) return
    guarded(() => props.onNavigate(sectionId))
  }
  const search = useSettingsSearch(() => props.categories)
  const title = () => props.active.title ?? props.active.label
  // Sections share one scroller; a new one starts at its top rather than
  // wherever the last one was left.
  createEffect(
    () => props.active.id,
    () => {
      scrollElement?.scrollTo({ top: 0 })
    },
    { defer: true },
  )

  return (
    <SettingsSectionsProvider>
      {/* The build line sits under the scrolling menu, so a long menu can't
          push it out of view. */}
      <div class="border-border bg-surface hidden w-64 shrink-0 flex-col border-r md:flex">
        <ScrollArea
          render={(navProps) => <nav {...navProps} />}
          class="min-h-0 flex-1"
          viewportClass="flex flex-col gap-1 p-5"
        >
          {/* Level with the content pane's 57px header band, without its
            rule: the menu reads as one column under its own title. */}
          <div class="text-foreground -mx-5 -mt-5 mb-1 flex h-[57px] shrink-0 items-center px-7 text-lg leading-7 font-semibold tracking-[-0.01em]">
            {t("Settings")}
          </div>
          <SettingsSearchField
            value={search.query()}
            onChange={search.setQuery}
            class="mb-1"
            iconClassName="size-3.5"
          />
          <For each={search.groups()}>
            {(group) => (
              <div class="flex flex-col gap-0.5">
                {/* Both groups get a heading; the first one's "Settings" label
                    would only repeat the sidebar title. */}
                <div
                  class={cn(
                    "text-foreground-muted px-2.5 pb-1.5 text-2xs font-semibold tracking-[0.02em]",
                    group.id === "account" ? "pt-2" : "pt-6",
                  )}
                >
                  {group.id === "account" ? t("Personal") : group.label}
                </div>
                <For each={group.items}>
                  {(item) => {
                    const isActive = () => item.category.id === props.active.id
                    return (
                      <div class="flex flex-col">
                        <button
                          type="button"
                          onClick={() => navigateTo(item.category.id)}
                          class={cn(
                            "flex items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-sm transition-colors",
                            isActive()
                              ? "bg-surface-raised text-foreground [&>svg]:text-accent"
                              : "text-foreground-dim hover:text-foreground hover:bg-surface-raised/60",
                          )}
                        >
                          <item.category.icon class="size-4 shrink-0" />
                          <span class="flex min-w-0 flex-col">
                            <span class="truncate">{item.category.label}</span>
                            <Show when={item.hint}>
                              <span class="text-foreground-faint truncate text-xs">
                                {item.hint}
                              </span>
                            </Show>
                          </span>
                        </button>
                        {/* Searching filters the list down to what matched;
                            the subsections of one tab would only bury that. */}
                        <Show when={isActive() && !search.query().trim()}>
                          <SettingsSectionNav scroller={scroller()} />
                        </Show>
                      </div>
                    )
                  }}
                </For>
              </div>
            )}
          </For>
          <Show when={search.groups().length === 0}>
            <p class="text-foreground-faint px-2.5 pt-3 text-sm">
              {t("No settings found.")}
            </p>
          </Show>
        </ScrollArea>
        <SettingsBuildInfo class="border-border shrink-0 border-t px-7 py-3" />
      </div>

      {/* On a phone a section replaces the menu, so it pushes in over it. */}
      <div class="max-md:animate-in max-md:fade-in-0 max-md:slide-in-from-right-4 animation-duration-200 flex min-w-0 flex-1 flex-col motion-reduce:animate-none">
        {/* Discord-style title bar: the section name stays pinned while the
            panel below it scrolls, and turns into the save banner while
            edits are unsaved. A phone gets the way back to the menu in it;
            wider layouts have the sidebar for that and get the close button
            instead. */}
        <Show
          when={props.isMobile}
          fallback={
            <header class="border-border bg-background flex shrink-0 items-center justify-between gap-4 border-b px-10 py-3">
              <h2 class="text-foreground truncate text-xl leading-7 font-semibold tracking-[-0.015em]">
                {title()}
              </h2>
              {/* The clip viewer's quiet round close button, so every sheet
                  closes the same way. */}
              <DialogClose
                aria-label={t("Close settings")}
                class="text-foreground-dim hover:bg-surface-raised hover:text-foreground focus-visible:ring-ring grid size-8 shrink-0 place-items-center rounded-full transition-colors focus-visible:ring-2 focus-visible:outline-none"
              >
                <XIcon class="size-4.5" />
              </DialogClose>
            </header>
          }
        >
          <SettingsMobileHeader
            title={title()}
            saveBanner
            leading={
              <button
                type="button"
                aria-label={t("Go back")}
                class={mobileSurfaceCloseButtonClassName}
                onClick={() => guarded(props.onBack)}
              >
                <ArrowLeftIcon />
              </button>
            }
          />
        </Show>

        <ScrollArea
          class="flex-1"
          viewportRef={(element) => (scrollElement = element)}
          viewportClass="px-5 py-6 md:px-10 md:py-8 max-md:pb-[max(1.5rem,env(safe-area-inset-bottom))]"
        >
          {/* Keyed so each section fades in rather than snapping over the
              last one. */}
          <Show when={props.active} keyed>
            {(category) => (
              <div class="animate-in fade-in-0 animation-duration-[var(--duration-base)] motion-reduce:animate-none">
                <Errored fallback={panelErrorFallback}>
                  <Loading fallback={<LoadingState variant="panel" />}>
                    <category.Panel />
                  </Loading>
                </Errored>
              </div>
            )}
          </Show>
        </ScrollArea>
        <Show when={!props.isMobile}>
          <SettingsSaveFooter />
        </Show>
      </div>
    </SettingsSectionsProvider>
  )
}

// A panel whose data failed to load says so in place, so the dialog and
// its menu stay usable.
function panelErrorFallback(error: () => unknown) {
  return (
    <Callout tone="destructive">
      {errorMessage(error(), t("Couldn't load settings"))}
    </Callout>
  )
}

/** The settings search query and what it matches, grouped as the nav groups. */
function useSettingsSearch(categories: Accessor<SettingsCategory[]>) {
  const [query, setQuery] = createSignal("")
  const groups = createMemo(() => {
    const matches = searchSettingsCategories(categories(), query())
    return SETTINGS_GROUPS.map((group) => ({
      ...group,
      items: matches.filter((match) => match.category.group === group.id),
    })).filter((group) => group.items.length > 0)
  })
  return { query, setQuery, groups }
}

function SettingsSearchField(props: {
  value: string
  onChange: (value: string) => void
  class?: string
  iconClassName?: string
}) {
  return (
    <InputGroup class={props.class}>
      <InputGroupAddon>
        <SearchIcon class={props.iconClassName} />
      </InputGroupAddon>
      <InputGroupInput
        type="search"
        value={props.value}
        onInput={(event) => props.onChange(event.currentTarget.value)}
        placeholder={t("Search settings")}
        aria-label={t("Search settings")}
        class="[&::-webkit-search-cancel-button]:appearance-none"
      />
    </InputGroup>
  )
}
