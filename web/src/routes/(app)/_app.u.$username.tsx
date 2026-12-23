import { useLocation, useNavigate, type RouteProps } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, Errored, Loading, Show } from "solid-js"

import {
  RouteErrorState,
  RouteNotFoundState,
} from "@/components/feedback/route-state"
import { BlockedGate } from "@/components/routes/profile/blocked-gate"
import { ProfileIdentity } from "@/components/routes/profile/profile-identity"
import { ProfileIdentitySkeleton } from "@/components/routes/profile/profile-identity-skeleton"
import {
  activeProfileTabLabel,
  ProfileTabsNav,
} from "@/components/routes/profile/profile-tabs-nav"
import { t } from "@/i18n"
import { isHttpNotFound } from "@/lib/http-not-found"
import { usePageTitle } from "@/lib/page-title"
import {
  getUserProfile,
  getUserProfileViewer,
  setProfileViewerInCache,
} from "@/lib/user-queries"
import { AppMain } from "@/ui/components/app-shell"

/**
 * `/u/:username`: a profile's layout; `props.children` is the active tab.
 * The identity, tabs and tab sit in `AppMain class="!px-0 !pt-0"`, with
 * `BlockedGate` over them for a blocked user; a 404 shows "User not found" /
 * "This user doesn't exist." in a panel, any other failure the error state.
 */
export default function UserProfileLayout(props: RouteProps<"/u/:username">) {
  return (
    <AppMain class="!px-0 !pt-0">
      <Errored fallback={profileFailure}>
        <Loading
          // A new username is a new profile: drop the previous one instead of
          // showing it while the next loads.
          on={props.params.username}
          fallback={<ProfileLayoutSkeleton username={props.params.username} />}
        >
          <ProfileLayoutBody username={props.params.username}>
            {props.children}
          </ProfileLayoutBody>
        </Loading>
      </Errored>
    </AppMain>
  )
}

function ProfileLayoutSkeleton(props: { username: string }) {
  return (
    <>
      <ProfileIdentitySkeleton />
      <div class="px-[var(--app-content-padding)]">
        <ProfileTabsNav username={props.username} />
      </div>
    </>
  )
}

function ProfileLayoutBody(props: {
  username: string
  children?: JSX.Element
}) {
  const navigate = useNavigate()
  const baseProfile = createMemo(() => getUserProfile(props.username))
  const relationship = createMemo(() => getUserProfileViewer(props.username))
  const viewer = () => relationship().viewer
  // The relationship read can carry fresher counts than the profile read.
  const profile = createMemo(() => {
    const base = baseProfile()
    return { ...base, counts: relationship().counts ?? base.counts }
  })
  const location = useLocation()
  usePageTitle(
    () =>
      `${activeProfileTabLabel(location.pathname, props.username)} · ${profile().user.username}`,
  )
  // Reset the reveal gate on navigation between profiles.
  const [gate, setGate] = createSignal(() => ({
    username: props.username,
    revealed: false,
  }))
  const revealed = () => gate().username === props.username && gate().revealed
  const reveal = () => setGate({ username: props.username, revealed: true })
  const gated = () => {
    const relation = viewer()
    return !!relation && !relation.isSelf && relation.isBlocked && !revealed()
  }

  return (
    <>
      <div
        aria-hidden={gated() ? "true" : undefined}
        class={gated() ? "pointer-events-none select-none" : undefined}
      >
        <ProfileIdentity
          profile={profile()}
          viewer={viewer()}
          onViewerChange={(next) => {
            // Blocking from the open profile shouldn't cover it at once.
            if (next.isBlocked) reveal()
            setProfileViewerInCache(props.username, next, relationship().counts)
          }}
        />

        <div class="px-[var(--app-content-padding)]">
          <ProfileTabsNav username={props.username} counts={profile().counts} />
          {props.children}
        </div>
      </div>

      <BlockedGate
        open={gated()}
        handle={props.username}
        onReveal={reveal}
        onCancel={() => navigate("/")}
      />
    </>
  )
}

/**
 * The profile's not-found or error state. The wrapper puts back the top and
 * side padding this layout's `AppMain` drops.
 */
function profileFailure(error: () => unknown, reset: () => void) {
  return (
    <div class="h-full px-[var(--app-content-padding)] pt-[var(--app-content-padding)]">
      <Show
        when={isHttpNotFound(error())}
        fallback={
          <RouteErrorState error={error()} reset={reset} variant="panel" />
        }
      >
        <RouteNotFoundState
          variant="panel"
          title={t("User not found")}
          description={t("This user doesn't exist.")}
        />
      </Show>
    </div>
  )
}
