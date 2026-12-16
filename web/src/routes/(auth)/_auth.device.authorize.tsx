import { createMemo, createSignal, onSettled, Show } from "solid-js"

import { apiUrl } from "@/api/client"
import type { Permission } from "@/api/schema.gen"
import { PermissionChecklist } from "@/components/permission-checklist"
import { t } from "@/i18n"
import {
  deviceRequestSearch,
  isConsentDocument,
  parseDeviceRequest,
} from "@/lib/device-authorize"
import { hasPermissionInList, isAdminPermission } from "@/lib/permissions"
import { useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { Button } from "@/ui/components/button"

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
  return (
    <>
      {/* The heading never repeats what the app says about itself: any local
          program can start this flow under any name. */}
      <h1 class="text-foreground mb-2 text-2xl font-semibold tracking-tight">
        {t("Authorize an app")}
      </h1>
      <Show
        when={request()}
        fallback={
          <p role="alert" class="text-foreground-muted text-base">
            {t("This sign-in link is invalid. Start again from the app.")}
          </p>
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
              // Everything the account holds starts checked, except what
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

              return (
                <>
                  <p class="text-foreground-muted mb-4 text-sm leading-relaxed">
                    {t(
                      "An app on this device wants to use your account. Only continue if you started this yourself. You can revoke access anytime in your account settings.",
                    )}
                  </p>
                  <dl class="border-border bg-surface mb-4 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 rounded-lg border px-3 py-2.5 text-sm">
                    <dt class="text-foreground-muted">{t("Account")}</dt>
                    <dd class="min-w-0 truncate font-medium">
                      {user().username}
                    </dd>
                    <Show when={params().device_name}>
                      {(name) => (
                        <>
                          <dt class="text-foreground-muted">
                            {t("App says it is")}
                          </dt>
                          <dd class="min-w-0 font-medium break-words">
                            {name()}
                          </dd>
                        </>
                      )}
                    </Show>
                  </dl>
                  {/* A real form navigation keeps the code out of the web app.
                      The server redirects to the client's loopback listener. */}
                  <form
                    method="post"
                    action={apiUrl("authorizeDevice")}
                    class="flex flex-col gap-4"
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

                    <PermissionChecklist
                      name="permission"
                      permissions={params().permissions}
                      selected={selected()}
                      onToggle={togglePermission}
                      locked={(perm) =>
                        grantable().includes(perm)
                          ? undefined
                          : t("Your account doesn't have this permission.")
                      }
                    />

                    <Show when={grantable().length === 0}>
                      <p role="alert" class="text-danger text-sm">
                        {t(
                          "Your account does not hold any of the requested permissions.",
                        )}
                      </p>
                    </Show>
                    <Show when={user().status !== "active"}>
                      <p role="alert" class="text-danger text-sm">
                        {t(
                          "Your account is disabled, so it can't authorize apps.",
                        )}
                      </p>
                    </Show>

                    {/* Stays in view however long the list is. On a phone
                        the two sit side by side, as a drawer's footer does. */}
                    <div class="bg-background/90 sticky bottom-0 -mx-2 flex flex-row-reverse gap-2 rounded-xl p-2 pb-[max(0.5rem,env(safe-area-inset-bottom))] backdrop-blur sm:flex-col [&>button]:flex-1 sm:[&>button]:flex-none">
                      <Button
                        type="submit"
                        name="decision"
                        value="approve"
                        size="lg"
                        disabled={
                          user().status !== "active" || selected().length === 0
                        }
                      >
                        {t("Allow access")}
                      </Button>
                      <Button
                        type="submit"
                        name="decision"
                        value="deny"
                        size="lg"
                        variant="ghost"
                      >
                        {t("Cancel")}
                      </Button>
                    </div>
                  </form>
                </>
              )
            }}
          </Show>
        )}
      </Show>
    </>
  )
}
