import { createSignal, onSettled } from "solid-js"

import { createObjectUrl, revokeObjectUrl } from "@/lib/object-url"

import { GAME_ASSET_ROLES, type GameAssetRole } from "./admin-game-data"

const PREVIEW_LABEL = "game artwork preview"

type Change =
  | { kind: "file"; file: File; preview: string | null }
  | { kind: "url"; url: string; preview: string }
  | { kind: "remove" }

type Artwork = Partial<Record<GameAssetRole, Change>>

function releasePreview(change: Change | undefined) {
  if (change?.kind === "file") revokeObjectUrl(change.preview, PREVIEW_LABEL)
}

/** The dialog owns its file previews until a slot changes or the dialog closes. */
export function createGameArtwork() {
  // Cleanup and consecutive uploads can run before the next signal flush.
  const current: Artwork = {}
  const [staged, setStaged] = createSignal<Artwork>({})
  onSettled(() => () => {
    for (const change of Object.values(current)) releasePreview(change)
  })

  function stage(role: GameAssetRole, change: Change | null) {
    releasePreview(current[role])
    if (change) current[role] = change
    else delete current[role]
    setStaged({ ...current })
  }

  return {
    staged,
    stage,
    stageFile(role: GameAssetRole, file: File) {
      stage(role, {
        kind: "file",
        file,
        preview: createObjectUrl(file, PREVIEW_LABEL),
      })
    },
    /** Capture the pending writes in the editor's slot order. */
    changes() {
      const files: [GameAssetRole, File][] = []
      const urls: [GameAssetRole, string | null][] = []
      for (const role of GAME_ASSET_ROLES) {
        const change = current[role]
        if (!change) continue
        if (change.kind === "file") files.push([role, change.file])
        else urls.push([role, change.kind === "url" ? change.url : null])
      }
      return { files, urls }
    },
  }
}
