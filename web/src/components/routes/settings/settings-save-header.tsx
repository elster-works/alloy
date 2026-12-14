import type { JSX } from "@solidjs/web"
import { createEffect, createMemo, createSignal, For, Show } from "solid-js"

import { t } from "@/i18n"
import { Button } from "@/ui/components/button"
import { FeedbackButton } from "@/ui/components/feedback-button"
import { SaveIcon } from "@/ui/icons"
import { cn } from "@/ui/lib/utils"

import { useSettingsSave } from "./settings-save-context"

const LAYER_CLASS_NAME =
  "col-start-1 row-start-1 min-w-0 transition-[opacity,visibility] duration-[var(--duration-base)] ease-[var(--ease-out)] motion-reduce:transition-none"

interface SaveBanner {
  message: string
  saveState: "idle" | "pending" | "success" | "error"
}

function useSaveBarState(compact: boolean) {
  const save = useSettingsSave()
  const visible = () => save.dirty() || save.feedback().state !== "idle"

  // Flash for a moment after each blocked attempt. Deferred so a bump from
  // an earlier dirty episode doesn't flash when the header mounts.
  const [flashing, setFlashing] = createSignal(false)
  createEffect(
    () => save.attention(),
    () => {
      setFlashing(true)
      const timer = window.setTimeout(() => setFlashing(false), 450)
      return () => window.clearTimeout(timer)
    },
    { defer: true },
  )

  const live = (): SaveBanner => {
    const feedback = save.feedback()
    return {
      message:
        feedback.state === "error"
          ? compact
            ? t("Couldn't save")
            : t("Couldn't save changes")
          : feedback.state === "success"
            ? t("Changes saved.")
            : compact
              ? t("Unsaved changes")
              : t("You have unsaved changes."),
      saveState: save.saving() ? "pending" : feedback.state,
    }
  }
  // Hold the last banner while it fades out, so "Changes saved." doesn't
  // flip back to the dirty copy on its way out.
  const banner = createMemo<SaveBanner>(
    (held) => (visible() || !held ? live() : held),
    {
      equals: (a, b) => a.message === b.message && a.saveState === b.saveState,
    },
  )

  const detail = createMemo(() => {
    const message = save.feedback().message
    return message === t("Couldn't save changes") ? null : (message ?? null)
  })
  const barClass = () =>
    cn(
      "shrink-0 transition-[background-color,border-color,color] duration-[var(--duration-base)] ease-[var(--ease-out)] motion-reduce:transition-none",
      flashing() ? "border-danger bg-danger text-white" : "border-border",
      compact && !flashing() && "bg-background",
    )

  // Remount the action row on each blocked close to replay the shake.
  const actions = () => (
    <For each={[save.attention()]}>
      {() => (
        <div
          class={cn(
            "flex min-w-0 items-center gap-3",
            !compact && "min-h-14 px-6 lg:px-10 py-3",
            flashing() && "animate-attention-shake",
          )}
        >
          <p
            role="status"
            class={cn(
              "min-w-0 flex-1 text-sm font-medium",
              compact ? "line-clamp-2 leading-snug" : "truncate leading-5",
              !flashing() && "text-foreground",
            )}
          >
            {banner().message}
          </p>
          <Button
            type="button"
            variant="ghost"
            size={compact ? "sm" : undefined}
            disabled={save.saving()}
            class={cn(flashing() && "text-white hover:text-white")}
            onClick={save.discardAll}
          >
            {t("Cancel")}
          </Button>
          <FeedbackButton
            type="button"
            variant="primary"
            size={compact ? "sm" : undefined}
            state={banner().saveState}
            pendingLabel={t("Saving…")}
            successLabel={t("Saved")}
            errorLabel={compact ? t("Save") : t("Try again")}
            disabled={
              save.saving() || !save.valid() || banner().saveState === "success"
            }
            onClick={() => void save.saveAll()}
          >
            <SaveIcon />
            {compact ? t("Save") : t("Save changes")}
          </FeedbackButton>
        </div>
      )}
    </For>
  )

  return { save, visible, barClass, actions, detail }
}

// On phones the title and banner share a grid cell so the panel below
// stays put. A longer failure message slides open in a separate row.
export function SettingsSaveHeader(props: {
  titleClassName: string
  children: JSX.Element
}) {
  const { visible, barClass, actions, detail } = useSaveBarState(true)
  // Hold the message while the failure strip slides closed.
  const heldDetail = createMemo<string | null>(
    (held) => detail() ?? held ?? null,
  )

  return (
    <>
      <header class={cn(barClass(), "grid h-13 items-center border-b px-1")}>
        <div
          inert={visible()}
          class={cn(
            LAYER_CLASS_NAME,
            props.titleClassName,
            visible() && "invisible opacity-0",
          )}
        >
          {props.children}
        </div>
        <div
          inert={!visible()}
          class={cn(
            LAYER_CLASS_NAME,
            "px-3",
            !visible() && "invisible opacity-0",
          )}
        >
          {actions()}
        </div>
      </header>
      {/* Opens by easing its row from 0fr to 1fr, so it slides down rather
          than snapping the panel below out of the way. */}
      <div
        inert={detail() === null}
        class={cn(
          "grid shrink-0 transition-[grid-template-rows] duration-[var(--duration-base)] ease-[var(--ease-out)] motion-reduce:transition-none",
          detail() === null ? "grid-rows-[0fr]" : "grid-rows-[1fr]",
        )}
      >
        <div class="min-h-0 overflow-hidden">
          <p
            role="alert"
            class="border-destructive/30 bg-danger-soft text-destructive border-b px-4 py-2.5 text-sm leading-snug"
          >
            {heldDetail()}
          </p>
        </div>
      </div>
    </>
  )
}

export function SettingsSaveFooter() {
  const { save, visible, barClass, actions, detail } = useSaveBarState(false)
  return (
    <Show when={save.hasForms() && visible()}>
      <footer class={cn(barClass(), "border-t")}>
        <Show when={detail()}>
          <p
            role="alert"
            class="border-destructive/30 bg-danger-soft text-destructive border-b px-6 py-2.5 text-sm leading-snug lg:px-10"
          >
            {detail()}
          </p>
        </Show>
        {actions()}
      </footer>
    </Show>
  )
}
