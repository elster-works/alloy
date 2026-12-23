import { useNavigate, type SearchParams } from "@solidjs/router"
import { createMemo, Errored, Loading, Match, Switch } from "solid-js"

import { api } from "@/api/client"
import type { NewRecoveryKey } from "@/api/schema.gen"
import { RecoveryKeyDisplay } from "@/components/auth/recovery-key-display"
import { SystemStep } from "@/components/layout/system-page"
import { t } from "@/i18n"
import { deviceHandoff } from "@/lib/device-authorize"
import { errorMessage } from "@/lib/error-message"
import { searchFlag, useRouteSearch } from "@/lib/route-search"
import { currentUser } from "@/lib/session"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { Spinner } from "@/ui/components/spinner"
import { ArrowRightIcon, CircleAlertIcon, RefreshCcwIcon } from "@/ui/icons"

interface RecoveryKeySearch {
  /** Continue to the welcome dialog, as a normal sign-up does. */
  welcome?: true
  /** The device sign-in this sign-up started from, to return to. */
  handoff?: string
}

function parseRecoveryKeySearch(search: SearchParams): RecoveryKeySearch {
  const result: RecoveryKeySearch = {
    handoff: deviceHandoff(search.redirect),
  }
  if (searchFlag(search.welcome)) result.welcome = true
  return result
}

type FirstKey = { kind: "created"; key: NewRecoveryKey } | { kind: "exists" }

/**
 * The one request in flight for this page load, shared by every mount. A
 * remount or a retry joins it instead of making a second key that would
 * replace the first.
 */
let firstKey: { userId: string; promise: Promise<FirstKey> } | null = null

function makeFirstRecoveryKey(userId: string): Promise<FirstKey> {
  if (firstKey?.userId === userId) return firstKey.promise
  const promise = (async (): Promise<FirstKey> => {
    // A key that exists was already shown, maybe before a reload or a step
    // back. Replacing it here would break the one the person wrote down.
    const status = await api.getMyRecoveryKey()
    if (status.createdAt !== null) return { kind: "exists" }
    return { kind: "created", key: await api.rotateMyRecoveryKey() }
  })()
  const entry = { userId, promise }
  firstKey = entry
  // A failed attempt may run again.
  promise.catch(() => {
    if (firstKey === entry) firstKey = null
  })
  return promise
}

/** Nothing on this page should outlive it, the key least of all. */
function forgetFirstKey(): void {
  firstKey = null
}

/**
 * `/recovery-key` (guards: `requireSignedIn`, passkeys on): the step right
 * after a passkey sign-up, which makes the account's first recovery key and
 * shows it once. OIDC sign-ins never come here.
 */
export default function RecoveryKeyPage() {
  const search = useRouteSearch(parseRecoveryKeySearch)
  const navigate = useNavigate()

  const proceed = () => {
    forgetFirstKey()
    navigate(search().handoff ?? (search().welcome ? "/?welcome=true" : "/"), {
      replace: true,
    })
  }

  return (
    <Errored fallback={recoveryKeyFailure(proceed)}>
      <Loading
        fallback={
          <SystemStep
            title={t("Your recovery key")}
            description={t("Making your recovery key…")}
          >
            <div class="flex justify-center py-6">
              <Spinner class="size-5" />
            </div>
          </SystemStep>
        }
      >
        <FirstRecoveryKey onContinue={proceed} />
      </Loading>
    </Errored>
  )
}

/** The page's `<Errored>` fallback: retry, or go on without a key. */
function recoveryKeyFailure(onContinue: () => void) {
  return (error: () => unknown, reset: () => void) => (
    <RecoveryKeyFailed
      error={error()}
      onRetry={() => reset()}
      onContinue={onContinue}
    />
  )
}

function RecoveryKeyFailed(props: {
  error: unknown
  onRetry: () => void
  onContinue: () => void
}) {
  return (
    <SystemStep
      title={t("Couldn't make your recovery key")}
      description={t(
        "Try again, or continue without one. You can make one later under Settings → Account → Recovery key.",
      )}
    >
      <div class="flex flex-col gap-3">
        <Callout tone="destructive">
          <CircleAlertIcon />
          <span>
            {errorMessage(props.error, t("Could not create a recovery key"))}
          </span>
        </Callout>
        <Button
          type="button"
          variant="primary"
          size="lg"
          class="w-full"
          onClick={() => props.onRetry()}
        >
          <RefreshCcwIcon />
          {t("Try again")}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="lg"
          class="w-full"
          onClick={() => props.onContinue()}
        >
          {t("Continue without a recovery key")}
        </Button>
      </div>
    </SystemStep>
  )
}

function FirstRecoveryKey(props: { onContinue: () => void }) {
  const userId = createMemo(() => currentUser()?.id ?? null)
  const result = createMemo(() => {
    const id = userId()
    return id ? makeFirstRecoveryKey(id) : null
  })
  const created = () => {
    const value = result()
    return value?.kind === "created" ? value.key : null
  }

  return (
    <Switch>
      <Match when={result()?.kind === "exists"}>
        <SystemStep
          title={t("You already have a recovery key")}
          description={t(
            "To make a new one, go to Settings → Account → Recovery key.",
          )}
        >
          <ContinueButton onClick={props.onContinue} label={t("Continue")} />
        </SystemStep>
      </Match>
      <Match when={created()}>
        {(key) => (
          <SystemStep
            title={t("Save your recovery key")}
            description={t(
              "Keep it somewhere safe, like a password manager or a printout.",
            )}
          >
            <div class="flex flex-col gap-6">
              <RecoveryKeyDisplay
                recoveryKey={key()}
                username={currentUser()?.username ?? ""}
              />
              <ContinueButton
                onClick={props.onContinue}
                label={t("I've saved it")}
              />
            </div>
          </SystemStep>
        )}
      </Match>
    </Switch>
  )
}

function ContinueButton(props: { label: string; onClick: () => void }) {
  return (
    <Button
      type="button"
      variant="primary"
      size="lg"
      class="w-full"
      onClick={() => props.onClick()}
    >
      {props.label}
      <ArrowRightIcon />
    </Button>
  )
}
