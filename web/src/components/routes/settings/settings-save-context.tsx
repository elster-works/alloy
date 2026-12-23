import type { JSX } from "@solidjs/web"
import type { Accessor } from "solid-js"
import {
  createContext,
  createMemo,
  createSignal,
  flush,
  onSettled,
  useContext,
} from "solid-js"

import { t } from "@/i18n"
import type { Form } from "@/lib/form"
import { useActionFeedback } from "@/lib/use-action-feedback"

interface RegisteredForm {
  dirty: Accessor<boolean>
  saving: Accessor<boolean>
  valid: Accessor<boolean>
  save: () => Promise<void>
  discard: () => void
}

function createSettingsSaveStore() {
  // The list holds the cards' accessors, so the aggregate memos below track
  // each card's form directly; a registration only changes membership.
  const [forms, setForms] = createSignal<readonly RegisteredForm[]>([])
  const [attention, setAttention] = createSignal(0)
  const { feedback, run, reset } = useActionFeedback()

  const edited = createMemo(() => forms().filter((form) => form.dirty()))
  const dirty = () => edited().length > 0
  const saving = createMemo(() => forms().some((form) => form.saving()))
  const valid = createMemo(() => edited().every((form) => form.valid()))

  return {
    dirty,
    saving,
    valid,
    hasForms: () => forms().length > 0,
    attention,
    feedback,
    register: (form: RegisteredForm) => {
      setForms((list) => [...list, form])
      return () => setForms((list) => list.filter((entry) => entry !== form))
    },
    // Every blocked close or section change replays the save bar's flash.
    canLeave: () => {
      if (!dirty()) return true
      setAttention((count) => count + 1)
      return false
    },
    saveAll: async () => {
      if (saving() || !valid() || feedback().state === "pending") return
      await run(async () => {
        await Promise.all(edited().map((form) => form.save()))
        return !dirty()
      }, t("Couldn't save changes"))
    },
    discardAll: () => {
      reset()
      for (const form of edited()) form.discard()
    },
  }
}

const SettingsSaveContext =
  createContext<ReturnType<typeof createSettingsSaveStore>>()

// One shared bar per dialog. Keep it outside the content so it survives
// open and close transitions and handles Enter and the Save button alike.
export function SettingsSaveProvider(props: { children?: JSX.Element }) {
  const store = createSettingsSaveStore()

  return (
    <SettingsSaveContext value={store}>{props.children}</SettingsSaveContext>
  )
}

export function useSettingsSave() {
  return useContext(SettingsSaveContext)
}

/** The accessor follows a replaced form without registering it again. */
export function useSettingsSaveBar<Values>(
  form: Accessor<Form<Values>>,
  options: { dirty: Accessor<boolean>; valid?: Accessor<boolean> },
) {
  const store = useSettingsSave()
  onSettled(() =>
    store.register({
      dirty: options.dirty,
      saving: () => form().isSubmitting(),
      valid: options.valid ?? (() => form().canSubmit()),
      save: async () => {
        const current = form()
        if (await current.handleSubmit()) return
        // Validation errors appear beside their fields. Only a failed write
        // has a submit error to surface in the shared banner.
        flush()
        const cause = current.submitError()
        if (cause !== null && cause !== undefined) throw cause
      },
      discard: () => form().reset(),
    }),
  )
  return store
}
