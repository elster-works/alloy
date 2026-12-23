import { revalidate } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import { createMemo, Show } from "solid-js"

import { api } from "@/api/client"
import type {
  AdminConfig,
  GameIdentificationConfig,
  GameIdentificationStatus,
  UpdateAdminGameIdentificationConfigRequest,
} from "@/api/schema.gen"
import { createAdminForm } from "@/components/routes/settings/admin-config-context"
import {
  SettingsSections,
  SettingsSubsection,
  ToggleRow,
} from "@/components/routes/settings/settings-panel"
import {
  type ServiceBadge,
  SettingsServiceStatus,
  useServiceStatus,
} from "@/components/routes/settings/settings-service-status"
import { t, tp } from "@/i18n"
import { formatCalendarDate } from "@/lib/date-format"
import { errorMessage } from "@/lib/error-message"
import { getInstanceInfo } from "@/lib/instance-queries"
import { codePointLength } from "@/lib/text-length"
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
  if (codePointLength(model) > MODEL_MAX_LENGTH)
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
  const service = useServiceStatus(() => api.getAdminGameIdentificationStatus())
  usePolling(
    () => service.status()?.state === "downloading" && service.error() === null,
    DOWNLOAD_POLL_MS,
    () => {
      if (!service.checking()) void service.check()
    },
  )

  return service
}

export function GameIdentificationSettingsContent(props: {
  config: AdminConfig
}) {
  const saved = () => props.config.gameIdentification
  const defaults = () => props.config.defaults.gameIdentification
  const classifier = useClassifierStatus()
  const {
    values: draft,
    setValue,
    saving,
  } = createAdminForm({
    draft: (config) => draftFromConfig(config.gameIdentification),
    dirty: (value) => Object.keys(patchFromDraft(value, saved())).length > 0,
    validate: (value) => urlError(value.url) ?? modelError(value.model),
    save: (value) =>
      api.updateAdminGameIdentificationConfig({
        body: patchFromDraft(value, saved()),
      }),
    afterSave: () => {
      // The upload editor reads from the instance info whether to ask.
      revalidate(getInstanceInfo.key)
      void classifier.check()
    },
  })

  const urlMessage = createMemo(() => urlError(draft().url))
  const modelMessage = createMemo(() => modelError(draft().model))
  const modelLink = createMemo(() =>
    modelMessage() === null ? huggingFaceUrl(draft().model) : null,
  )
  const showDefaultModel = createMemo(
    () => draft().model.trim() !== defaults().model,
  )
  async function recheck() {
    await classifier.check()
    if (classifier.error()) throw classifier.error()
  }

  return (
    <Section>
      <SectionContent class="py-0">
        <SettingsSections>
          <SettingsSubsection
            id="classifier"
            title={t("Classifier")}
            action={
              <SettingsServiceStatus
                badge={classifierBadge(classifier.status())}
                error={classifier.error()}
                refreshLabel={t("Check again")}
                refreshPendingLabel={t("Checking...")}
                refreshSuccessLabel={t("Checked")}
                failureLabel={t("Couldn't check the classifier")}
                onRefresh={recheck}
              />
            }
          >
            <SettingRows>
              <ToggleRow
                title={t("Enabled")}
                description={t(
                  "Sends clip frames to funkbild-ml to suggest the game on upload.",
                )}
                checked={draft().enabled}
                onCheckedChange={(enabled) => setValue("enabled", enabled)}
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
                    setValue("url", event.currentTarget.value)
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
                    value={draft().model}
                    placeholder={defaults().model}
                    disabled={saving()}
                    aria-invalid={modelMessage() ? "true" : undefined}
                    class="px-3"
                    onInput={(event) =>
                      setValue("model", event.currentTarget.value)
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
                                  setValue("model", defaults().model)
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
      description={props.hint}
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

function classifierBadge(
  status: GameIdentificationStatus | null,
): ServiceBadge | null {
  if (!status) return null
  switch (status.state) {
    case "ready":
      return {
        label: status.serviceVersion
          ? t("funkbild-ml {version}", { version: status.serviceVersion })
          : t("Ready"),
        variant: "accent",
        tooltip: modelDetail(status),
      }
    case "cached":
      return {
        label: t("Not loaded"),
        variant: "default",
        tooltip: t(
          "{details}. On disk, not in memory. It loads when the next upload needs it.",
          { details: modelDetail(status) },
        ),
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
          status.message ?? t("Couldn't load {model}", { model: status.model }),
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
              <Callout
                tone="info"
                role="status"
                class="items-center gap-2.5 text-sm leading-5 [&>svg]:mt-0"
              >
                <Loader2Icon class="text-info motion-safe:animate-spin" />
                <span class="min-w-0 font-medium [overflow-wrap:anywhere]">
                  {t("Downloading {model}…", { model: status().model })}
                </span>
              </Callout>
            </Show>
            <Show
              when={
                status().state === "failed" || status().state === "unreachable"
              }
            >
              <Callout tone="destructive" class="text-xs">
                <CircleAlertIcon />
                <StatusText
                  title={
                    status().state === "failed"
                      ? t("Couldn't load {model}", { model: status().model })
                      : t("Couldn't reach the classifier")
                  }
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

function modelDetail(status: GameIdentificationStatus): string {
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
      <p class="text-foreground font-medium [overflow-wrap:anywhere]">
        {props.title}
      </p>
      <Show when={props.message}>
        {(message) => (
          <p class="text-foreground-muted font-mono text-xs [overflow-wrap:anywhere]">
            {message()}
          </p>
        )}
      </Show>
    </div>
  )
}
