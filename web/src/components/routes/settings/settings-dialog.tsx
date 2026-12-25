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
import { useSignOut } from "@/lib/auth-flow"
import { errorMessage } from "@/lib/error-message"
import { usePageTitle } from "@/lib/page-title"
import { currentUser } from "@/lib/session"
import { userChipData } from "@/lib/user-display"
import { PersonAvatar } from "@/ui/components/avatar"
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
  InputGroupButton,
  InputGroupInput,
} from "@/ui/components/input-group"
import { List, ListItemButton } from "@/ui/components/list"
import { LoadingState } from "@/ui/components/loading-state"
import { ScrollArea } from "@/ui/components/scroll-area"
import { useBeforeUnload } from "@/ui/hooks/use-event-listener"
import { useIsMobile } from "@/ui/hooks/use-mobile"
import {
  ArrowLeftIcon,
  ChevronDownIcon,
  LogOutIcon,
  SearchIcon,
  SearchXIcon,
  XIcon,
} from "@/ui/icons"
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
 * The category a section id opens, if any. A phone has room for the menu or a
 * section, never both, so without a section it shows the menu (null). Wider
 * layouts always pair the sidebar with one.
 */
function findCategory(
  categories: SettingsCategory[],
  section: string | null,
  isMobile: boolean,
): SettingsCategory | null {
  return (
    categories.find((category) => category.id === section) ??
    (isMobile ? null : (categories[0] ?? null))
  )
}

function SettingsDialogRoot(props: SettingsDialogProps) {
  const categories = useSettingsCategories()
  const isMobile = useIsMobile()
  const open = () => props.section !== null && categories().length > 0
  usePageTitle(() => {
    if (!open()) return null
    const category = findCategory(categories(), props.section, isMobile())
    return category
      ? `${category.title ?? category.label} · ${t("Settings")}`
      : t("Settings")
  }, "settings")
  // Holds the last section while the dialog animates closed.
  const visibleSection = createMemo<string | null>(
    (held) => props.section ?? held ?? null,
  )

  const save = useSettingsSave()
  useBeforeLeave((event) => {
    if (!event.defaultPrevented && !save.canLeave()) event.preventDefault()
  })
  useBeforeUnload(save.dirty)
  // Mounted while closed too, so the panels are ready before it first opens.
  usePreloadSettingsPanels(categories)

  return (
    <Dialog
      open={open()}
      onOpenChange={(next, details) => {
        if (next) return
        if (save.canLeave()) props.onClose()
        else details.cancel()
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
          "flex h-[min(900px,calc(100dvh-3rem))] w-[calc(100vw-2rem)] max-w-[76rem] rounded-xl gap-0 overflow-clip bg-background p-0",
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
  const active = createMemo(() =>
    findCategory(props.categories, props.section, isMobile()),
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
      <SettingsSaveHeader titleClassName={MOBILE_HEADER_TITLE_CLASS_NAME}>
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
      <div class="shrink-0 p-4 pb-2">
        <SettingsSearchField
          value={search.query()}
          onChange={search.setQuery}
        />
      </div>
      <div class="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto overscroll-contain px-4 pt-2 pb-[max(1.25rem,env(safe-area-inset-bottom))]">
        <Show when={search.profile()}>
          {(item) => (
            <List>
              <ListItemButton
                class="min-h-16"
                onClick={() => props.onOpenSection("profile")}
              >
                <SettingsProfile hint={item().hint} />
              </ListItemButton>
            </List>
          )}
        </Show>
        <For each={search.groups()}>
          {(group) => (
            <section class="flex shrink-0 flex-col gap-2">
              <h3 class="text-foreground-dim px-1 text-sm font-semibold">
                {group.label}
              </h3>
              <List>
                <For each={group.items}>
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
            </section>
          )}
        </For>
        <Show when={search.empty()}>
          <EmptySearch />
        </Show>
        <List>
          <li>
            <SettingsSignOutButton
              class={cn(
                "text-md text-danger flex min-h-12 w-full items-center gap-3 px-3.5 py-2 text-left font-medium outline-none",
                "hover:bg-danger-soft focus-visible:ring-ring transition-colors focus-visible:ring-2 focus-visible:ring-inset",
                "disabled:opacity-60",
              )}
            />
          </li>
        </List>
        <SettingsBuildInfo class="px-1" />
      </div>
    </div>
  )
}

function SettingsProfile(props: { hint: string | null }) {
  const chip = createMemo(() => userChipData(currentUser()))

  return (
    <>
      <PersonAvatar
        size="lg"
        class="!size-10 shrink-0"
        avatar={chip().avatar}
      />
      <span class="flex min-w-0 flex-1 flex-col gap-0.5">
        <span class="text-foreground text-md truncate font-semibold">
          {chip().name}
        </span>
        <span class="text-foreground-dim truncate text-sm font-medium">
          {props.hint ?? t("Edit profile")}
        </span>
      </span>
    </>
  )
}

/**
 * Ends the session from the settings menu. Unsaved changes hold it back the
 * way they hold back closing: signing out first would leave the dialog open
 * on a session that is already gone, with the redirect blocked.
 */
function SettingsSignOutButton(props: { class: string }) {
  const save = useSettingsSave()
  const signOut = useSignOut()
  const [pending, setPending] = createSignal(false)

  return (
    <button
      type="button"
      disabled={pending()}
      class={props.class}
      onClick={async () => {
        if (pending() || !save.canLeave()) return
        setPending(true)
        try {
          await signOut()
        } finally {
          setPending(false)
        }
      }}
    >
      <LogOutIcon class="size-4.5 shrink-0" />
      {t("Sign out")}
    </button>
  )
}

const navButtonClass = cn(
  "flex min-h-9 shrink-0 items-center gap-3 rounded-lg px-3 py-2 text-left text-base font-medium transition-colors",
  "text-foreground-muted hover:bg-surface-raised hover:text-foreground focus-visible:ring-ring focus-visible:ring-2 focus-visible:outline-none",
  "aria-[current=page]:bg-input aria-[current=page]:text-foreground aria-[current=page]:[&>svg:first-child]:text-accent",
)

function SettingsSectionView(props: {
  isMobile: boolean
  categories: SettingsCategory[]
  active: SettingsCategory
  onNavigate: (section: string) => void
  onBack: () => void
}) {
  const [scroller, setScroller] = createSignal<HTMLDivElement | null>(null, {
    ownedWrite: true,
  })
  const save = useSettingsSave()
  const navigateTo = (sectionId: string) => {
    if (sectionId !== props.active.id && save.canLeave())
      props.onNavigate(sectionId)
  }
  const search = useSettingsSearch(() => props.categories)
  const title = () => props.active.title ?? props.active.label
  let menu: HTMLDivElement | undefined
  // On a direct link or after clearing a search, reveal the selected item
  // without moving the panel, the dialog or the page behind it.
  createEffect(
    () => [props.active.id, search.query()] as const,
    () => {
      const current = menu?.querySelector('[aria-current="page"]')
      if (!current || !menu) return
      const item = current.getBoundingClientRect()
      const bounds = menu.getBoundingClientRect()
      if (item.top < bounds.top || item.bottom > bounds.bottom) {
        menu.scrollTop += item.top - bounds.top - menu.clientHeight / 3
      }
    },
  )
  // Sections share one scroller; a new one starts at its top rather than
  // wherever the last one was left.
  createEffect(
    () => props.active.id,
    () => {
      scroller()?.scrollTo({ top: 0 })
    },
    { defer: true },
  )

  return (
    <SettingsSectionsProvider>
      {/* Keep the build version visible below the scrolling menu. */}
      <div class="border-border bg-surface hidden min-h-0 w-60 shrink-0 flex-col border-r md:flex lg:w-72">
        {/* As tall as the section header, so the search field and the
            section title share a line. */}
        <div class="flex h-14 shrink-0 items-center px-4">
          <SettingsSearchField
            value={search.query()}
            onChange={search.setQuery}
          />
        </div>
        <ScrollArea
          render={(navProps) => (
            <nav aria-label={t("Settings")} {...navProps} />
          )}
          class="peer min-h-0 flex-1"
          viewportRef={(element) => (menu = element)}
          viewportClass="flex flex-col gap-5 overscroll-contain px-3 pt-1 pb-4"
        >
          <Show when={search.profile()}>
            {(item) => (
              <button
                type="button"
                aria-current={
                  props.active.id === "profile" ? "page" : undefined
                }
                onClick={() => navigateTo("profile")}
                class={cn(navButtonClass, "py-2.5")}
              >
                <SettingsProfile hint={item().hint} />
              </button>
            )}
          </Show>
          <For each={search.groups()}>
            {(group) => (
              <div class="flex shrink-0 flex-col gap-0.5">
                <h3 class="text-foreground-dim px-3 pb-1.5 text-xs font-semibold">
                  {group.label}
                </h3>
                <For each={group.items}>
                  {(item) => {
                    const isActive = () => item.category.id === props.active.id
                    return (
                      <div class="group/category flex flex-col">
                        <button
                          type="button"
                          onClick={() => navigateTo(item.category.id)}
                          aria-current={isActive() ? "page" : undefined}
                          class={navButtonClass}
                        >
                          <item.category.icon class="size-4.5 shrink-0" />
                          <span class="flex min-w-0 flex-col">
                            <span class="truncate">{item.category.label}</span>
                            <Show when={item.hint}>
                              <span class="text-foreground-faint truncate text-xs">
                                {item.hint}
                              </span>
                            </Show>
                          </span>
                          <ChevronDownIcon class="ml-auto hidden size-4 shrink-0 group-has-[[data-settings-jumps]]/category:block" />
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
          <Show when={search.empty()}>
            <EmptySearch />
          </Show>
        </ScrollArea>
        {/* The line marks where a menu too long for the window is cut off. */}
        <SettingsBuildInfo class="text-foreground-faint peer-data-overflow-y:border-border shrink-0 border-t border-transparent px-6 pt-3 pb-4" />
      </div>

      {/* On a phone a section replaces the menu, so it pushes in over it. */}
      <div class="max-md:animate-in max-md:fade-in-0 max-md:slide-in-from-right-4 animation-duration-200 flex min-h-0 min-w-0 flex-1 flex-col overflow-clip motion-reduce:animate-none">
        <Show
          when={props.isMobile}
          fallback={
            <header class="border-border bg-background flex h-14 shrink-0 items-center justify-between gap-4 border-b pr-4 pl-6 lg:pl-10">
              {/* The description shares the title's row, so the header stays
                  one slim line. Below lg there is no room for it. */}
              <div class="flex min-w-0 items-baseline gap-3">
                <h2 class="text-foreground max-w-full shrink-0 truncate text-lg leading-6 font-semibold tracking-[var(--tracking-tight)]">
                  {title()}
                </h2>
                <span
                  aria-hidden="true"
                  class="bg-border hidden h-4 w-px shrink-0 self-center lg:block"
                />
                <p
                  title={props.active.description}
                  class="text-foreground-dim hidden min-w-0 truncate text-sm lg:block"
                >
                  {props.active.description}
                </p>
              </div>
              <DialogClose
                aria-label={t("Close settings")}
                class="text-foreground-dim hover:bg-surface-raised hover:text-foreground focus-visible:ring-ring grid size-9 shrink-0 place-items-center rounded-full transition-colors focus-visible:ring-2 focus-visible:outline-none"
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
                onClick={() => {
                  if (save.canLeave()) props.onBack()
                }}
              >
                <ArrowLeftIcon />
              </button>
            }
          />
        </Show>

        <ScrollArea
          class="flex-1"
          viewportRef={setScroller}
          viewportClass="overscroll-contain px-4 py-5 md:px-6 md:pt-6 md:pb-7 lg:px-10 lg:pb-8 max-md:pb-[max(1.5rem,env(safe-area-inset-bottom))]"
        >
          {/* Keyed so each section fades in rather than snapping over the
              last one. */}
          <Show when={props.active} keyed>
            {(category) => (
              <div class="animate-in fade-in-0 animation-duration-[var(--duration-base)] @container/panel motion-reduce:animate-none">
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
  const matches = createMemo(() =>
    searchSettingsCategories(categories(), query()),
  )
  const profile = () =>
    matches().find((match) => match.category.id === "profile")
  const groups = createMemo(() => {
    return SETTINGS_GROUPS.map((group) => ({
      ...group,
      items: matches().filter(
        (match) =>
          match.category.group === group.id && match.category.id !== "profile",
      ),
    })).filter((group) => group.items.length > 0)
  })
  return { query, setQuery, profile, groups, empty: () => !matches().length }
}

function EmptySearch() {
  return (
    <div
      role="status"
      class="text-foreground-dim flex flex-col items-center gap-3 px-3 py-8 text-center text-sm"
    >
      <SearchXIcon class="size-6" />
      {t("No settings found.")}
    </div>
  )
}

function SettingsSearchField(props: {
  value: string
  onChange: (value: string) => void
}) {
  let input: HTMLInputElement | undefined
  return (
    <InputGroup class="sm:h-9">
      <InputGroupAddon>
        <SearchIcon class="size-4" />
      </InputGroupAddon>
      <InputGroupInput
        ref={(element) => (input = element)}
        type="search"
        value={props.value}
        onInput={(event) => props.onChange(event.currentTarget.value)}
        placeholder={t("Search settings")}
        aria-label={t("Search settings")}
        class="[&::-webkit-search-cancel-button]:appearance-none"
      />
      <Show when={props.value}>
        <InputGroupAddon align="inline-end">
          <InputGroupButton
            size="icon-sm"
            aria-label={t("Clear search")}
            onClick={() => {
              input?.focus()
              props.onChange("")
            }}
          >
            <XIcon class="size-4" />
          </InputGroupButton>
        </InputGroupAddon>
      </Show>
    </InputGroup>
  )
}
