import { Portal } from "@solidjs/web"
import {
  createMemo,
  createSignal,
  For,
  lazy,
  Loading,
  Repeat,
  Show,
} from "solid-js"

import type { ThemeMode } from "@/api/schema.gen"
import { SettingsSubsection } from "@/components/routes/settings/settings-panel"
import type { ThemeEditorSeed } from "@/components/routes/settings/theme-editor"
import { ThemeImportDialog } from "@/components/routes/settings/theme-import-dialog"
import { t, tp } from "@/i18n"
import { deleteAccountTheme } from "@/lib/account-themes"
import { startBrowserDownload } from "@/lib/browser-download"
import { THEME_MODES, THEME_VARIANT_NAME_MAX_LENGTH } from "@/lib/contracts"
import { truncateCodePoints } from "@/lib/text-length"
import { useThemeState } from "@/lib/theme-state"
import { Button } from "@/ui/components/button"
import { ConfirmDeleteDialog } from "@/ui/components/confirm-delete-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import {
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  MoonIcon,
  MoreHorizontalIcon,
  PaletteIcon,
  PencilIcon,
  PlusIcon,
  SunIcon,
  Trash2Icon,
} from "@/ui/icons"
import {
  selectThemeFamily,
  selectThemeVariant,
  setThemeMode,
  setThemeSync,
  type ThemeState,
} from "@/ui/lib/theme"
import {
  canonicalThemeColors,
  THEME_APPEARANCES,
  type ThemeAppearance,
  type ThemeColors,
} from "@/ui/lib/theme-colors"
import {
  newThemeVariantId,
  serializeThemeFile,
  uniqueThemeName,
  type CustomTheme,
  type CustomThemeVariant,
} from "@/ui/lib/theme-custom"
import {
  isFunkbildThemeVariant,
  type ThemeFamily,
  type ThemeVariant,
} from "@/ui/lib/theme-presets"
import { cn } from "@/ui/lib/utils"

const ThemeEditor = lazy(() =>
  import("@/components/routes/settings/theme-editor").then((module) => ({
    default: module.ThemeEditor,
  })),
)

/** An opened editor and the element its panel renders into. */
interface EditorSession {
  seed: ThemeEditorSeed
  container: Element
}

/**
 * The Appearance panel's theme sections: the color scheme (system, light, or
 * dark), then every bundled and custom theme as a card whose swatches pick
 * light and dark separately.
 */
export function ThemeSettings() {
  const theme = useThemeState()
  let anchor: HTMLDivElement | undefined
  const [editor, setEditor] = createSignal<EditorSession | null>(null)
  const [importing, setImporting] = createSignal(false)
  const [deleting, setDeleting] = createSignal<CustomTheme | null>(null)

  function openEditor(seed: ThemeEditorSeed) {
    // Inside the settings dialog the panel has to live in the dialog's DOM:
    // anything outside it counts as an outside press and closes the dialog,
    // and a modal dialog leaves the rest of the page inert.
    const container = anchor?.closest('[role="dialog"]') ?? document.body
    setEditor({ seed, container })
  }

  return (
    <>
      <ColorSchemeSection theme={theme()} />
      <SettingsSubsection
        id="themes"
        title={t("Themes")}
        description={t(
          "Pick a theme for both modes, or one of its swatches for just light or dark.",
        )}
        action={
          <div
            ref={(element) => (anchor = element)}
            class="flex flex-wrap gap-2 [&>button]:grow"
          >
            <Button
              type="button"
              variant="secondary"
              onClick={() => openEditor(createSeed(theme()))}
            >
              <PaletteIcon />
              {t("Create theme")}
            </Button>
            <Button
              type="button"
              variant="secondary"
              onClick={() => setImporting(true)}
            >
              <PlusIcon />
              {t("Add theme")}
            </Button>
          </div>
        }
      >
        <div class="grid gap-3 @md/panel:grid-cols-2 @3xl/panel:grid-cols-3">
          <For each={theme().themes} keyed={(family) => family.id}>
            {(family) => (
              <ThemeCard
                family={family()}
                theme={theme()}
                onOpen={openEditor}
                onDelete={setDeleting}
              />
            )}
          </For>
        </div>
      </SettingsSubsection>

      <Show when={editor()} keyed>
        {(opened) => (
          <Portal mount={opened.container}>
            <Loading fallback={null}>
              <ThemeEditor seed={opened.seed} onClose={() => setEditor(null)} />
            </Loading>
          </Portal>
        )}
      </Show>
      <ThemeImportDialog open={importing()} onOpenChange={setImporting} />
      <ConfirmDeleteDialog
        open={deleting() !== null}
        onOpenChange={(next) => {
          if (!next) setDeleting(null)
        }}
        title={t("Delete theme?")}
        description={t(
          "{theme} will be deleted from your account. Modes that use it go back to Funkbild.",
          { theme: deleting()?.name ?? "" },
        )}
        confirmLabel={t("Delete theme")}
        pendingLabel={t("Deleting…")}
        fallbackError={t("Couldn't delete theme")}
        onConfirm={async () => {
          const target = deleting()
          if (target) await deleteAccountTheme(target.id)
        }}
      />
    </>
  )
}

function ColorSchemeSection(props: { theme: ThemeState }) {
  return (
    <SettingsSubsection id="color-scheme" title={t("Color scheme")}>
      <ColorSchemePicker theme={props.theme} />
      <SettingRows>
        <SettingRow title={t("Sync across devices")}>
          <Switch
            checked={props.theme.preferences.sync}
            onCheckedChange={(checked) => setThemeSync(checked)}
          />
        </SettingRow>
      </SettingRows>
    </SettingsSubsection>
  )
}

/**
 * System, Light, and Dark as cards, each a miniature of the app in the theme
 * that mode shows. System splits the light and dark themes down the middle.
 */
function ColorSchemePicker(props: { theme: ThemeState }) {
  const buttons: (HTMLButtonElement | undefined)[] = []
  const light = createMemo(() => props.theme.light.colors)
  const dark = createMemo(() => props.theme.dark.colors)

  function moveFocus(event: KeyboardEvent, index: number) {
    const step =
      event.key === "ArrowRight" || event.key === "ArrowDown"
        ? 1
        : event.key === "ArrowLeft" || event.key === "ArrowUp"
          ? -1
          : 0
    if (step === 0) return
    event.preventDefault()
    const next = (index + step + THEME_MODES.length) % THEME_MODES.length
    const mode = THEME_MODES[next]
    if (!mode) return
    setThemeMode(mode)
    buttons[next]?.focus()
  }

  return (
    <div
      role="radiogroup"
      aria-label={t("Color scheme")}
      class="grid grid-cols-3 gap-2 sm:gap-3"
    >
      <For each={THEME_MODES}>
        {(mode, index) => {
          const selected = createMemo(
            () => props.theme.preferences.mode === mode,
          )
          return (
            <button
              ref={(button) => (buttons[index()] = button)}
              type="button"
              role="radio"
              aria-checked={selected() ? "true" : "false"}
              tabindex={selected() ? 0 : -1}
              onClick={() => setThemeMode(mode)}
              onKeyDown={(event) => moveFocus(event, index())}
              class={cn(
                "focus-visible:ring-ring flex min-w-0 flex-col gap-2 rounded-xl border p-1.5 pb-2 text-xs font-medium transition-colors outline-none focus-visible:ring-2 sm:p-2 sm:text-sm",
                selected()
                  ? "border-accent bg-accent-soft text-foreground"
                  : "bg-card text-foreground-muted hover:border-border-strong border-border",
              )}
            >
              <span class="relative block">
                <Show
                  when={mode === "system"}
                  fallback={
                    <AppMiniature colors={mode === "dark" ? dark() : light()} />
                  }
                >
                  {/* Light stops just past the middle: underneath the whole
                      dark half, its border showed through the dark edges. */}
                  <span class="block [clip-path:inset(0_calc(50%_-_1px)_0_0)]">
                    <AppMiniature colors={light()} />
                  </span>
                  <span class="absolute inset-0 [clip-path:inset(0_0_0_50%)]">
                    <AppMiniature colors={dark()} />
                  </span>
                </Show>
              </span>
              <span class="flex items-center justify-center gap-1.5">
                <span
                  class={cn(
                    "grid size-3.5 shrink-0 place-items-center rounded-full border",
                    selected()
                      ? "border-accent bg-accent text-accent-foreground"
                      : "border-border-strong",
                  )}
                >
                  <Show when={selected()}>
                    <CheckIcon class="size-2.5" stroke-width={3} />
                  </Show>
                </span>
                {colorSchemeLabel(mode)}
              </span>
            </button>
          )
        }}
      </For>
    </div>
  )
}

function colorSchemeLabel(mode: ThemeMode): string {
  if (mode === "light") return t("Light")
  if (mode === "dark") return t("Dark")
  return t("System")
}

/** The app in `colors`: a rail with its active item, a header, and clips. */
function AppMiniature(props: { colors: ThemeColors }) {
  return (
    <span
      aria-hidden="true"
      class="relative block aspect-[2/1] overflow-hidden rounded-lg border"
      style={{
        background: props.colors.background,
        "border-color": props.colors.border,
      }}
    >
      <span
        class="absolute inset-y-0 left-0 flex w-[12%] flex-col items-center gap-1 border-r pt-[5%]"
        style={{
          background: props.colors.surface,
          "border-color": props.colors.border,
        }}
      >
        <For
          each={[
            props.colors.accent,
            props.colors.borderStrong,
            props.colors.borderStrong,
          ]}
          keyed={false}
        >
          {(color) => (
            <span
              class="aspect-square w-1/2 rounded-[2px]"
              style={{ background: color() }}
            />
          )}
        </For>
      </span>
      <span
        class="absolute top-0 right-0 left-[12%] flex h-[16%] items-center justify-between gap-[6%] border-b px-[5%]"
        style={{ "border-color": props.colors.border }}
      >
        <span
          class="h-[18%] w-[14%] rounded-full"
          style={{ background: props.colors.textMuted }}
        />
        <span
          class="h-[45%] flex-1 rounded-full"
          style={{ background: props.colors.input }}
        />
        <span
          class="h-[45%] w-[16%] rounded-full"
          style={{ background: props.colors.accent }}
        />
      </span>
      <span class="absolute top-[16%] right-0 bottom-0 left-[12%] grid grid-cols-3 content-start gap-x-[5%] gap-y-1.5 p-[5%]">
        <Repeat count={6}>
          {() => (
            <span class="flex flex-col gap-1">
              <span
                class="aspect-video rounded-[2px]"
                style={{ background: props.colors.surfaceRaised }}
              />
              <span
                class="h-[3px] w-3/4 rounded-full"
                style={{ background: props.colors.textDim }}
              />
            </span>
          )}
        </Repeat>
      </span>
    </span>
  )
}

/**
 * A theme as a paint chip: one striped swatch per variant across the top,
 * then its name and the variants it currently lends to light and dark mode.
 */
function ThemeCard(props: {
  family: ThemeFamily
  theme: ThemeState
  onOpen: (seed: ThemeEditorSeed) => void
  onDelete: (custom: CustomTheme) => void
}) {
  const shownId = createMemo(() => props.theme[props.theme.appearance].id)
  const used = createMemo(() =>
    THEME_APPEARANCES.filter((appearance) =>
      props.family.variants.includes(props.theme[appearance]),
    ),
  )

  function openEditor(edit?: CustomTheme) {
    props.onOpen(familySeed(props.theme, props.family, edit))
  }

  return (
    <div
      class={cn(
        "bg-card relative flex min-w-0 flex-col overflow-hidden rounded-xl border transition-colors",
        used().length > 0
          ? "border-accent-border"
          : "border-border hover:border-border-strong",
      )}
    >
      <button
        type="button"
        aria-pressed={used().length > 0 ? "true" : "false"}
        aria-label={t("Use {theme} for light and dark mode", {
          theme: props.family.label,
        })}
        onClick={() => selectThemeFamily(props.family.id)}
        class="focus-visible:ring-ring absolute inset-0 rounded-[inherit] outline-none focus-visible:ring-2 focus-visible:ring-inset"
      />
      <div class="bg-border border-border pointer-events-none relative flex h-20 gap-px border-b">
        <For each={props.family.variants} keyed={(variant) => variant.id}>
          {(variant) => (
            <ThemeSwatch
              label={swatchLabel(props.family, variant())}
              colors={variant().colors}
              slot={
                props.theme[variant().appearance].id === variant().id
                  ? variant().appearance
                  : null
              }
              shown={shownId() === variant().id}
              onSelect={() => selectThemeVariant(variant().id)}
            />
          )}
        </For>
      </div>
      <div class="pointer-events-none relative flex items-center gap-2 px-3 py-2.5">
        <div class="min-w-0 flex-1">
          <p class="truncate text-base font-medium">{props.family.label}</p>
          <p class="text-foreground-dim flex min-w-0 items-center gap-2.5 text-xs">
            <Show
              when={used().length > 0}
              fallback={tp(
                props.family.variants.length,
                "{count} variant",
                "{count} variants",
              )}
            >
              <For each={used()}>
                {(appearance) => (
                  <span class="flex min-w-0 items-center gap-1">
                    <Show
                      when={appearance === "light"}
                      fallback={<MoonIcon class="size-3 shrink-0" />}
                    >
                      <SunIcon class="size-3 shrink-0" />
                    </Show>
                    <span class="truncate">
                      {variantShortName(props.family, props.theme[appearance])}
                    </span>
                  </span>
                )}
              </For>
            </Show>
          </p>
        </div>
        <Show
          when={props.family.custom}
          fallback={
            <Tooltip>
              <TooltipTrigger
                render={(triggerProps) => (
                  <Button
                    {...triggerProps}
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t("Duplicate {theme}", {
                      theme: props.family.label,
                    })}
                    class="pointer-events-auto"
                    onClick={() => openEditor()}
                  >
                    <CopyIcon class="size-3.5" />
                  </Button>
                )}
              />
              <TooltipContent>{t("Duplicate")}</TooltipContent>
            </Tooltip>
          }
        >
          {(custom) => (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={(triggerProps) => (
                  <Button
                    {...triggerProps}
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t("Theme actions")}
                    class="pointer-events-auto"
                  >
                    <MoreHorizontalIcon class="size-3.5" />
                  </Button>
                )}
              />
              {/* The menu opens in place, inside this pointer-events-none row. */}
              <DropdownMenuContent
                align="end"
                sideOffset={6}
                class="pointer-events-auto"
              >
                <DropdownMenuItem onSelect={() => void openEditor(custom())}>
                  <PencilIcon /> {t("Edit theme")}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void openEditor()}>
                  <CopyIcon /> {t("Duplicate")}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void exportTheme(custom())}>
                  <DownloadIcon /> {t("Export")}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  variant="destructive"
                  onSelect={() => void props.onDelete(custom())}
                >
                  <Trash2Icon /> {t("Delete theme")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </Show>
      </div>
    </div>
  )
}

/**
 * One variant as diagonal bands of its key colors, with its status colors as
 * dots in the corner. The chip marks the mode it's used for, filled with the
 * accent while it's the one on screen.
 */
function ThemeSwatch(props: {
  label: string
  colors: ThemeColors
  slot: ThemeAppearance | null
  shown: boolean
  onSelect: () => void
}) {
  const description = createMemo(() => {
    const usage =
      props.slot === "light"
        ? t("Used in light mode")
        : props.slot === "dark"
          ? t("Used in dark mode")
          : null
    return usage ? `${props.label} · ${usage}` : props.label
  })

  return (
    <Tooltip>
      <TooltipTrigger
        render={(triggerProps) => (
          <button
            {...triggerProps}
            type="button"
            aria-label={description()}
            aria-pressed={props.slot !== null ? "true" : "false"}
            onClick={() => props.onSelect()}
            style={{ "background-image": swatchStripes(props.colors) }}
            class="pointer-events-auto relative min-w-0 flex-1 transition-shadow outline-none hover:shadow-[inset_0_0_0_2px_color-mix(in_oklab,var(--foreground)_40%,transparent)] focus-visible:shadow-[inset_0_0_0_2px_var(--ring)]"
          >
            <span
              aria-hidden="true"
              class="absolute top-1.5 right-1.5 flex gap-[3px]"
            >
              <For each={STATUS_DOT_ROLES}>
                {(role) => (
                  <span
                    class="size-1.75 rounded-full"
                    style={{
                      background: props.colors[role],
                      "box-shadow": `0 0 0 1px ${props.colors.background}`,
                    }}
                  />
                )}
              </For>
            </span>
            <Show when={props.slot}>
              {(slot) => (
                <span
                  aria-hidden="true"
                  class={cn(
                    "absolute bottom-1.5 left-1.5 grid size-5 place-items-center rounded-full shadow-sm",
                    props.shown
                      ? "bg-accent text-accent-foreground"
                      : "bg-background text-foreground",
                  )}
                >
                  <Show
                    when={slot() === "light"}
                    fallback={<MoonIcon class="size-3" stroke-width={2.5} />}
                  >
                    <SunIcon class="size-3" stroke-width={2.5} />
                  </Show>
                </span>
              )}
            </Show>
          </button>
        )}
      />
      <TooltipContent>{description()}</TooltipContent>
    </Tooltip>
  )
}

const STATUS_DOT_ROLES = [
  "success",
  "warning",
  "danger",
] as const satisfies readonly (keyof ThemeColors)[]

/**
 * Background, accent, and text as diagonal bands. Each edge blends over a
 * fraction of a percent so the diagonal doesn't render as steps.
 */
function swatchStripes({ background, accent, text }: ThemeColors): string {
  return `linear-gradient(135deg, ${background} 0% 49.6%, ${accent} 50.4% 74.6%, ${text} 75.4% 100%)`
}

/** Funkbild's variant names are translated; palette and custom names are not. */
function variantName(variant: ThemeVariant): string {
  return isFunkbildThemeVariant(variant.id) ? t(variant.label) : variant.label
}

/**
 * The variant's name inside its theme's card: "Catppuccin Mocha" reads as
 * "Mocha". Custom variants already have their own name or their appearance.
 */
function variantShortName(family: ThemeFamily, variant: ThemeVariant): string {
  if (family.custom) return variant.label
  const name = variantName(variant)
  return name.startsWith(`${family.label} `)
    ? name.slice(family.label.length + 1)
    : name
}

function swatchLabel(family: ThemeFamily, variant: ThemeVariant): string {
  if (!family.custom) return variantName(variant)
  return t("{theme} ({variant})", {
    theme: family.label,
    variant: variant.label,
  })
}

/**
 * A bundled variant's name in a copy of its theme, short as on the card.
 * Names that only say light or dark, or repeat the theme's, are dropped so
 * the copy shows the appearance in the reader's language instead.
 */
function copiedVariantName(
  family: ThemeFamily,
  variant: ThemeVariant,
): string | null {
  if (isFunkbildThemeVariant(variant.id)) return null
  const name = variantShortName(family, variant)
  return name === family.label || /^(light|dark)$/i.test(name)
    ? null
    : truncateCodePoints(name, THEME_VARIANT_NAME_MAX_LENGTH)
}

/** A new theme starts from whatever is on screen in each appearance. */
function createSeed(theme: ThemeState): ThemeEditorSeed {
  return {
    themeId: null,
    name: "",
    variants: THEME_APPEARANCES.map((appearance) => ({
      id: appearance,
      name: null,
      appearance,
      colors: canonicalThemeColors(theme[appearance].colors),
    })),
    selectedIndex: THEME_APPEARANCES.indexOf(theme.appearance),
    guided: true,
  }
}

/** Edit a custom theme or copy a family, opening the variant on screen when possible. */
function familySeed(
  theme: ThemeState,
  family: ThemeFamily,
  edit?: CustomTheme,
): ThemeEditorSeed {
  const shown = family.variants.findIndex(
    (variant) => variant.id === theme[theme.appearance].id,
  )
  const sameAppearance = family.variants.findIndex(
    (variant) => variant.appearance === theme.appearance,
  )
  return {
    themeId: edit?.id ?? null,
    name:
      edit?.name ??
      uniqueThemeName(
        t("{theme} copy", { theme: family.label }),
        theme.customThemes.map((entry) => entry.name),
      ),
    variants: family.custom?.variants ?? copiedVariants(family),
    selectedIndex: shown >= 0 ? shown : Math.max(0, sameAppearance),
    guided: family.custom?.guided ?? false,
  }
}

/** A bundled theme's variants as custom ones, colored as they show. */
function copiedVariants(family: ThemeFamily): CustomThemeVariant[] {
  const copied: CustomThemeVariant[] = []
  for (const variant of family.variants) {
    copied.push({
      id: newThemeVariantId(copied),
      name: copiedVariantName(family, variant),
      appearance: variant.appearance,
      colors: canonicalThemeColors(variant.colors),
    })
  }
  return copied
}

function exportTheme(custom: CustomTheme) {
  const url = URL.createObjectURL(
    new Blob([serializeThemeFile(custom)], { type: "application/json" }),
  )
  const slug =
    custom.name
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "") || "theme"
  startBrowserDownload(url, { filename: `${slug}.funkbild-theme.json` })
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
