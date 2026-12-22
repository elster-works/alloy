import { createSignal, For, Show } from "solid-js"

import { t, tp } from "@/i18n"
import { saveAccountTheme } from "@/lib/account-themes"
import { errorMessage } from "@/lib/error-message"
import { Button } from "@/ui/components/button"
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogClose,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/ui/components/responsive-dialog"
import { Textarea } from "@/ui/components/textarea"
import { CircleAlertIcon, FileUpIcon, PlusIcon } from "@/ui/icons"
import { getThemeState, selectThemeFamily } from "@/ui/lib/theme"
import {
  importThemeSources,
  newCustomThemeId,
  uniqueThemeName,
} from "@/ui/lib/theme-custom"
import { toast } from "@/ui/lib/toast"
import { cn } from "@/ui/lib/utils"

const THEME_JSON_PLACEHOLDER = `{
  "version": 2,
  "name": "Aurora",
  "variants": [
    { "appearance": "light",
      "colors": { "background": "#f7f8fb", "accent": "#0369a1" } },
    { "name": "Midnight", "appearance": "dark",
      "colors": { "background": "#10131a", "accent": "#7dd3fc" } }
  ]
}`

/**
 * Adds themes from Funkbild theme files, chosen as files or pasted as JSON.
 * Files are added as soon as they're picked; pasted JSON waits for the
 * button.
 */
export function ThemeImportDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <ResponsiveDialog open={props.open} onOpenChange={props.onOpenChange}>
      <ResponsiveDialogContent variant="secondary" class="sm:max-w-xl">
        {/* The popup unmounts on close, so each opening starts empty. */}
        <ThemeImportForm onDone={() => props.onOpenChange(false)} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  )
}

function ThemeImportForm(props: { onDone: () => void }) {
  const [text, setText] = createSignal("")
  const [dragging, setDragging] = createSignal(false)
  const [adding, setAdding] = createSignal(false)
  const [errors, setErrors] = createSignal<string[]>([])
  let fileInput: HTMLInputElement | undefined

  async function add(input: string | FileList | null | undefined) {
    if (!input?.length || adding()) return
    setAdding(true)
    try {
      const sources =
        typeof input === "string"
          ? [{ text: input, name: null }]
          : await Promise.all(
              Array.from(input, async (file) => ({
                name: file.name,
                text: await file.text(),
              })),
            )
      const { themes, errors: failures } = importThemeSources(sources)
      const names = getThemeState().customThemes.map((theme) => theme.name)
      const added: string[] = []
      for (const draft of themes) {
        const name = uniqueThemeName(draft.name, names)
        try {
          const saved = await saveAccountTheme({
            ...draft,
            id: newCustomThemeId(),
            name,
            guided: false,
          })
          names.push(saved.name)
          added.push(saved.id)
        } catch (cause) {
          // A full account or offline server would also reject the rest.
          failures.push(
            t("{file}: {error}", {
              file: name,
              error: errorMessage(cause, t("Couldn't save theme")),
            }),
          )
          break
        }
      }
      setErrors(failures)
      const [first] = added
      if (!first) return
      selectThemeFamily(first)
      toast.success(
        tp(added.length, "Added {count} theme", "Added {count} themes"),
      )
      if (!failures.length) {
        setText("")
        props.onDone()
      }
    } catch (cause) {
      setErrors([errorMessage(cause, t("Couldn't save theme"))])
    } finally {
      setAdding(false)
    }
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        event.stopPropagation()
        if (text().trim()) void add(text())
      }}
    >
      <ResponsiveDialogHeader>
        <ResponsiveDialogTitle>{t("Add a theme")}</ResponsiveDialogTitle>
        <ResponsiveDialogDescription>
          {t("Import Funkbild theme files into your account.")}
        </ResponsiveDialogDescription>
      </ResponsiveDialogHeader>
      <ResponsiveDialogBody class="flex flex-col gap-4">
        <div
          onDragOver={(event) => {
            event.preventDefault()
            setDragging(true)
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={(event) => {
            event.preventDefault()
            setDragging(false)
            void add(event.dataTransfer?.files)
          }}
          class={cn(
            "flex items-center gap-3 rounded-lg border border-dashed p-3 transition-colors",
            dragging() ? "border-accent bg-accent-soft" : "border-border",
          )}
        >
          <div class="min-w-0 flex-1">
            <p class="text-sm font-medium">{t("Theme files")}</p>
            <p class="text-foreground-dim text-xs">
              {t("Drop Funkbild theme .json files here.")}
            </p>
          </div>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            disabled={adding()}
            onClick={() => fileInput?.click()}
          >
            <FileUpIcon />
            {t("Choose files")}
          </Button>
          <input
            ref={(element) => (fileInput = element)}
            type="file"
            accept=".json,application/json"
            multiple
            hidden
            onChange={(event) => {
              void add(event.currentTarget.files)
              event.currentTarget.value = ""
            }}
          />
        </div>

        <div class="flex flex-col gap-1.5">
          <label for="theme-import-json" class="text-sm font-medium">
            {t("Theme JSON")}
          </label>
          <Textarea
            id="theme-import-json"
            value={text()}
            spellcheck={false}
            placeholder={THEME_JSON_PLACEHOLDER}
            class="min-h-48 font-mono text-xs"
            onInput={(event) => setText(event.currentTarget.value)}
          />
          <p class="text-foreground-dim text-xs">
            {t(
              "Colors you leave out are derived from the background and accent.",
            )}
          </p>
        </div>

        <Show when={errors().length > 0}>
          <ul role="alert" class="text-destructive flex flex-col gap-1 text-sm">
            <For each={errors()}>
              {(error) => (
                <li class="flex items-start gap-2">
                  <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
                  <span class="min-w-0 break-words">{error}</span>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </ResponsiveDialogBody>
      <ResponsiveDialogFooter>
        <ResponsiveDialogClose
          render={(closeProps) => (
            <Button {...closeProps} type="button" variant="ghost" />
          )}
        >
          {t("Cancel")}
        </ResponsiveDialogClose>
        <Button
          type="submit"
          variant="primary"
          disabled={!text().trim() || adding()}
        >
          <PlusIcon />
          {t("Add theme")}
        </Button>
      </ResponsiveDialogFooter>
    </form>
  )
}
