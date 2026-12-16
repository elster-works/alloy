import type { JSX } from "@solidjs/web"
import {
  createEffect,
  createMemo,
  Errored,
  lazy,
  Loading,
  onSettled,
  Show,
  type Accessor,
} from "solid-js"

import { HomeHeader } from "@/components/layout/home-header"
import { HomeSidebar } from "@/components/layout/home-sidebar"
import { MobileBottomNav } from "@/components/layout/mobile-bottom-nav"
import { loadLibraryEditorPage } from "@/components/routes/library/load-library-editor-page"
import { appSearch } from "@/components/search/app-search"
import {
  useWebUploadActionContext,
  UploadFlowProvider,
} from "@/components/upload/upload-flow-controls"
import { hasAnyPermission } from "@/lib/auth-access"
import { getClip } from "@/lib/clip-queries"
import { animateWithMotionTokens } from "@/ui/lib/motion"

/**
 * The feature components the `(app)` layout places around and over its
 * pages. Only that layout imports this module, so the shell, the upload flow
 * and the dialogs load with it and not with the sign-in pages; the dialogs
 * themselves load on first open.
 */

export function AppProviders(props: { children: JSX.Element }) {
  // Don't carry the header or library query across sign-outs.
  onSettled(() => appSearch.reset)
  return <UploadFlowProvider>{props.children}</UploadFlowProvider>
}

/**
 * The shell's navigation: `HomeSidebar` and `HomeHeader`
 * (components/layout). `uploads` shows the header's upload button.
 */
export function AppChrome(props: { uploads: boolean }) {
  return (
    <>
      <HomeSidebar />
      <HomeHeader uploads={props.uploads} />
    </>
  )
}

const UploadFlow = lazy(() =>
  import("@/components/upload/upload-flow").then((m) => ({
    default: m.UploadFlow,
  })),
)

/**
 * The shell's floating parts after the page: `UploadFlow`
 * (components/upload/upload-flow) and `MobileBottomNav`
 * (components/layout/mobile-bottom-nav, which takes `session`).
 */
export function AppShellExtras(props: { session: boolean }) {
  return (
    <>
      {/* The upload queue reads the clip queue, which needs one of these. */}
      <Show
        when={
          props.session &&
          hasAnyPermission(["clips:read", "clips:upload_draft"])
        }
      >
        <Loading fallback={null}>
          <UploadFlow />
        </Loading>
      </Show>
      <MobileBottomNav session={props.session} />
    </>
  )
}

/**
 * Whether the upload editor covers the page. Called inside `AppProviders`.
 */
export function useUploadEditorOpen(): Accessor<boolean> {
  const uploadAction = useWebUploadActionContext()
  return () => uploadAction.selected !== null
}

/**
 * Hosts the page under the upload editor: renders the (lazy) editor before
 * the page while an upload is selected, keeps the page mounted but hidden
 * under it (so it keeps its scroll position and state), and fades the page
 * back in when the editor closes.
 */
export function UploadEditorHost(props: { children: JSX.Element }) {
  const uploadAction = useWebUploadActionContext()
  const editorOpen = createMemo(() => uploadAction.selected !== null)

  // The page comes back exactly as it was left when the editor closes; fade
  // it in rather than snapping it over the editor's last frame.
  createEffect(editorOpen, (open, wasOpen) => {
    if (open || !wasOpen) return
    // The shell's own main region: the grid places pages by this slot, so
    // every page under the outlet renders one as a direct child.
    const main = document.querySelector<HTMLElement>(
      '[data-slot="app-shell"] [data-slot="app-main"]',
    )
    if (main) animateWithMotionTokens(main, { opacity: [0, 1] })
  })

  return (
    <>
      {/* Before the page, so the skip link's #app-main lookup finds the
          editor while both exist. The pick waits for the editor's chunk, so
          this boundary's fallback is not normally seen. */}
      <Show when={editorOpen()}>
        <Errored fallback={null}>
          <Loading fallback={null}>
            <LibraryEditorPage uploadAction={uploadAction} />
          </Loading>
        </Errored>
      </Show>
      {/* Hidden rather than unmounted under the editor, so the page keeps
          its scroll position and state. `contents` keeps the page's main
          region a grid item of the shell. */}
      <div style={{ display: editorOpen() ? "none" : "contents" }}>
        {props.children}
      </div>
    </>
  )
}

const LibraryEditorPage = lazy(loadLibraryEditorPage)

/**
 * The clip viewer over any `(app)` page, opened by `?clip=<id>`:
 * `ClipViewerDialog` (components/clip/clip-viewer-dialog).
 */
export function ClipViewerSlot(props: {
  clipId: string | null
  onClose: () => void
  onNavigate: (clipId: string, gameSlug: string | null) => void
}) {
  // Loaded on first open, then kept so it can animate out and keep its
  // place between clips. Neither its loading nor a failure to load touches
  // the page.
  const opened = createMemo<boolean>(
    (was) => was === true || props.clipId !== null,
  )
  // The clip's read starts with the viewer's code, not after it; the viewer
  // reports a failure.
  createEffect(
    () => props.clipId,
    (clipId) => {
      if (clipId) getClip(clipId).catch(() => undefined)
    },
  )
  return (
    <Show when={opened()}>
      <Errored fallback={null}>
        <Loading fallback={null}>
          <ClipViewerDialog
            clipId={props.clipId}
            onClose={props.onClose}
            onNavigate={props.onNavigate}
          />
        </Loading>
      </Errored>
    </Show>
  )
}

const ClipViewerDialog = lazy(() =>
  import("@/components/clip/clip-viewer-dialog").then((module) => ({
    default: module.ClipViewerDialog,
  })),
)

/**
 * The settings dialog: `SettingsDialog`
 * (components/routes/settings/settings-dialog). `section` is the open page
 * (`SETTINGS_OVERVIEW` for the menu) or null when closed.
 */
export function SettingsDialogSlot(props: {
  section: string | null
  onNavigate: (page: string) => void
  onOpenSection: (page: string) => void
  onBack: () => void
  onClose: () => void
}) {
  // Loaded on first open, then kept so it can animate out. A failure to load
  // leaves the page underneath usable.
  const opened = createMemo<boolean>(
    (was) => was === true || props.section !== null,
  )
  return (
    <Show when={opened()}>
      <Errored fallback={null}>
        <Loading fallback={null}>
          <SettingsDialog {...props} />
        </Loading>
      </Errored>
    </Show>
  )
}

const SettingsDialog = lazy(() =>
  import("@/components/routes/settings/settings-dialog").then((module) => ({
    default: module.SettingsDialog,
  })),
)

/**
 * The profile setup prompt after sign-up (`?welcome=true`):
 * `WelcomeProfileDialog` (components/auth/welcome-profile-dialog).
 */
export function WelcomeDialogSlot(props: {
  open: boolean
  onClose: () => void
}) {
  // Loaded on first open, then kept so it can animate out. The prompt is
  // optional, so neither its loading nor a failure to load touches the page.
  const opened = createMemo<boolean>((was) => was === true || props.open)
  return (
    <Show when={opened()}>
      <Errored fallback={null}>
        <Loading fallback={null}>
          <WelcomeProfileDialog open={props.open} onClose={props.onClose} />
        </Loading>
      </Errored>
    </Show>
  )
}

const WelcomeProfileDialog = lazy(() =>
  import("@/components/auth/welcome-profile-dialog").then((module) => ({
    default: module.WelcomeProfileDialog,
  })),
)
