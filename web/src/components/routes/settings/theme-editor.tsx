import {
  createEffect,
  createMemo,
  createSignal,
  For,
  onSettled,
  Show,
} from "solid-js"

import { LimitedInput } from "@/components/form/limited-field"
import { HexColorInput } from "@/components/routes/settings/hex-color-input"
import { useThemeInspector } from "@/components/routes/settings/theme-inspector"
import { message, t } from "@/i18n"
import { saveAccountTheme } from "@/lib/account-themes"
import {
  MAX_THEME_VARIANTS,
  THEME_COLOR_GROUPS,
  THEME_NAME_MAX_LENGTH,
  THEME_VARIANT_NAME_MAX_LENGTH,
} from "@/lib/contracts"
import { messageFromUnknown } from "@/lib/error-message"
import { codePointLength, truncateCodePoints } from "@/lib/text-length"
import { Button } from "@/ui/components/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/ui/components/dropdown-menu"
import { Input } from "@/ui/components/input"
import { Switch } from "@/ui/components/switch"
import {
  ChevronDownIcon,
  ChevronUpIcon,
  CopyIcon,
  CrosshairIcon,
  MoonIcon,
  PaletteIcon,
  PlusIcon,
  SunIcon,
  Trash2Icon,
  XIcon,
} from "@/ui/icons"
import {
  endThemePreview,
  previewTheme,
  selectThemeFamily,
} from "@/ui/lib/theme"
import {
  defaultThemeBackground,
  generateThemeColors,
  normalizeThemeColor,
  withDerivedAccentFamily,
  type ThemeAppearance,
  type ThemeColorRole,
} from "@/ui/lib/theme-colors"
import {
  customVariantLabel,
  newCustomThemeId,
  newThemeVariantId,
  normalizeVariantName,
  type CustomThemeVariant,
} from "@/ui/lib/theme-custom"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

export interface ThemeEditorSeed {
  /** The custom theme being edited; null creates a new one. */
  themeId: string | null
  name: string
  /** At least one. */
  variants: CustomThemeVariant[]
  selectedIndex: number
  /** Open in the two-color mode rather than with every role. */
  guided: boolean
}

/** Whether Inspect is picking, or its last pick found no theme color. */
type InspectState = "off" | "picking" | "miss"

interface EditorVariant extends CustomThemeVariant {
  /** The accent picked in guided mode, before adjusting its contrast. */
  chosenAccent?: string
}

const ROLE_LABELS = {
  background: message("Background"),
  surface: message("Surface"),
  surfaceRaised: message("Raised surface"),
  surfaceSunken: message("Sunken surface"),
  input: message("Input"),
  border: message("Border"),
  borderStrong: message("Strong border"),
  borderEmphasis: message("Emphasis border"),
  text: message("Text"),
  textMuted: message("Muted text"),
  textDim: message("Dim text"),
  textFaint: message("Faint text"),
  accent: message("Accent"),
  accentForeground: message("Text on accent"),
  accentHover: message("Accent hover"),
  accentActive: message("Accent pressed"),
  accentDim: message("Dim accent"),
  success: message("Success"),
  warning: message("Warning"),
  danger: message("Danger"),
  info: message("Info"),
  live: message("Live"),
} satisfies Record<ThemeColorRole, string>

const ROLE_GROUPS = [
  { label: message("Surfaces"), roles: THEME_COLOR_GROUPS.surfaces },
  { label: message("Borders"), roles: THEME_COLOR_GROUPS.borders },
  { label: message("Text"), roles: THEME_COLOR_GROUPS.text },
  { label: message("Accent"), roles: THEME_COLOR_GROUPS.accent },
  { label: message("Status"), roles: THEME_COLOR_GROUPS.status },
]

/**
 * Floating theme editor. Every change previews live on the page in the
 * appearance of the variant being edited; nothing is stored until Save. The
 * guided mode asks for a background and an accent and derives the rest,
 * Advanced exposes every role, and Inspect picks a role by clicking whatever
 * it paints.
 *
 * The edited theme is kept in plain signals rather than a form store: a
 * color picker drag writes on every pointer move, and each write only swaps
 * one variant object.
 */
export function ThemeEditor(props: {
  seed: ThemeEditorSeed
  onClose: () => void
}) {
  // Seeded once per opening; the caller remounts the editor for a new seed.
  const [selectedIndex, setSelectedIndex] = createSignal(
    () => props.seed.selectedIndex,
  )
  const [filter, setFilter] = createSignal("")
  const [collapsed, setCollapsed] = createSignal(false)
  const [inspect, setInspect] = createSignal<InspectState>("off")
  const [pickedRole, setPickedRole] = createSignal<ThemeColorRole | null>(null)
  const [name, setName] = createSignal(() => props.seed.name)
  const [variants, setVariants] = createSignal<EditorVariant[]>(
    () => props.seed.variants,
  )
  const [advanced, setAdvanced] = createSignal(() => !props.seed.guided)
  const [saving, setSaving] = createSignal(false)
  const [attempted, setAttempted] = createSignal(false)
  let nameInput: HTMLInputElement | undefined
  let variantNameInput: HTMLInputElement | undefined

  // Flagged once a save was blocked, until the name is filled in.
  const nameMissing = createMemo(() => attempted() && !name().trim())
  // Removing a variant always leaves at least one.
  const selected = createMemo(() => variants()[selectedIndex()]!)
  const appearance = createMemo(() => selected().appearance)
  const colors = createMemo(() => selected().colors)
  const full = createMemo(() => variants().length >= MAX_THEME_VARIANTS)
  const chosenAccent = () => selected().chosenAccent ?? colors().accent
  const title = () => (props.seed.themeId ? t("Edit theme") : t("Create theme"))

  createEffect(
    () => [appearance(), colors()] as const,
    ([shownAppearance, shownColors]) =>
      previewTheme(shownAppearance, shownColors),
  )
  onSettled(() => endThemePreview)

  const hovered = useThemeInspector(
    () => inspect() === "picking",
    (role) => {
      if (!role) {
        setInspect("miss")
        return
      }
      setAdvanced(true)
      setInspect("off")
      setCollapsed(false)
      setFilter("")
      setPickedRole(role)
      requestAnimationFrame(() =>
        document
          .querySelector(`[data-theme-field="${role}"]`)
          ?.scrollIntoView({ block: "nearest", behavior: "smooth" }),
      )
    },
    () => setInspect("off"),
  )

  async function save() {
    if (saving()) return
    setAttempted(true)
    const trimmed = name().trim()
    if (!trimmed || codePointLength(name()) > THEME_NAME_MAX_LENGTH) {
      setCollapsed(false)
      requestAnimationFrame(() => nameInput?.focus())
      return
    }
    const longVariant = variants().findIndex(
      (variant) =>
        codePointLength(variant.name ?? "") > THEME_VARIANT_NAME_MAX_LENGTH,
    )
    if (longVariant >= 0) {
      setCollapsed(false)
      setSelectedIndex(longVariant)
      requestAnimationFrame(() => variantNameInput?.focus())
      return
    }
    setSaving(true)
    try {
      const saved = await saveAccountTheme({
        id: props.seed.themeId ?? newCustomThemeId(),
        name: trimmed,
        variants: variants().map(({ id, name, appearance, colors }) => ({
          id,
          name: normalizeVariantName(name),
          appearance,
          colors,
        })),
        guided: !advanced(),
      })
      if (!props.seed.themeId) selectThemeFamily(saved.id)
      props.onClose()
    } catch (cause) {
      toast.error(t("Couldn't save theme"), {
        description: messageFromUnknown(cause) ?? undefined,
      })
    } finally {
      setSaving(false)
    }
  }

  function updateSelected(change: Partial<EditorVariant>) {
    const index = selectedIndex()
    setVariants((current) =>
      current.with(index, { ...current[index]!, ...change }),
    )
  }

  function updateGuided(background: string, accent: string) {
    updateSelected({
      colors: generateThemeColors(appearance(), background, accent),
      chosenAccent: accent,
    })
  }

  function updateRole(role: ThemeColorRole, value: string) {
    const next = { ...colors(), [role]: value }
    // The accent's hover, pressed, and text colors follow it; they can be
    // tuned again afterwards.
    updateSelected({
      colors: role === "accent" ? withDerivedAccentFamily(next) : next,
    })
  }

  function toggleAdvanced(next: boolean) {
    setAdvanced(next)
    // Guided fields pick up from wherever the hand edits left the palettes.
    if (!next) {
      setVariants((current) =>
        current.map((variant) => ({
          ...variant,
          chosenAccent: variant.colors.accent,
        })),
      )
    }
  }

  function insertVariant(variant: CustomThemeVariant, index: number) {
    setVariants((current) => current.toSpliced(index, 0, variant))
    setSelectedIndex(index)
  }

  /**
   * A fresh palette on the appearance's default background, keeping the
   * selected variant's accent. It joins the theme's other variants for that
   * appearance, light ones first.
   */
  function addVariant(target: ThemeAppearance) {
    const current = variants()
    const last = current.findLastIndex(
      (variant) => variant.appearance === target,
    )
    insertVariant(
      {
        id: newThemeVariantId(current),
        name: null,
        appearance: target,
        colors: generateThemeColors(
          target,
          defaultThemeBackground(target),
          colors().accent,
        ),
      },
      last >= 0 ? last + 1 : target === "light" ? 0 : current.length,
    )
  }

  function duplicateVariant() {
    const current = variants()
    const source = selected()
    const copiedName = source.name?.trim()
    insertVariant(
      {
        id: newThemeVariantId(current),
        appearance: source.appearance,
        colors: source.colors,
        name: copiedName
          ? truncateCodePoints(
              t("{theme} copy", { theme: copiedName }),
              THEME_VARIANT_NAME_MAX_LENGTH,
            )
          : null,
      },
      selectedIndex() + 1,
    )
  }

  function removeVariant() {
    const current = variants()
    if (current.length < 2) return
    const index = selectedIndex()
    setVariants(current.toSpliced(index, 1))
    setSelectedIndex(Math.min(index, current.length - 2))
  }

  const groups = createMemo(() => {
    const query = filter().trim().toLowerCase()
    return ROLE_GROUPS.map((group) => ({
      label: group.label,
      roles: group.roles.filter(
        (role) => !query || t(ROLE_LABELS[role]).toLowerCase().includes(query),
      ),
    })).filter((group) => group.roles.length > 0)
  })
  const status = createMemo(() => {
    const state = inspect()
    const picked = pickedRole()
    if (state === "picking")
      return t("Click anything to find its color. Esc cancels.")
    if (state === "miss") return t("That element doesn't use a theme color.")
    return picked ? t(ROLE_LABELS[picked]) : t("Changes preview live")
  })

  return (
    <>
      <section
        data-theme-editor=""
        aria-label={title()}
        class={cn(
          "bg-popover text-popover-foreground border-border fixed right-4 bottom-4 z-[60] flex w-[min(24rem,calc(100%-2rem))] flex-col overflow-hidden rounded-xl border shadow-lg",
          "max-h-[min(42rem,calc(100%-2rem))]",
          "max-md:bottom-[calc(var(--bottomnav-h)+env(safe-area-inset-bottom)+0.5rem)]",
        )}
      >
        <header class="border-border flex items-center gap-2 border-b py-2 pr-2 pl-3.5">
          <PaletteIcon class="text-accent size-4 shrink-0" />
          <div class="min-w-0 flex-1">
            <h2 class="truncate text-sm font-semibold">{title()}</h2>
            <p class="text-foreground-dim truncate text-xs" aria-live="polite">
              {status()}
            </p>
          </div>
          <Button
            type="button"
            variant={inspect() === "picking" ? "accent-outline" : "ghost"}
            size="sm"
            aria-pressed={inspect() === "picking" ? "true" : "false"}
            onClick={() =>
              setInspect((current) =>
                current === "picking" ? "off" : "picking",
              )
            }
          >
            <CrosshairIcon />
            {t("Inspect")}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={collapsed() ? t("Expand") : t("Collapse")}
            aria-expanded={!collapsed() ? "true" : "false"}
            onClick={() => setCollapsed((current) => !current)}
          >
            <Show
              when={collapsed()}
              fallback={<ChevronDownIcon class="size-4" />}
            >
              <ChevronUpIcon class="size-4" />
            </Show>
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t("Close")}
            onClick={() => props.onClose()}
          >
            <XIcon class="size-4" />
          </Button>
        </header>

        <Show when={!collapsed()}>
          <div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-3.5">
            <div class="grid grid-cols-[6.5rem_minmax(0,1fr)] items-center gap-x-3 gap-y-3">
              <label for="theme-editor-name" class="text-sm font-medium">
                {t("Theme name")}
              </label>
              <div class="flex flex-col gap-1.5">
                <LimitedInput
                  ref={(element) => (nameInput = element)}
                  id="theme-editor-name"
                  value={name()}
                  maxCharacters={THEME_NAME_MAX_LENGTH}
                  placeholder={t("e.g. Aurora")}
                  aria-invalid={nameMissing() ? "true" : undefined}
                  onInput={(event) => setName(event.currentTarget.value)}
                />
              </div>
              <span
                id="theme-editor-variants"
                class="self-start pt-1 text-sm font-medium"
              >
                {t("Variants")}
              </span>
              <div
                role="group"
                aria-labelledby="theme-editor-variants"
                class="flex min-w-0 flex-wrap items-center gap-1"
              >
                <For each={variants()} keyed={(variant) => variant.id}>
                  {(variant, index) => (
                    <button
                      type="button"
                      aria-pressed={
                        index() === selectedIndex() ? "true" : "false"
                      }
                      onClick={() => setSelectedIndex(index())}
                      class={cn(
                        "focus-visible:ring-ring flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md border px-2 text-xs font-medium outline-none focus-visible:ring-2",
                        index() === selectedIndex()
                          ? "border-accent-border bg-accent-soft text-foreground"
                          : "border-border text-foreground-dim hover:border-border-strong hover:text-foreground",
                      )}
                    >
                      <Show
                        when={variant().appearance === "light"}
                        fallback={<MoonIcon class="size-3.5 shrink-0" />}
                      >
                        <SunIcon class="size-3.5 shrink-0" />
                      </Show>
                      <span class="truncate">
                        {customVariantLabel(variants(), variant())}
                      </span>
                    </button>
                  )}
                </For>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={(triggerProps) => (
                      <Button
                        {...triggerProps}
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("Add variant")}
                        disabled={full()}
                      >
                        <PlusIcon class="size-4" />
                      </Button>
                    )}
                  />
                  <DropdownMenuContent align="start" sideOffset={6}>
                    <DropdownMenuItem onSelect={() => void addVariant("light")}>
                      <SunIcon /> {t("Light variant")}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void addVariant("dark")}>
                      <MoonIcon /> {t("Dark variant")}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
              <label
                for="theme-editor-variant-name"
                class="text-sm font-medium"
              >
                {t("Variant name")}
              </label>
              <div class="flex flex-col gap-1.5">
                <LimitedInput
                  ref={(element) => (variantNameInput = element)}
                  id="theme-editor-variant-name"
                  value={selected().name ?? ""}
                  maxCharacters={THEME_VARIANT_NAME_MAX_LENGTH}
                  placeholder={customVariantLabel(variants(), {
                    ...selected(),
                    name: null,
                  })}
                  onInput={(event) =>
                    updateSelected({ name: event.currentTarget.value })
                  }
                />
              </div>
            </div>

            <div class="flex flex-col gap-3">
              <div class="flex items-center gap-3">
                <span class="flex-1 text-sm font-medium">{t("Colors")}</span>
                <Show when={advanced()}>
                  <Input
                    value={filter()}
                    placeholder={t("Filter colors")}
                    aria-label={t("Filter colors")}
                    class="h-7 w-32 text-xs sm:h-7"
                    onInput={(event) => setFilter(event.currentTarget.value)}
                  />
                </Show>
                <label class="flex items-center gap-2 text-xs font-medium">
                  {t("Advanced")}
                  <Switch
                    size="sm"
                    checked={advanced()}
                    onCheckedChange={toggleAdvanced}
                  />
                </label>
              </div>

              <Show
                when={advanced()}
                fallback={
                  <div class="flex flex-col gap-1">
                    <p class="text-foreground-dim px-1.5 pb-1 text-xs">
                      {t("Pick two colors; Funkbild derives the rest.")}
                    </p>
                    <ColorField
                      colorRole="background"
                      guided
                      value={colors().background}
                      onChange={(value) => updateGuided(value, chosenAccent())}
                    />
                    <ColorField
                      colorRole="accent"
                      guided
                      value={chosenAccent()}
                      onChange={(value) =>
                        updateGuided(colors().background, value)
                      }
                    />
                  </div>
                }
              >
                <For each={groups()} keyed={(group) => group.label}>
                  {(group) => (
                    <div class="flex flex-col gap-1">
                      <h3 class="text-foreground-faint px-1.5 text-xs font-medium">
                        {t(group().label)}
                      </h3>
                      <For each={group().roles}>
                        {(role) => (
                          <ColorField
                            colorRole={role}
                            value={colors()[role]}
                            highlighted={pickedRole() === role}
                            onChange={(value) => updateRole(role, value)}
                          />
                        )}
                      </For>
                    </div>
                  )}
                </For>
              </Show>

              <div class="flex flex-wrap gap-1">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={full()}
                  onClick={duplicateVariant}
                >
                  <CopyIcon />
                  {t("Duplicate variant")}
                </Button>
                <Show when={variants().length > 1}>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={removeVariant}
                  >
                    <Trash2Icon />
                    {t("Remove variant")}
                  </Button>
                </Show>
              </div>
            </div>
          </div>
          <footer class="border-border flex items-center justify-end gap-2 border-t px-3.5 py-2.5">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => props.onClose()}
            >
              {t("Cancel")}
            </Button>
            <Button
              type="button"
              variant="primary"
              size="sm"
              disabled={saving()}
              onClick={() => void save()}
            >
              {props.seed.themeId ? t("Save theme") : t("Create theme")}
            </Button>
          </footer>
        </Show>
      </section>
      <Show when={hovered()}>
        {(rect) => (
          // A manual popover sits in the top layer, so the outline shows above
          // a modal dialog the editor may be inside, placed by the viewport.
          <div
            aria-hidden="true"
            popover="manual"
            ref={(element) => queueMicrotask(() => showPopover(element))}
            class="outline-accent pointer-events-none fixed inset-auto z-[100] m-0 overflow-visible rounded-sm border-0 bg-transparent p-0 outline-2 outline-offset-1"
            style={{
              left: `${rect().left}px`,
              top: `${rect().top}px`,
              width: `${rect().width}px`,
              height: `${rect().height}px`,
            }}
          />
        )}
      </Show>
    </>
  )
}

function showPopover(element: HTMLElement) {
  if (element.isConnected && !element.matches(":popover-open")) {
    element.showPopover()
  }
}

function ColorField(props: {
  colorRole: ThemeColorRole
  value: string
  guided?: boolean
  highlighted?: boolean
  onChange: (value: string) => void
}) {
  const id = () =>
    `theme-${props.guided ? "guided" : "color"}-${props.colorRole}`
  const label = () => t(ROLE_LABELS[props.colorRole])
  return (
    <div
      data-theme-field={props.colorRole}
      class={cn(
        "flex items-center gap-3 rounded-md px-1.5 py-1 transition-colors",
        props.highlighted && "bg-accent-soft",
      )}
    >
      <label
        for={id()}
        class="text-foreground-muted min-w-0 flex-1 truncate text-sm"
      >
        {label()}
      </label>
      <div class="w-40 shrink-0">
        <HexColorInput
          id={id()}
          value={props.value}
          label={label()}
          class="h-8 text-xs sm:h-8"
          commit={normalizeThemeColor}
          onChange={(color) => props.onChange(color.toLowerCase())}
        />
      </div>
    </div>
  )
}
