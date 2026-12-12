import { createEffect, For, onSettled } from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig } from "@/api/schema.gen"
import {
  createSavedForm,
  useAdminConfigMutation,
} from "@/components/routes/settings/admin-config-context"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import { useSettingsSaveBar } from "@/components/routes/settings/settings-save-context"
import { t } from "@/i18n"
import type { ThemeAccents } from "@/lib/contracts"
import { ColorPicker } from "@/ui/components/color-picker"
import { setServerThemeAccents } from "@/ui/lib/theme"
import {
  defaultThemeAccent,
  normalizeThemeColor,
  THEME_APPEARANCES,
  type ThemeAppearance,
} from "@/ui/lib/theme-colors"
import { cn } from "@/ui/lib/utils"

type AccentPair = { [Appearance in ThemeAppearance]: string }

/**
 * Starting points, Alloy's own first: one hue each, in a shade per
 * appearance. Any color works, and contrast is fixed up per theme.
 */
const ACCENT_PRESETS: readonly AccentPair[] = [
  { light: defaultThemeAccent("light"), dark: defaultThemeAccent("dark") },
  { light: "#3b5bdb", dark: "#6d8cf5" },
  { light: "#0369a1", dark: "#38bdf8" },
  { light: "#0f766e", dark: "#2dd4bf" },
  { light: "#13793a", dark: "#4ade80" },
  { light: "#975c06", dark: "#facc15" },
  { light: "#bb3e0b", dark: "#fb923c" },
  { light: "#be123c", dark: "#f43f5e" },
  { light: "#be185d", dark: "#ec4899" },
]

/**
 * The Alloy theme's accents for everyone on the server. A preset sets both
 * appearances at once; the pickers tune one. The page previews the draft
 * right away; members on another theme keep its own accent.
 */
export function AdminAccentSettings(props: { config: AdminConfig }) {
  const saved = () => props.config.appearance.accentColors
  const saveAccents = useAdminConfigMutation(
    (accentColors: ThemeAccents) =>
      api.updateAdminAppearanceConfig({ body: { accentColors } }),
    { authConfigChanged: true },
  )
  // Rebuilt from the saved pair whenever it changes; other saves keep edits.
  const { form, saveForm } = createSavedForm<ThemeAccents>(
    () => ({ ...saved() }),
    {
      onSubmit: async (value, current) => {
        const updated = await saveAccents.mutateAsync(value)
        current.reset({ ...updated.appearance.accentColors })
      },
    },
  )

  createEffect(
    () => ({ light: form().values.light, dark: form().values.dark }),
    (draft) => setServerThemeAccents(draft),
  )
  // Leaving without saving drops the preview.
  let lastSaved: ThemeAccents | null = null
  createEffect(
    () => ({ ...saved() }),
    (accents) => {
      lastSaved = accents
    },
  )
  onSettled(() => () => {
    if (lastSaved) setServerThemeAccents(lastSaved)
  })

  useSettingsSaveBar(saveForm, {
    dirty: () =>
      form().values.light !== saved().light ||
      form().values.dark !== saved().dark,
    saving: saveAccents.isPending,
  })

  const accent = (appearance: ThemeAppearance) =>
    form().values[appearance] ?? defaultThemeAccent(appearance)

  return (
    <SettingsSubsection
      id="accent-color"
      title={t("Accent color")}
      hint={t("Applies to the Alloy theme for everyone on this server.")}
    >
      <div class="flex flex-wrap items-center gap-x-6 gap-y-4">
        <div
          role="group"
          aria-label={t("Suggested accents")}
          class="flex flex-wrap gap-2.5"
        >
          <For each={ACCENT_PRESETS}>
            {(preset, index) => {
              const name = () =>
                index() === 0
                  ? t("Alloy default")
                  : `${preset.light} / ${preset.dark}`
              const selected = () =>
                THEME_APPEARANCES.every(
                  (appearance) => accent(appearance) === preset[appearance],
                )
              return (
                <button
                  type="button"
                  aria-label={name()}
                  title={name()}
                  aria-pressed={selected() ? "true" : "false"}
                  onClick={() => {
                    form().setValue(
                      "light",
                      storedAccent("light", preset.light),
                    )
                    form().setValue("dark", storedAccent("dark", preset.dark))
                  }}
                  class={cn(
                    "ring-offset-background size-7 rounded-full ring-offset-2 outline-offset-4 transition-shadow",
                    selected()
                      ? "ring-foreground ring-2"
                      : "hover:ring-border-emphasis hover:ring-2",
                  )}
                  style={{
                    // A hard stop on a diagonal stair-steps; a pixel of blend
                    // smooths it.
                    background: `linear-gradient(135deg, ${preset.light} calc(50% - 0.5px), ${preset.dark} calc(50% + 0.5px))`,
                  }}
                />
              )
            }}
          </For>
        </div>
        <div class="flex items-center gap-4">
          <For each={THEME_APPEARANCES}>
            {(appearance) => (
              <div class="text-foreground-dim flex items-center gap-2 text-sm">
                <span aria-hidden="true">
                  {appearance === "light" ? t("Light") : t("Dark")}
                </span>
                <ColorPicker
                  value={accent(appearance)}
                  label={
                    appearance === "light"
                      ? t("Light mode accent")
                      : t("Dark mode accent")
                  }
                  hexInput
                  onValueChange={(color) =>
                    form().setValue(appearance, storedAccent(appearance, color))
                  }
                />
              </div>
            )}
          </For>
        </div>
      </div>
    </SettingsSubsection>
  )
}

/** Alloy's own accent is stored as none, so the server keeps following it. */
function storedAccent(
  appearance: ThemeAppearance,
  color: string,
): string | null {
  const hex = normalizeThemeColor(color)
  return hex === defaultThemeAccent(appearance) ? null : hex
}
