import { query, revalidate } from "@solidjs/router"
import { createMemo, createSignal, Errored, For, Loading, Show } from "solid-js"

import { api, isApiError } from "@/api/client"
import type { ApiTokenSummary, Permission } from "@/api/schema.gen"
import { LimitedInput } from "@/components/form/limited-field"
import {
  PermissionBadges,
  PermissionChecklist,
} from "@/components/permission-checklist"
import { LoadErrorCallout } from "@/components/routes/load-error"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { t } from "@/i18n"
import { copyTextToClipboard } from "@/lib/clipboard"
import {
  dateTime,
  formatCalendarDate,
  formatRelativeTime,
} from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { canonicalPermissions, isAdminPermission } from "@/lib/permissions"
import { currentUser } from "@/lib/session"
import { useActionFeedback } from "@/lib/use-action-feedback"
import { Badge } from "@/ui/components/badge"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import { FeedbackButton } from "@/ui/components/feedback-button"
import {
  Field,
  FieldError,
  FieldLabel,
  FieldTitle,
} from "@/ui/components/field"
import { List, ListItem } from "@/ui/components/list"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/ui/components/responsive-dialog"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/components/select"
import { CopyIcon, KeyRoundIcon, PlusIcon, Trash2Icon } from "@/ui/icons"

import { SettingsEmpty } from "./settings-empty"

const EXPIRY_OPTIONS = ["30", "90", "365", "never"] as const
type ExpiryOption = (typeof EXPIRY_OPTIONS)[number]

const getMyTokens = query(() => api.listMyTokens(), "myApiTokens")

function tokenLimitMessage(limit: number) {
  return t(
    "You've reached the limit of {limit} API tokens. Revoke a token before creating another.",
    { limit },
  )
}

export function ApiTokensCard() {
  return (
    <Errored fallback={tokensLoadError}>
      <Loading fallback={null}>
        <ApiTokensList />
      </Loading>
    </Errored>
  )
}

function ApiTokensList() {
  const list = createMemo(() => getMyTokens())
  const tokens = () => list().items
  const atLimit = () => tokens().length >= list().maxTokens
  const [createOpen, setCreateOpen] = createSignal(false)
  const [revokeTarget, setRevokeTarget] = createSignal<ApiTokenSummary | null>(
    null,
  )
  const userPermissions = createMemo(() =>
    canonicalPermissions(currentUser()?.permissions ?? []),
  )

  return (
    <SettingsSubsection
      id="api-tokens"
      title={t("API tokens")}
      description={t(
        "Personal tokens for scripts and automations. Tokens can only use permissions your account holds.",
      )}
      action={
        <Show when={userPermissions().length > 0}>
          <Button
            type="button"
            variant="secondary"
            disabled={atLimit()}
            onClick={() => setCreateOpen(true)}
          >
            <PlusIcon />
            {t("Create token")}
          </Button>
        </Show>
      }
    >
      <Show when={atLimit()}>
        <Callout tone="warning">{tokenLimitMessage(list().maxTokens)}</Callout>
      </Show>
      <Show when={tokens().length > 0}>
        <List>
          <For each={tokens()} keyed={(token) => token.id}>
            {(token) => (
              <TokenRow
                token={token()}
                now={Date.now()}
                onRevoke={() => setRevokeTarget(token())}
              />
            )}
          </For>
        </List>
      </Show>
      <Show when={tokens().length === 0}>
        <SettingsEmpty
          compact
          icon={KeyRoundIcon}
          title={t("No personal API tokens yet.")}
        />
      </Show>
      <CreateTokenDialog
        open={createOpen()}
        onOpenChange={setCreateOpen}
        availablePermissions={userPermissions()}
        maxTokens={list().maxTokens}
        atLimit={atLimit()}
      />
      <ConfirmDeleteDialog
        open={revokeTarget() !== null}
        onOpenChange={(next) => {
          if (!next) setRevokeTarget(null)
        }}
        title={t("Revoke API token?")}
        description={t(
          "Any script or app using {name} will immediately lose access.",
          { name: revokeTarget()?.name ?? "" },
        )}
        confirmLabel={t("Revoke")}
        pendingLabel={t("Revoking…")}
        fallbackError={t("Couldn't revoke API token")}
        onConfirm={async () => {
          const target = revokeTarget()
          if (!target) return
          await api.revokeMyToken({ path: { tokenId: target.id } })
        }}
        onSettled={() => {
          setRevokeTarget(null)
          revalidate(getMyTokens.key)
        }}
      />
    </SettingsSubsection>
  )
}

function TokenRow(props: {
  token: ApiTokenSummary
  now: number
  onRevoke: () => void
}) {
  const isExpired = () => {
    if (!props.token.expiresAt) return false
    const exp = dateTime(props.token.expiresAt)
    return exp !== null && exp <= props.now
  }
  const metaText = () => {
    const parts: string[] = [`${props.token.tokenPrefix}…`]
    if (props.token.lastUsedAt) {
      parts.push(
        t("Last used {time}", {
          time: formatRelativeTime(props.token.lastUsedAt, props.now),
        }),
      )
    } else {
      parts.push(t("Never used"))
    }
    if (props.token.expiresAt) {
      parts.push(
        isExpired()
          ? t("Expired {date}", {
              date: formatCalendarDate(props.token.expiresAt),
            })
          : t("Expires {date}", {
              date: formatCalendarDate(props.token.expiresAt),
            }),
      )
    } else {
      parts.push(t("No expiration"))
    }
    return parts.join(" · ")
  }

  return (
    <ListItem>
      <span class="border-border inline-flex size-8 shrink-0 items-center justify-center rounded-md border">
        <KeyRoundIcon class="size-4" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex min-w-0 items-center gap-2">
          <span class="truncate text-sm font-medium">{props.token.name}</span>
          <Show when={isExpired()}>
            <Badge variant="danger" class="shrink-0">
              {t("Expired")}
            </Badge>
          </Show>
        </div>
        <PermissionBadges
          class="mt-1.5"
          permissions={props.token.permissions}
          effective={props.token.effectivePermissions}
        />
        <p class="text-foreground-dim mt-1 text-xs break-words">{metaText()}</p>
      </div>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        class="shrink-0"
        aria-label={t("Revoke API token")}
        title={t("Revoke API token")}
        onClick={() => props.onRevoke()}
      >
        <Trash2Icon class="size-3.5" />
      </Button>
    </ListItem>
  )
}

function expiryLabel(option: ExpiryOption): string {
  switch (option) {
    case "30":
      return t("30 days")
    case "90":
      return t("90 days")
    case "365":
      return t("1 year")
    case "never":
      return t("Never")
  }
}

function CreateTokenDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  availablePermissions: readonly Permission[]
  maxTokens: number
  atLimit: boolean
}) {
  const [name, setName] = createSignal("")
  const [expiry, setExpiry] = createSignal<ExpiryOption>("90")
  const [selected, setSelected] = createSignal<Permission[]>([])
  const [busy, setBusy] = createSignal(false)
  const [error, setError] = createSignal<string | null>(null)
  const [createdSecret, setCreatedSecret] = createSignal<string | null>(null)
  const copyFeedback = useActionFeedback()

  function reset() {
    setName("")
    setExpiry("90")
    setSelected([])
    setBusy(false)
    setError(null)
    setCreatedSecret(null)
  }

  function close() {
    reset()
    props.onOpenChange(false)
  }

  // The secret is shown once, so a stray click outside or Escape must not
  // throw it away: only "Done" closes that screen. The same goes for a
  // request under way, whose secret would otherwise go to a closed dialog.
  function handleOpenChange(next: boolean) {
    if (next) props.onOpenChange(true)
    else if (!createdSecret() && !busy()) close()
  }

  // A token that never expires and can administer the server is the one
  // worth a second look before creating it.
  const riskyForever = () =>
    expiry() === "never" && selected().some(isAdminPermission)

  function togglePerm(perm: Permission, checked: boolean) {
    setSelected((current) =>
      checked
        ? current.includes(perm)
          ? current
          : [...current, perm]
        : current.filter((p) => p !== perm),
    )
  }

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (busy() || props.atLimit) return
    const trimmed = name().trim()
    if (!trimmed) {
      setError(t("Enter a name for this token."))
      return
    }
    if (selected().length === 0) {
      setError(t("Select at least one permission."))
      return
    }
    setBusy(true)
    setError(null)
    try {
      const exp = expiry()
      const res = await api.createMyToken({
        body: {
          name: trimmed,
          permissions: selected(),
          expiresInDays: exp === "never" ? null : Number(exp),
        },
      })
      setCreatedSecret(res.token)
      revalidate(getMyTokens.key)
    } catch (cause) {
      if (isApiError(cause, "api_token_limit_reached")) {
        // Another tab may have filled the last slot while the form was open.
        setError(tokenLimitMessage(props.maxTokens))
        revalidate(getMyTokens.key)
      } else {
        setError(errorMessage(cause, t("Couldn't create API token")))
      }
    } finally {
      setBusy(false)
    }
  }

  async function copySecret() {
    const secret = createdSecret()
    if (!secret) return
    await copyFeedback.run(async () => {
      if (!(await copyTextToClipboard(secret, { action: "copy API token" }))) {
        throw new Error(t("Couldn't copy token"))
      }
    }, t("Couldn't copy token"))
  }

  return (
    <ResponsiveDialog open={props.open} onOpenChange={handleOpenChange}>
      <ResponsiveDialogContent variant="secondary" class="md:overflow-clip">
        <Show
          when={createdSecret()}
          fallback={
            <form
              class="md:flex md:max-h-[calc(100dvh-3rem)] md:flex-col"
              onSubmit={(event) => void submit(event)}
            >
              <ResponsiveDialogHeader>
                <ResponsiveDialogTitle>
                  {t("Create API token")}
                </ResponsiveDialogTitle>
                <ResponsiveDialogDescription>
                  {t(
                    "Choose a name, expiration, and the exact permissions this token may use.",
                  )}
                </ResponsiveDialogDescription>
              </ResponsiveDialogHeader>
              <ResponsiveDialogBody class="flex flex-col gap-4 md:my-3 md:max-h-[70vh] md:overflow-y-auto md:py-1">
                <Field>
                  <FieldLabel for="api-token-name">{t("Name")}</FieldLabel>
                  <LimitedInput
                    id="api-token-name"
                    value={name()}
                    onInput={(event) => setName(event.currentTarget.value)}
                    placeholder={t("e.g. Upload script")}
                    maxCharacters={64}
                    disabled={busy()}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel for="api-token-expiry">
                    {t("Expiration")}
                  </FieldLabel>
                  <Select
                    value={expiry()}
                    onValueChange={(next) => {
                      if (
                        next === "30" ||
                        next === "90" ||
                        next === "365" ||
                        next === "never"
                      ) {
                        setExpiry(next)
                      }
                    }}
                    disabled={busy()}
                  >
                    <SelectTrigger id="api-token-expiry">
                      <SelectValue>{expiryLabel(expiry())}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <For each={EXPIRY_OPTIONS}>
                        {(option) => (
                          <SelectItem value={option}>
                            {expiryLabel(option)}
                          </SelectItem>
                        )}
                      </For>
                    </SelectContent>
                  </Select>
                </Field>
                <Field aria-labelledby="api-token-permissions-title">
                  <FieldTitle id="api-token-permissions-title">
                    {t("Permissions")}
                  </FieldTitle>
                  <PermissionChecklist
                    permissions={props.availablePermissions}
                    selected={selected()}
                    onToggle={togglePerm}
                    disabled={busy()}
                  />
                </Field>
              </ResponsiveDialogBody>
              {/* Outside the scrolling body, so neither can sit below the fold. */}
              <Show when={riskyForever() || error()}>
                <div class="flex flex-col gap-2 px-4 pb-3 md:px-6">
                  <Show when={riskyForever()}>
                    <Callout tone="warning">
                      {t(
                        "This token never expires and can administer the server. Anyone who gets hold of it keeps that access until you revoke it.",
                      )}
                    </Callout>
                  </Show>
                  <Show when={error()}>
                    {(msg) => <Callout tone="destructive">{msg()}</Callout>}
                  </Show>
                </div>
              </Show>
              <ResponsiveDialogFooter>
                <Button
                  type="button"
                  variant="ghost"
                  onClick={close}
                  disabled={busy()}
                >
                  {t("Cancel")}
                </Button>
                <Button
                  type="submit"
                  disabled={
                    busy() ||
                    props.atLimit ||
                    !name().trim() ||
                    selected().length === 0
                  }
                >
                  {busy() ? t("Creating…") : t("Create token")}
                </Button>
              </ResponsiveDialogFooter>
            </form>
          }
        >
          {(secret) => (
            <>
              <ResponsiveDialogHeader>
                <ResponsiveDialogTitle>
                  {t("API token created")}
                </ResponsiveDialogTitle>
              </ResponsiveDialogHeader>
              <ResponsiveDialogBody class="flex flex-col gap-3">
                {/* In the body, because a drawer hides its description. */}
                <p class="text-foreground-muted text-sm">
                  {t(
                    "Copy this token now. For your security, it will not be shown again.",
                  )}
                </p>
                <code class="bg-surface-sunken text-foreground block rounded-md p-3 font-mono text-sm break-all select-all">
                  {secret()}
                </code>
                <FeedbackButton
                  type="button"
                  state={copyFeedback.feedback().state}
                  pendingLabel={t("Copying…")}
                  successLabel={t("Copied")}
                  errorLabel={t("Try again")}
                  onClick={() => void copySecret()}
                >
                  <CopyIcon />
                  {t("Copy token")}
                </FeedbackButton>
                <FieldError>{copyFeedback.feedback().message}</FieldError>
                <div class="text-foreground-muted flex flex-col gap-1 text-xs">
                  <p>{t("Send it with every API request in this header:")}</p>
                  <code class="text-foreground font-mono break-all">
                    Authorization: Bearer funkbild_pat_…
                  </code>
                </div>
              </ResponsiveDialogBody>
              <ResponsiveDialogFooter>
                <Button type="button" variant="secondary" onClick={close}>
                  {t("Done")}
                </Button>
              </ResponsiveDialogFooter>
            </>
          )}
        </Show>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

function tokensLoadError(error: () => unknown, reset: () => void) {
  return (
    <SettingsSubsection id="api-tokens" title={t("API tokens")}>
      <LoadErrorCallout
        message={errorMessage(error(), t("Couldn't load API tokens"))}
        onRetry={() => {
          revalidate(getMyTokens.key)
          reset()
        }}
      />
    </SettingsSubsection>
  )
}
