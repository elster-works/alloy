import {
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onSettled,
  Show,
} from "solid-js"

import { apiUrl } from "@/api/client"
import type { Permission } from "@/api/schema.gen"
import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { t } from "@/i18n"
import {
  deviceRequestSearch,
  isConsentDocument,
  parseDeviceRequest,
} from "@/lib/device-authorize"
import {
  hasPermissionInList,
  isAdminPermission,
  permissionDescription,
  permissionLabel,
} from "@/lib/permissions"
import { publicConfig } from "@/lib/public-config"
import { useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { userAvatar } from "@/lib/user-display"
import { TintedAvatar } from "@/ui/components/avatar"
import { Button } from "@/ui/components/button"
import { Switch } from "@/ui/components/switch"
import { buttonVariants } from "@/ui/lib/button-variants"
import { cn } from "@/ui/lib/utils"

function ConsentPermissionRow(props: {
  permission: Permission
  checked: boolean
  lockedReason?: string
  onToggle: (permission: Permission, checked: boolean) => void
}) {
  const switchId = createUniqueId()
  const descId = createUniqueId()
  const blocked = () => props.lockedReason !== undefined

  return (
    <div class="flex items-start justify-between gap-4">
      <label
        for={switchId}
        class={cn(
          "min-w-0 flex-1 select-none",
          blocked() ? "cursor-default opacity-60" : "cursor-pointer",
        )}
      >
        <span class="text-foreground block text-sm leading-5 font-semibold">
          {permissionLabel(props.permission)}
        </span>
        <span
          id={descId}
          class="text-foreground-muted mt-0.5 block text-xs leading-relaxed"
        >
          {props.lockedReason ?? permissionDescription(props.permission)}
        </span>
      </label>
      <Switch
        id={switchId}
        name="permission"
        value={props.permission}
        checked={props.checked}
        disabled={blocked()}
        aria-describedby={descId}
        onCheckedChange={(next) => props.onToggle(props.permission, next)}
        class="mt-0.5 shrink-0 not-data-disabled:cursor-pointer"
      />
    </div>
  )
}

export default function DeviceAuthorizePage() {
  const request = useRouteSearch(parseDeviceRequest)
  // Signing in (including linking an account) can navigate here inside
  // a /login document. Reload only the sanitized handoff before showing it.
  if (!isConsentDocument && request()) {
    onSettled(() => {
      const params = request()
      if (params)
        window.location.replace(
          "/device/authorize?" + deviceRequestSearch(params),
        )
    })
    return null
  }

  const host = typeof window !== "undefined" ? window.location.host : ""
  const manyPermissions = () => (request()?.permissions.length ?? 0) > 4

  return (
    <AuthPageFrame
      splash={publicConfig().loginSplash}
      size={manyPermissions() ? "wide" : "roomy"}
    >
      <Show
        when={request()}
        fallback={
          <div>
            <h1 class="text-foreground text-xl font-semibold tracking-tight">
              {t("Authorize an app")}
            </h1>
            <p
              role="alert"
              class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty"
            >
              {t("This sign-in link is invalid. Start again from the app.")}
            </p>
            <a
              href="/"
              class={buttonVariants({
                variant: "secondary",
                size: "lg",
                class: "mt-5 w-full",
              })}
            >
              {t("Go home")}
            </a>
          </div>
        }
      >
        {(params) => (
          <Show when={currentUser()}>
            {(user) => {
              const grantable = createMemo(() =>
                params().permissions.filter((perm) =>
                  hasPermissionInList(user().permissions, perm),
                ),
              )
              // Everything the account holds starts enabled, except what
              // reaches beyond the account: that is a deliberate opt-in.
              const [toggled, setToggled] = createSignal<readonly Permission[]>(
                [],
              )
              const selected = createMemo(() =>
                grantable().filter(
                  (perm) =>
                    isAdminPermission(perm) === toggled().includes(perm),
                ),
              )

              function togglePermission(perm: Permission) {
                setToggled((current) =>
                  current.includes(perm)
                    ? current.filter((p) => p !== perm)
                    : [...current, perm],
                )
              }

              const lockedReason = (perm: Permission) =>
                grantable().includes(perm)
                  ? undefined
                  : t("Your account doesn't have this permission.")

              return (
                <>
                  <div
                    class={cn(
                      "flex flex-col gap-4",
                      manyPermissions() &&
                        "md:flex-row md:items-center md:justify-between md:gap-6",
                    )}
                  >
                    <div class="min-w-0">
                      <h1 class="text-foreground text-xl font-semibold tracking-tight break-words">
                        <Show
                          when={params().device_name}
                          fallback={t("Authorize an app")}
                        >
                          {(name) => t("Authorize {name}", { name: name() })}
                        </Show>
                      </h1>
                      <p class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty">
                        {t("Wants to access your account.")}
                      </p>
                    </div>

                    <div
                      class={cn(
                        "border-border bg-surface-sunken/45 flex items-center gap-3 rounded-md border px-3 py-2.5",
                        manyPermissions() && "md:max-w-[16rem] md:shrink-0",
                      )}
                    >
                      <TintedAvatar
                        avatar={userAvatar(user())}
                        size="nav"
                        aria-hidden="true"
                      />
                      <div class="min-w-0 flex-1">
                        <p class="text-foreground-muted truncate text-sm leading-5">
                          {t("Signed in as")}{" "}
                          <strong class="text-foreground font-semibold">
                            {user().username}
                          </strong>
                        </p>
                        <Show when={host}>
                          <p class="text-foreground-dim truncate text-xs leading-4">
                            {host}
                          </p>
                        </Show>
                      </div>
                    </div>
                  </div>

                  {/* A real form navigation keeps the code out of the web app.
                      The server redirects to the client's loopback listener. */}
                  <form
                    method="post"
                    action={apiUrl("authorizeDevice")}
                    class="mt-5 flex flex-col"
                  >
                    <input
                      type="hidden"
                      name="redirect_uri"
                      value={params().redirect_uri}
                    />
                    <input type="hidden" name="state" value={params().state} />
                    <input
                      type="hidden"
                      name="code_challenge"
                      value={params().code_challenge}
                    />
                    <input
                      type="hidden"
                      name="code_challenge_method"
                      value={params().code_challenge_method}
                    />
                    <input type="hidden" name="scope" value={params().scope} />
                    <Show when={params().device_name}>
                      {(name) => (
                        <input
                          type="hidden"
                          name="device_name"
                          value={name()}
                        />
                      )}
                    </Show>
                    <input type="hidden" name="userId" value={user().id} />

                    <h2 class="text-foreground text-sm font-semibold">
                      {t("Permissions")}
                    </h2>

                    <div
                      class={cn(
                        "mt-3 grid grid-cols-1 gap-y-3.5 md:max-h-[min(24rem,52dvh)] md:overflow-y-auto md:pr-1",
                        manyPermissions() && "md:grid-cols-2 md:gap-x-8",
                      )}
                    >
                      <For each={params().permissions}>
                        {(permission) => (
                          <ConsentPermissionRow
                            permission={permission}
                            checked={selected().includes(permission)}
                            lockedReason={lockedReason(permission)}
                            onToggle={togglePermission}
                          />
                        )}
                      </For>
                    </div>

                    <Show when={grantable().length === 0}>
                      <p
                        role="alert"
                        class="border-danger/30 bg-danger-soft text-danger mt-4 rounded-lg border px-3 py-2.5 text-sm"
                      >
                        {t(
                          "Your account does not hold any of the requested permissions.",
                        )}
                      </p>
                    </Show>
                    <Show when={user().status !== "active"}>
                      <p
                        role="alert"
                        class="border-danger/30 bg-danger-soft text-danger mt-4 rounded-lg border px-3 py-2.5 text-sm"
                      >
                        {t(
                          "Your account is disabled, so it can't authorize apps.",
                        )}
                      </p>
                    </Show>

                    <div
                      class={cn(
                        "mt-5 flex flex-col gap-3",
                        manyPermissions() &&
                          "md:mt-6 md:flex-row-reverse md:items-center md:justify-between md:gap-6",
                      )}
                    >
                      <div
                        class={cn(
                          "grid grid-cols-2 gap-2.5",
                          manyPermissions() && "md:flex md:shrink-0",
                        )}
                      >
                        <Button
                          type="submit"
                          name="decision"
                          value="deny"
                          size="lg"
                          variant="secondary"
                        >
                          {t("Cancel")}
                        </Button>
                        <Button
                          type="submit"
                          name="decision"
                          value="approve"
                          size="lg"
                          variant="primary"
                          disabled={
                            user().status !== "active" ||
                            selected().length === 0
                          }
                        >
                          {t("Allow access")}
                        </Button>
                      </div>
                      <p class="text-foreground-dim text-xs leading-relaxed">
                        {t(
                          "You can revoke access anytime in account settings.",
                        )}
                      </p>
                    </div>
                  </form>
                </>
              )
            }}
          </Show>
        )}
      </Show>
    </AuthPageFrame>
  )
}
