import { createSignal } from "solid-js"

import type { ScreenshotEdit } from "./screenshot-edit"

type Snapshot = { edit: ScreenshotEdit; aspectRatio: string }
// Keep immutable stacks so a step never copies the rest of a long edit history.
type Step = { value: Snapshot; next: Step | null }
type History = {
  past: Step | null
  present: Snapshot
  future: Step | null
  start: Snapshot | null
}

const same = (a: Snapshot, b: Snapshot) =>
  JSON.stringify(a) === JSON.stringify(b)

function record(
  past: Step | null,
  before: Snapshot,
  present: Snapshot,
): History {
  return {
    past: { value: before, next: past },
    present,
    future: null,
    start: null,
  }
}

function commit(state: History): History {
  if (!state.start) return state
  return same(state.start, state.present)
    ? { ...state, start: null }
    : record(state.past, state.start, state.present)
}

function move(state: History, undo: boolean): History {
  const { past, present, future } = state
  const step = undo ? past : future
  if (!step) return state
  return {
    past: undo ? step.next : { value: present, next: past },
    present: step.value,
    future: undo ? { value: present, next: future } : step.next,
    start: null,
  }
}

/**
 * Undo history for the screenshot editor. A run of `preview` changes (a
 * drag, a slider) collapses into one step on `commit`. `initial` seeds it
 * once; `snapshot`, `canUndo` and `canRedo` are accessors.
 */
export function useScreenshotHistory(
  initial: () => ScreenshotEdit,
  onChange: (edit: ScreenshotEdit) => void,
) {
  const [history, setHistory] = createSignal<History>(
    (previous) =>
      previous ?? {
        past: null,
        present: { edit: initial(), aspectRatio: "free" },
        future: null,
        start: null,
      },
  )
  // Multiple actions can run before Solid flushes the signal.
  let current: History | undefined
  const latest = () => current ?? history()
  const publish = (next: History) => {
    const changed = latest().present !== next.present
    current = next
    setHistory(next)
    if (changed) onChange(next.present.edit)
  }
  return {
    snapshot: () => history().present,
    canUndo: () => {
      const { past, start, present } = history()
      return past !== null || (start !== null && !same(start, present))
    },
    canRedo: () => history().future !== null && history().start === null,
    change(
      edit: ScreenshotEdit,
      aspectRatio = latest().present.aspectRatio,
      preview = false,
    ) {
      const state = preview ? latest() : commit(latest())
      const present = { edit, aspectRatio }
      if (same(state.present, present)) return publish(state)
      publish(
        preview
          ? { ...state, start: state.start ?? state.present, present }
          : record(state.past, state.present, present),
      )
    },
    commit: () => publish(commit(latest())),
    undo: () => publish(move(commit(latest()), true)),
    redo: () => publish(move(commit(latest()), false)),
  }
}
