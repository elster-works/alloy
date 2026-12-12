import { revalidate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, createSignal, onSettled, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  GameIdentificationConfig,
  GameIdentificationStatus,
  UpdateAdminGameIdentificationConfigRequest,
} from "@/api/schema.gen"
import {
  createSavedForm,
  useAdminConfigMutation,
} from "@/components/routes/settings/admin-config-context"
import { ToggleRow } from "@/components/routes/settings/admin-oidc-fields"
import {
  SettingsSections,
  SettingsServiceStatus,
  SettingsSubsection,
} from "@/components/routes/settings/settings-panel"
import { useSettingsSaveBar } from "@/components/routes/settings/settings-save-context"
import { t, tp } from "@/i18n"
import { formatCalendarDate } from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { getInstanceInfo } from "@/lib/instance-queries"
import {
  useActionFeedback,
  type ActionFeedback,
} from "@/lib/use-action-feedback"
import { usePolling } from "@/lib/use-polling"
import { Callout } from "@/ui/components/callout"
import { Input } from "@/ui/components/input"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/ui/components/input-group"
import { Section, SectionContent } from "@/ui/components/section"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Spinner } from "@/ui/components/spinner"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import {
  CircleAlertIcon,
  ExternalLinkIcon,
  Loader2Icon,
  RotateCcwIcon,
} from "@/ui/icons"

/** `GameIdentificationConfig.model` in the API contract. */
const MODEL_PATTERN =
  /^[A-Za-z0-9][A-Za-z0-9._-]{0,95}(\/[A-Za-z0-9][A-Za-z0-9._-]{0,95})?(@[A-Za-z0-9][A-Za-z0-9._-]{0,63})?$/
const MODEL_MAX_LENGTH = 200

/** How often the status is asked again while the classifier downloads. */
const DOWNLOAD_POLL_MS = 3000

type GameIdentificationDraft = { enabled: boolean; url: string; model: string }

function draftFromConfig(
  config: GameIdentificationConfig,
): GameIdentificationDraft {
  return {
    enabled: config.enabled,
    url: config.url ?? "",
    model: config.model,
  }
}

/** The URL as the server stores it: trimmed, without a trailing slash. */
function normalizedUrl(value: string): string {
  return value.trim().replace(/\/+$/, "")
}

function urlError(value: string): string | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  let url: URL
  try {
    url = new URL(trimmed)
  } catch {
    return t("Enter a full URL, such as http://127.0.0.1:3003.")
  }
  if (url.protocol !== "http:" && url.protocol !== "https:")
    return t("Use an http or https URL.")
  if (url.username || url.password)
    return t("Leave the user name and password out of the URL.")
  if (url.search || url.hash || /[?#]/.test(trimmed))
    return t("Leave the query and fragment out of the URL.")
  return null
}

function modelError(value: string): string | null {
  const model = value.trim()
  if (!model) return t("Enter a Hugging Face repository or a model name.")
  if (
    /^[a-z][a-z0-9+.-]*:\/\//i.test(model) ||
    /^huggingface\.co\//i.test(model)
  )
    return t("Enter the repository as owner/name, not its web address.")
  if (model.length > MODEL_MAX_LENGTH)
    return t("Use at most {count} characters.", { count: MODEL_MAX_LENGTH })
  if (!MODEL_PATTERN.test(model))
    return t("Use owner/name[@revision] or a local model name.")
  return null
}

/** The repository's page for a valid repository id; null for a plain name. */
function huggingFaceUrl(model: string): string | null {
  const [repository = "", revision] = model.trim().split("@")
  if (!repository.includes("/")) return null
  const base = `https://huggingface.co/${repository}`
  return revision ? `${base}/tree/${encodeURIComponent(revision)}` : base
}

function patchFromDraft(
  draft: GameIdentificationDraft,
  saved: GameIdentificationConfig,
): UpdateAdminGameIdentificationConfigRequest {
  const patch: UpdateAdminGameIdentificationConfigRequest = {}
  if (draft.enabled !== saved.enabled) patch.enabled = draft.enabled
  const url = normalizedUrl(draft.url)
  if (url !== (saved.url ?? "")) patch.url = url || null
  const model = draft.model.trim()
  if (model !== saved.model) patch.model = model
  return patch
}

/**
 * The classifier's state for the saved settings. Asking is what makes the
 * classifier fetch a newly chosen model, so it is asked on mount, after a
 * save, and every few seconds while it downloads.
 */
function useClassifierStatus() {
  const [status, setStatus] = createSignal<GameIdentificationStatus | null>(
    null,
  )
  const [error, setError] = createSignal<unknown>(null)
  const [checking, setChecking] = createSignal(false)
  let active = true
  let latest = 0

  async function check(): Promise<void> {
    const request = ++latest
    setChecking(true)
    try {
      const next = await api.getAdminGameIdentificationStatus()
      if (!active || request !== latest) return
      setStatus(next)
      setError(null)
    } catch (cause) {
      if (active && request === latest) setError(() => cause)
    } finally {
      if (active && request === latest) setChecking(false)
    }
  }

  onSettled(() => {
    void check()
    return () => {
      active = false
    }
  })

  usePolling(
    () => status()?.state === "downloading" && error() === null,
    DOWNLOAD_POLL_MS,
    () => {
      if (!checking()) void check()
    },
  )

  return { status, error, checking, check }
}

export function GameIdentificationSettingsContent(props: {
  config: AdminConfig
}) {
  const saved = () => props.config.gameIdentification
  const defaults = () => props.config.defaults.gameIdentification
  const classifier = useClassifierStatus()
  const checkFeedback = useActionFeedback()
  const saveConfig = useAdminConfigMutation(
    (body: UpdateAdminGameIdentificationConfigRequest) =>
      api.updateAdminGameIdentificationConfig({ body }),
  )
  const saving = saveConfig.isPending

  const { form, saveForm } = createSavedForm<GameIdentificationDraft>(
    () => draftFromConfig(saved()),
    {
      onSubmit: async (value, current) => {
        const invalid = urlError(value.url) ?? modelError(value.model)
        if (invalid) throw new Error(invalid)
        const updated = await saveConfig.mutateAsync(
          patchFromDraft(value, saved()),
        )
        // The upload editor reads from the instance info whether to ask.
        revalidate(getInstanceInfo.key)
        current.reset(draftFromConfig(updated.gameIdentification))
        void classifier.check()
      },
    },
  )
  const draft = () => form().values

  const urlMessage = createMemo(() => urlError(draft().url))
  const modelMessage = createMemo(() => modelError(draft().model))
  const modelLink = createMemo(() =>
    modelMessage() === null ? huggingFaceUrl(draft().model) : null,
  )
  const showDefaultModel = createMemo(
    () => draft().model.trim() !== defaults().model,
  )
  const dirty = createMemo(() => {
    const patch = patchFromDraft(draft(), saved())
    return (
      patch.enabled !== undefined ||
      patch.url !== undefined ||
      patch.model !== undefined
    )
  })

  useSettingsSaveBar(saveForm, {
    dirty,
    saving,
    valid: () => urlMessage() === null && modelMessage() === null,
  })

  const recheck = () =>
    void checkFeedback.run(async () => {
      await classifier.check()
      if (classifier.error()) throw classifier.error()
    }, t("Couldn't check the classifier"))

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <SettingsSubsection
            id="classifier"
            title={t("Classifier")}
            hint={t(
              "Sends clip frames to alloy-ml to suggest the game on upload.",
            )}
            action={
              <ClassifierStatusHeader
                status={classifier.status()}
                error={classifier.error()}
                feedback={checkFeedback.feedback()}
                onRecheck={recheck}
              />
            }
          >
            <SettingRows>
              <ToggleRow
                title={t("Enabled")}
                checked={draft().enabled}
                onCheckedChange={(enabled) =>
                  form().setValue("enabled", enabled)
                }
              />
              <FieldRow
                id="game-identification-url"
                title={t("Classifier URL")}
                error={urlMessage()}
              >
                <Input
                  id="game-identification-url"
                  type="url"
                  inputmode="url"
                  autocomplete="off"
                  spellcheck={false}
                  value={draft().url}
                  placeholder={defaults().url ?? "http://127.0.0.1:3003"}
                  disabled={saving()}
                  aria-invalid={urlMessage() ? "true" : undefined}
                  onInput={(event) =>
                    form().setValue("url", event.currentTarget.value)
                  }
                />
              </FieldRow>
              <FieldRow
                id="game-identification-model"
                title={t("Model")}
                hint={t(
                  "Hugging Face repo (owner/name[@revision]) or a local model name.",
                )}
                error={modelMessage()}
              >
                <InputGroup>
                  <InputGroupInput
                    id="game-identification-model"
                    autocomplete="off"
                    autocapitalize="off"
                    spellcheck={false}
                    maxlength={MODEL_MAX_LENGTH}
                    value={draft().model}
                    placeholder={defaults().model}
                    disabled={saving()}
                    aria-invalid={modelMessage() ? "true" : undefined}
                    class="px-3"
                    onInput={(event) =>
                      form().setValue("model", event.currentTarget.value)
                    }
                  />
                  <Show when={showDefaultModel() || modelLink()}>
                    <InputGroupAddon align="inline-end" class="gap-0.5">
                      <Show when={showDefaultModel()}>
                        <Tooltip delay={150}>
                          <TooltipTrigger
                            render={(triggerProps) => (
                              <InputGroupButton
                                {...triggerProps}
                                size="icon-xs"
                                disabled={saving()}
                                aria-label={t("Use default ({model})", {
                                  model: defaults().model,
                                })}
                                class="text-foreground-dim hover:text-foreground"
                                onClick={() =>
                                  form().setValue("model", defaults().model)
                                }
                              >
                                <RotateCcwIcon class="size-3.5" />
                              </InputGroupButton>
                            )}
                          />
                          <TooltipContent>
                            {t("Use default ({model})", {
                              model: defaults().model,
                            })}
                          </TooltipContent>
                        </Tooltip>
                      </Show>
                      <Show when={modelLink()}>
                        {(href) => (
                          <Tooltip delay={150}>
                            <TooltipTrigger
                              render={(triggerProps) => (
                                <a
                                  {...triggerProps}
                                  href={href()}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  aria-label={t("View on Hugging Face")}
                                  class="text-foreground-dim hover:text-foreground focus-visible:ring-ring inline-flex size-6 items-center justify-center rounded-[calc(var(--radius)-3px)] transition-colors outline-none focus-visible:ring-2"
                                >
                                  <ExternalLinkIcon class="size-3.5" />
                                </a>
                              )}
                            />
                            <TooltipContent>
                              {t("View on Hugging Face")}
                            </TooltipContent>
                          </Tooltip>
                        )}
                      </Show>
                    </InputGroupAddon>
                  </Show>
                </InputGroup>
              </FieldRow>
            </SettingRows>

            <ClassifierStatusAlert
              status={classifier.status()}
              error={classifier.error()}
            />
          </SettingsSubsection>
        </SettingsSections>
      </SectionContent>
    </Section>
  )
}

/** A text setting whose input and validation message share the control column. */
function FieldRow(props: {
  id: string
  title: string
  hint?: JSX.Element
  error: string | null
  children: JSX.Element
}) {
  return (
    <SettingRow
      title={props.title}
      hint={props.hint}
      htmlFor={props.id}
      align={props.error ? "start" : "center"}
      stack
    >
      <div class="flex w-full flex-col gap-1.5 @lg:w-96">
        {props.children}
        <Show when={props.error}>
          {(message) => <p class="text-destructive text-2xs">{message()}</p>}
        </Show>
      </div>
    </SettingRow>
  )
}

function ClassifierStatusHeader(props: {
  status: GameIdentificationStatus | null
  error: unknown
  feedback: ActionFeedback
  onRecheck: () => void
}) {
  const badge = createMemo<{
    label: JSX.Element
    variant: "default" | "accent" | "danger"
    tooltip?: string
  }>(() => {
    if (props.error !== null) {
      return {
        label: t("Unavailable"),
        variant: "danger",
        tooltip: errorMessage(props.error, t("Couldn't check the classifier")),
      }
    }
    const status = props.status
    if (!status) {
      return {
        label: (
          <>
            <Spinner class="size-3" />
            {t("Checking...")}
          </>
        ),
        variant: "default",
      }
    }
    switch (status.state) {
      case "ready":
        return {
          label: status.serviceVersion
            ? t("alloy-ml {version}", { version: status.serviceVersion })
            : t("Ready"),
          variant: "accent",
          tooltip: readyDetail(status),
        }
      case "downloading":
        return {
          label: (
            <>
              <Spinner class="size-3" />
              {t("Downloading")}
            </>
          ),
          variant: "accent",
          tooltip: t("Downloading {model}…", { model: status.model }),
        }
      case "failed":
        return {
          label: t("Failed"),
          variant: "danger",
          tooltip:
            status.message ??
            t("Couldn't load {model}", { model: status.model }),
        }
      case "unreachable":
        return {
          label: t("Unreachable"),
          variant: "danger",
          tooltip: status.message ?? t("Couldn't reach the classifier"),
        }
      case "unconfigured":
        return { label: t("Not set"), variant: "default" }
      case "disabled":
        return { label: t("Disabled"), variant: "default" }
    }
  })

  return (
    <SettingsServiceStatus
      badge={badge().label}
      badgeVariant={badge().variant}
      badgeTooltip={badge().tooltip}
      refreshLabel={t("Check again")}
      refreshState={props.feedback.state}
      refreshPendingLabel={t("Checking...")}
      refreshSuccessLabel={t("Checked")}
      refreshErrorLabel={checkErrorLabel(props.feedback)}
      refreshDisabled={props.status === null && props.error === null}
      onRefresh={props.onRecheck}
    />
  )
}

function ClassifierStatusAlert(props: {
  status: GameIdentificationStatus | null
  error: unknown
}) {
  return (
    <>
      <Show when={props.error !== null}>
        <Callout tone="destructive" class="text-xs">
          <CircleAlertIcon />
          <StatusText
            title={t("Couldn't check the classifier")}
            message={errorMessage(props.error, t("Something went wrong"))}
          />
        </Callout>
      </Show>
      <Show when={props.error === null ? props.status : null}>
        {(status) => (
          <>
            <Show when={status().state === "downloading"}>
              <Callout tone="info" role="status" class="text-xs">
                <Loader2Icon class="text-info animate-spin" />
                <span class="animate-text-shimmer font-medium">
                  {t("Downloading {model}…", { model: status().model })}
                </span>
              </Callout>
            </Show>
            <Show when={status().state === "failed"}>
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <StatusText
                  title={t("Couldn't load {model}", { model: status().model })}
                  message={status().message}
                />
              </Callout>
            </Show>
            <Show when={status().state === "unreachable"}>
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <StatusText
                  title={t("Couldn't reach the classifier")}
                  message={status().message}
                />
              </Callout>
            </Show>
          </>
        )}
      </Show>
    </>
  )
}

function checkErrorLabel(feedback: ActionFeedback): string {
  return feedback.state === "error" ? feedback.message : t("Try again")
}

function readyDetail(status: GameIdentificationStatus): string {
  const info = status.modelInfo
  if (!info) return status.model
  const games = tp(info.classes, "{count} game", "{count} games")
  return info.trainedAt
    ? t("{model} · {games} · trained {date}", {
        model: status.model,
        games,
        date: formatCalendarDate(info.trainedAt),
      })
    : t("{model} · {games}", { model: status.model, games })
}

function StatusText(props: { title: JSX.Element; message?: string | null }) {
  return (
    <div class="flex min-w-0 flex-col gap-0.5">
      <p class="text-foreground font-medium break-words">{props.title}</p>
      <Show when={props.message}>
        {(message) => (
          <p class="text-foreground-muted text-2xs font-mono break-words">
            {message()}
          </p>
        )}
      </Show>
    </div>
  )
}
