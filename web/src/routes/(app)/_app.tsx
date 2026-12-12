import {
  useLocation,
  useMatch,
  useNavigate,
  useSearchParams,
} from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, onSettled } from "solid-js"

import { parseAppSearch } from "@/lib/app-search"
import { useOpenClipDialog } from "@/lib/clip-navigation"
import { hasDesktopSlot } from "@/lib/desktop"
import { useRouteSearch } from "@/lib/route-search"
import { currentSession } from "@/lib/session"
import {
  SETTINGS_OVERVIEW,
  settingsAddress,
  settingsOverPage,
  settingsPageFromSplat,
  settingsState,
} from "@/lib/settings-location"
import { AppShell } from "@/ui/components/app-shell"

import {
  AppChrome,
  AppProviders,
  AppShellExtras,
  ClipViewerSlot,
  SettingsDialogSlot,
  UploadEditorHost,
  useUploadEditorOpen,
  WelcomeDialogSlot,
} from "../layout-slots"
import { RouteBoundary } from "../route-boundary"

/**
 * The `(app)` layout: the shell (sidebar, header, bottom nav, upload flow)
 * around every browsing page, plus the overlays any page can open: the clip
 * viewer (`?clip=`), the settings dialog, and the welcome prompt
 * (`?welcome=true`). Its guard (`browseGate`, in router.tsx) mirrors the
 * server's "require sign-in to browse".
 */
export default function AppLayout(props: { children?: JSX.Element }) {
  const location = useLocation()
  const navigate = useNavigate()
  const [, setSearchParams] = useSearchParams()
  const search = useRouteSearch(parseAppSearch)
  const signedIn = () => currentSession() !== null

  // Settings opened over a page keeps its page in the history state; a
  // settings address visited as such names it in the path.
  const settingsMatch = useMatch(() => "/settings/*rest")
  const overPage = createMemo(() => settingsState(location))
  const settingsAtAddress = createMemo(() => {
    const match = settingsMatch()
    return match ? settingsPageFromSplat(match.params.rest) : null
  })
  const onSettingsAddress = () =>
    overPage().settingsPage === undefined && settingsAtAddress() !== null
  const settings = () => overPage().settingsPage ?? settingsAtAddress() ?? null

  const closeClipViewer = () => {
    setSearchParams({ clip: undefined }, { replace: true })
  }

  // Stepping to a neighbour replaces the entry and moves the masked address
  // to that clip's permalink.
  const openClipDialog = useOpenClipDialog()
  const showClip = (clipId: string, gameSlug: string | null) => {
    openClipDialog(clipId, gameSlug, { replace: true })
  }

  // Over a page, dropping the settings state and the mask leaves that page at
  // the address it had before settings opened. A settings address has no
  // earlier page, so it closes onto the home feed it shows.
  const closeSettings = () => {
    if (onSettingsAddress()) {
      navigate("/", { replace: true, scroll: false })
      return
    }
    navigate(location.pathname + location.search + location.hash, {
      replace: true,
      scroll: false,
      resolve: false,
    })
  }

  const showSettingsPage = (
    page: string,
    options: { replace?: boolean; fromOverview?: boolean } = {},
  ) => {
    const replace = options.replace ?? false
    // On a settings address the address is what names the page.
    if (onSettingsAddress()) {
      navigate(settingsAddress(page), {
        state: options.fromOverview
          ? { settingsFromOverview: true }
          : undefined,
        replace,
        scroll: false,
      })
      return
    }
    const [href, navigateOptions] = settingsOverPage(
      location,
      page,
      options.fromOverview,
    )
    navigate(href, { ...navigateOptions, replace })
  }

  const navigateSettings = (page: string) =>
    showSettingsPage(page, { replace: true })

  // The tray and the sidebar can request navigation. The event carries no
  // data and never calls into the native client.
  onSettled(() => {
    if (!hasDesktopSlot("settings")) return
    const open = (event: Event) => {
      if (currentSession()?.user.status !== "active") return
      event.preventDefault()
      if (settings() !== "desktop")
        showSettingsPage("desktop", { replace: settings() !== null })
    }
    window.addEventListener("alloy:open-settings", open)
    return () => window.removeEventListener("alloy:open-settings", open)
  })

  // The phone overview opens a section as its own history entry, marked so
  // the way back can pop it. The same entry is what lets the browser's back
  // gesture return to the overview.
  const openSettingsSection = (page: string) =>
    showSettingsPage(page, { fromOverview: true })

  const settingsBack = () => {
    if (overPage().settingsFromOverview) {
      window.history.back()
      return
    }
    // Opened straight on a section (a link, a reload from elsewhere): there
    // is no overview entry to pop, so this entry becomes the overview.
    navigateSettings(SETTINGS_OVERVIEW)
  }

  const closeWelcome = () => {
    setSearchParams({ welcome: undefined }, { replace: true })
  }

  return (
    <AppProviders>
      <AppShellContent session={signedIn()}>{props.children}</AppShellContent>
      <ClipViewerSlot
        clipId={search().clip ?? null}
        onClose={closeClipViewer}
        onNavigate={showClip}
      />
      <SettingsDialogSlot
        section={signedIn() ? settings() : null}
        onNavigate={navigateSettings}
        onOpenSection={openSettingsSection}
        onBack={settingsBack}
        onClose={closeSettings}
      />
      <WelcomeDialogSlot
        open={signedIn() && search().welcome === true}
        onClose={closeWelcome}
      />
    </AppProviders>
  )
}

function AppShellContent(props: { session: boolean; children?: JSX.Element }) {
  const location = useLocation()
  const uploadEditorOpen = useUploadEditorOpen()
  // The library editor (`/library/clips/:clipId`) takes the whole page.
  const libraryEditorOpen = () =>
    location.pathname.startsWith("/library/clips/")
  const editorOpen = () => libraryEditorOpen() || uploadEditorOpen()

  return (
    <AppShell>
      <AppChrome uploads={props.session && !editorOpen()} />
      <UploadEditorHost>
        <RouteBoundary variant="panel" inShell>
          {props.children}
        </RouteBoundary>
      </UploadEditorHost>
      <AppShellExtras session={props.session} />
    </AppShell>
  )
}
