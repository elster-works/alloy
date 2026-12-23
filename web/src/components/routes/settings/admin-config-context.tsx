import { query } from "@solidjs/router"
import type { JSX } from "@solidjs/web"
import type { Accessor } from "solid-js"
import {
  createContext,
  createMemo,
  createSignal,
  flush,
  snapshot,
  useContext,
} from "solid-js"

import { api } from "@/api/client"
import type { AdminConfig } from "@/api/schema.gen"
import { createForm, type Form } from "@/lib/form"
import { reloadPublicConfig } from "@/lib/public-config"
import { refreshAfterWrite } from "@/lib/refresh-after-write"

import { useSettingsSaveBar } from "./settings-save-context"

/** The admin runtime config (`getAdminConfig`). */
const getAdminConfig = query(() => api.getAdminConfig(), "adminConfig")

interface ApplyOptions {
  /** The write changed what the public auth config exposes. */
  authConfigChanged?: boolean
}

interface AdminConfigContextValue {
  /**
   * The loaded config. Async: read it under `<Loading>`; a failed load goes
   * to the nearest `<Errored>`. Panels pass the value down as a prop.
   */
  config: Accessor<AdminConfig>
  /**
   * Adopts the whole config a write answered with, so every panel follows
   * the saved values without a refetch.
   */
  apply: (updated: AdminConfig, options?: ApplyOptions) => void
}

const AdminConfigContext = createContext<AdminConfigContextValue>()

export function AdminConfigProvider(props: { children?: JSX.Element }) {
  // The query is the source of truth; panels write saved configs back
  // through `apply` rather than keeping a shadow copy each. A revalidated
  // query replaces what was applied.
  const [config, setConfig] = createSignal<AdminConfig>(() => getAdminConfig())

  const apply = (updated: AdminConfig, options?: ApplyOptions) => {
    setConfig(updated)
    // A panel mounted again soon reads the cache; keep it on the saved value.
    query.set(getAdminConfig.keyFor(), updated)
    if (options?.authConfigChanged) refreshAuthConfig()
  }

  return (
    <AdminConfigContext value={{ config, apply }}>
      {props.children}
    </AdminConfigContext>
  )
}

/** The enclosing {@link AdminConfigProvider}'s config. Throws outside one. */
export function useAdminConfigContext(): AdminConfigContextValue {
  return useContext(AdminConfigContext)
}

/** Immediate switches update public config as soon as the server accepts them. */
export function useAdminToggle<T>(save: (change: T) => Promise<AdminConfig>) {
  const { apply } = useAdminConfigContext()
  const [pending, setPending] = createSignal<T>()
  const [error, setError] = createSignal<unknown>(null)

  async function toggle(change: T) {
    if (pending() !== undefined) return
    setPending(() => change)
    setError(null)
    try {
      apply(await save(change), { authConfigChanged: true })
    } catch (cause) {
      setError(() => cause)
    } finally {
      setPending(undefined)
    }
  }

  return { toggle, pending, error }
}

interface AdminFormOptions<Values> extends ApplyOptions {
  draft: (config: AdminConfig) => Values
  save: (values: Values) => Promise<AdminConfig>
  afterSave?: () => void
  /** Override the raw comparison when the server normalizes draft values. */
  dirty?: (values: Values) => boolean
  validate?: (values: Values) => string | null
}

/**
 * Each form owns one slice of the config. Rebuild only when that slice
 * changes, so an unrelated save (including an immediate switch) keeps edits.
 * A successful save also resets the draft when normalization left the saved
 * value unchanged.
 */
export function createAdminForm<Values extends object>(
  options: AdminFormOptions<Values>,
) {
  const { config, apply } = useAdminConfigContext()
  const defaults = createMemo(() => options.draft(config()), {
    equals: (a, b) => JSON.stringify(a) === JSON.stringify(b),
  })
  const form = createMemo<Form<Values>>(() =>
    createForm({
      defaultValues: defaults(),
      onSubmit: async (value, current) => {
        const error = options.validate?.(value)
        if (error) throw new Error(error)
        const updated = await options.save(value)
        const draft = snapshot(current.values)
        // Applying config can replace the form. Replay later edits on the
        // live form, with the server's normalized values as Cancel's target.
        apply(updated, options)
        flush()
        const live = form()
        live.reset(options.draft(updated))
        for (const key in value) {
          if (JSON.stringify(draft[key]) !== JSON.stringify(value[key])) {
            live.setValue(key, draft[key])
          }
        }
        options.afterSave?.()
      },
    }),
  )
  const values = () => form().values
  const setValue: Form<Values>["setValue"] = (key, value) =>
    form().setValue(key, value)
  const valid = createMemo(() => !options.validate?.(values()))
  useSettingsSaveBar(form, {
    dirty: () => options.dirty?.(values()) ?? form().isDirty(),
    valid,
  })
  return { values, setValue, valid, saving: () => form().isSubmitting() }
}

/**
 * Reloads the public auth config, so sign-in options and browse guards
 * follow a saved change right away (the route guard re-runs on its change).
 */
function refreshAuthConfig(): void {
  void refreshAfterWrite("admin-config", async () => {
    await reloadPublicConfig()
  })
}
