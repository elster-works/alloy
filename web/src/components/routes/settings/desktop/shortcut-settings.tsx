import { createSignal, For, onSettled, Show } from "solid-js"

import { t } from "@/i18n"
import type { Shortcuts } from "@/lib/desktop/recording"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import { Callout } from "@/ui/components/callout"
import { Kbd } from "@/ui/components/kbd"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { XIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

import { SettingsSubsection } from "../settings-panel"
import type { RecorderForm } from "./desktop-settings"

export function ShortcutSettings(props: RecorderForm) {
  const [portal, setPortal] = createSignal<Shortcuts | null>(null)
  const [error, setError] = createSignal<string | null>(null)
  const [busy, setBusy] = createSignal(false)
  const labels = { clip: t("Save replay"), screenshot: t("Take screenshot") }
  onSettled(() => {
    const unsubscribe = props.recording.onEvent?.((event) => {
      if (event.type === "shortcuts") setPortal(event.state)
    })
    void props.recording
      .getShortcuts()
      .then((initial) => setPortal((latest) => latest ?? initial))
      .catch((cause) => setError(errorMessage(cause)))
    return unsubscribe
  })
  async function configure() {
    setBusy(true)
    try {
      if (portal()?.configurable) await props.recording.configureShortcuts()
      else setPortal(await props.recording.bindShortcuts())
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }
  return (
    <SettingsSubsection id="shortcuts" title={t("Shortcuts")}>
      <Show when={error() ?? portal()?.error}>
        {(detail) => <Callout tone="warning">{detail()}</Callout>}
      </Show>
      <Show when={portal()}>
        {(state) => (
          <SettingRows>
            <For each={["clip", "screenshot"] as const}>
              {(id) => (
                <SettingRow class="py-2" title={labels[id]}>
                  <Show
                    when={state().supported}
                    fallback={
                      <HotkeyInput
                        label={labels[id]}
                        value={props.settings.hotkeys[id]}
                        onChange={(combo) => {
                          const other =
                            props.settings.hotkeys[
                              id === "clip" ? "screenshot" : "clip"
                            ]
                          if (combo && combo === other) {
                            toast.error(t("That shortcut is already in use."))
                            return
                          }
                          props.edit({
                            hotkeys: { ...props.settings.hotkeys, [id]: combo },
                          })
                        }}
                      />
                    }
                  >
                    <Kbd>
                      {state().shortcuts.find((key) => key.id === id)
                        ?.trigger || t("Not set")}
                    </Kbd>
                  </Show>
                </SettingRow>
              )}
            </For>
            <Show
              when={
                state().supported &&
                (state().configurable
                  ? typeof props.recording.configureShortcuts === "function"
                  : state().error &&
                    typeof props.recording.bindShortcuts === "function")
              }
            >
              <SettingRow class="py-2" title={t("System shortcuts")}>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy() || state().binding}
                  onClick={configure}
                >
                  {state().configurable
                    ? t("Configure shortcuts")
                    : t("Try again")}
                </Button>
              </SettingRow>
            </Show>
          </SettingRows>
        )}
      </Show>
    </SettingsSubsection>
  )
}

const MODIFIER_KEYS = new Set(["Control", "Alt", "Shift", "Meta", "AltGraph"])

/**
 * Keys the Windows recorder can bind (`virtual_key` in the recorder's
 * hotkeys.rs), keyed by `event.code`. The values are the names it parses.
 * Letters and digits are handled separately.
 */
const CODE_KEYS = new Map([
  ["Minus", "-"],
  ["Equal", "="],
  ["Comma", ","],
  ["Period", "."],
  ["Slash", "/"],
  ["Semicolon", ";"],
  ["BracketLeft", "["],
  ["Backslash", "\\"],
  ["BracketRight", "]"],
  ["Backquote", "`"],
  ["Backspace", "Backspace"],
  ["Tab", "Tab"],
  ["Enter", "Enter"],
  ["NumpadEnter", "Enter"],
  ["Space", "Space"],
  ["PageUp", "PageUp"],
  ["PageDown", "PageDown"],
  ["End", "End"],
  ["Home", "Home"],
  ["ArrowLeft", "ArrowLeft"],
  ["ArrowUp", "ArrowUp"],
  ["ArrowRight", "ArrowRight"],
  ["ArrowDown", "ArrowDown"],
  ["Insert", "Insert"],
  ["Delete", "Delete"],
])

const PUNCTUATION_KEYS = new Set([
  "-",
  "=",
  ",",
  ".",
  "/",
  ";",
  "[",
  "\\",
  "]",
  "`",
])

/**
 * The base key of a keydown as the recorder names it, or null when it has no
 * binding for that key. Shift and AltGr change `event.key` ("!" for Shift+1),
 * so the key comes from the physical key, except where Windows binds by what
 * the key types: letters, and punctuation typed without Shift or Alt, follow
 * the keyboard layout.
 */
function keyFromEvent(event: KeyboardEvent): string | null {
  const { code, key } = event
  if (/^[a-z]$/i.test(key)) return key.toUpperCase()
  if (/^Key[A-Z]$/.test(code)) return code.slice(3)
  if (/^Digit[0-9]$/.test(code)) return code.slice(5)
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(code)) return code
  if (!event.shiftKey && !event.altKey && PUNCTUATION_KEYS.has(key)) return key
  return CODE_KEYS.get(code) ?? null
}

type Combo = { combo: string } | { unsupported: true } | null

/**
 * Build a "Ctrl+Shift+F8"-style combo from a keydown: null for a modifier on
 * its own, `unsupported` for a key the recorder cannot bind.
 */
function comboFromEvent(event: KeyboardEvent): Combo {
  if (MODIFIER_KEYS.has(event.key)) return null
  const key = keyFromEvent(event)
  if (!key) return { unsupported: true }
  const parts: string[] = []
  if (event.ctrlKey) parts.push("Ctrl")
  if (event.altKey) parts.push("Alt")
  if (event.shiftKey) parts.push("Shift")
  if (event.metaKey) parts.push("Meta")
  parts.push(key)
  return { combo: parts.join("+") }
}

function HotkeyInput(props: {
  label: string
  value: string
  onChange: (combo: string) => void
}) {
  const [listening, setListening] = createSignal(false)
  function keydown(event: KeyboardEvent) {
    if (!listening()) return
    event.preventDefault()
    event.stopPropagation()
    if (event.key === "Escape") {
      setListening(false)
      return
    }
    const result = comboFromEvent(event)
    if (!result) return
    setListening(false)
    if ("unsupported" in result)
      toast.error(t("This key can't be used in a shortcut."))
    else props.onChange(result.combo)
  }
  return (
    <div class="flex items-center gap-1">
      <Button
        type="button"
        variant="secondary"
        aria-label={props.label}
        aria-pressed={listening() ? "true" : "false"}
        onClick={() => setListening(true)}
        onBlur={() => setListening(false)}
        onKeyDown={keydown}
      >
        {listening() ? t("Press a shortcut") : props.value || t("Not set")}
      </Button>
      <Button
        type="button"
        size="icon-sm"
        variant="ghost"
        aria-label={t("Clear shortcut")}
        disabled={!props.value}
        onClick={() => props.onChange("")}
      >
        <XIcon />
      </Button>
    </div>
  )
}
