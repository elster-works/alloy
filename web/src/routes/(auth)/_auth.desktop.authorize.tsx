import { onSettled, Show } from "solid-js"

import { apiUrl } from "@/api/client"
import { getRuntimeLocale, t } from "@/i18n"
import { isConsentDocument, parseDesktopRequest } from "@/lib/desktop-authorize"
import { useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { Button } from "@/ui/components/button"

export default function DesktopAuthorizePage() {
  const request = useRouteSearch(parseDesktopRequest)
  // Signing in (including linking an account) can navigate here inside
  // a /login document. Reload only the sanitized handoff before showing it.
  if (!isConsentDocument && request()) {
    onSettled(() => {
      const params = request()
      if (params)
        window.location.replace(
          "/desktop/authorize?" + new URLSearchParams(params),
        )
    })
    return null
  }
  return (
    <>
      <h1 class="text-foreground mb-3 text-2xl font-semibold tracking-tight">
        {t("Connect Alloy Desktop")}
      </h1>
      <Show
        when={request()}
        fallback={
          <p role="alert" class="text-foreground-muted text-base">
            {t("This sign-in link is invalid. Start again from Alloy Desktop.")}
          </p>
        }
      >
        {(params) => (
          <Show when={currentUser()}>
            {(user) => (
              <>
                <p class="text-foreground-muted mb-3 text-base">
                  {t(
                    "Sign in to Alloy Desktop on this computer as {username}?",
                    {
                      username: user().username,
                    },
                  )}
                </p>
                <p class="text-foreground-muted mb-7 text-sm leading-relaxed">
                  {t(
                    "Only continue if you started this request in the desktop app. You can sign it out later in your account settings.",
                  )}
                </p>
                {/* A real form navigation keeps the code out of the web app.
                    The server redirects to the host's loopback listener. */}
                <form
                  method="post"
                  action={apiUrl("authorizeDesktop")}
                  class="flex flex-col gap-2"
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
                  <input type="hidden" name="userId" value={user().id} />
                  <input
                    type="hidden"
                    name="locale"
                    value={getRuntimeLocale()}
                  />
                  <Button
                    type="submit"
                    name="decision"
                    value="approve"
                    size="lg"
                    disabled={user().status !== "active"}
                  >
                    {t("Authorize desktop app")}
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
                </form>
              </>
            )}
          </Show>
        )}
      </Show>
    </>
  )
}
