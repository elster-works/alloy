import { createEffect, createMemo, createSignal, type Accessor } from "solid-js"

import { api } from "@/api/client"
import type { GameOption } from "@/lib/game-queries"
import { getInstanceInfo } from "@/lib/instance-queries"

import { extractIdentificationFrames } from "./extract-identification-frames"
import type { SelectedFile } from "./new-clip-helpers"

const MAX_SUGGESTIONS = 3

export interface GameSuggestion {
  game: GameOption
  /** From 0 to 1. */
  confidence: number
}

export interface GameIdentificationState {
  identifying: boolean
  /** Best first; only suggestions that can be picked. */
  suggestions: GameSuggestion[]
}

type IdentificationRun =
  | { file: File; status: "identifying" }
  | { file: File; status: "done"; suggestions: GameSuggestion[] }

const IDLE: GameIdentificationState = { identifying: false, suggestions: [] }

/**
 * Asks the server which game a picked file shows, once per file, while
 * `active` holds and the instance has a classifier. Turning `active` off
 * aborts a run in progress. Every failure ends with no suggestions.
 */
export function useGameIdentification(
  selected: Accessor<SelectedFile>,
  active: Accessor<boolean>,
): Accessor<GameIdentificationState> {
  const request = createMemo<SelectedFile | null>(
    () => (active() ? selected() : null),
    { equals: (a, b) => a?.file === b?.file },
  )
  const [run, setRun] = createSignal<IdentificationRun | null>(null)
  let finished: File | null = null

  createEffect(request, (next) => {
    if (!next || finished === next.file) return
    const { file, contentType } = next
    const controller = new AbortController()
    const { signal } = controller
    void identify(file, contentType, signal, () =>
      setRun({ file, status: "identifying" }),
    )
      .catch(() => [])
      .then((suggestions) => {
        if (signal.aborted) return
        finished = file
        setRun({ file, status: "done", suggestions })
      })
    return () => controller.abort()
  })

  return createMemo(() => {
    const current = request()
    const state = run()
    if (!current || state?.file !== current.file) return IDLE
    return state.status === "identifying"
      ? { identifying: true, suggestions: [] }
      : { identifying: false, suggestions: state.suggestions }
  })
}

async function identify(
  file: File,
  contentType: string,
  signal: AbortSignal,
  onStart: () => void,
): Promise<GameSuggestion[]> {
  const instance = await getInstanceInfo()
  if (!instance.gameIdentificationEnabled || signal.aborted) return []
  onStart()
  const frames = await extractIdentificationFrames(file, contentType, signal)
  if (frames.length === 0) return []
  const body = new FormData()
  frames.forEach((frame, index) =>
    body.append("frames", frame, `frame-${index}.jpg`),
  )
  const response = await api.identifyGame({ body, signal })
  if (response.isOutOfDistribution) return []
  return response.items
    .flatMap(({ game, catalogMatch, confidence }) => {
      const option = game ?? catalogMatch
      return option ? [{ game: option, confidence }] : []
    })
    .slice(0, MAX_SUGGESTIONS)
}
