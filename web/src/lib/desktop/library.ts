import type { ClipPrivacy } from "@/api/schema.gen"

export interface LocalCapture {
  id: string
  title: string
  fileName: string
  mediaUrl: string
  thumbnailUrl: string | null
  kind: "replay" | "screenshot"
  gameName: string | null
  sizeBytes: number
  durationMs: number | null
  width: number | null
  height: number | null
  description: string | null
  tags: string | null
  privacy: ClipPrivacy | null
  trimStartMs: number | null
  trimEndMs: number | null
  createdAt: string
}

export interface LocalLibrary {
  outputFolder: string
  totalSizeBytes: number
  items: LocalCapture[]
}

export interface StagedImport {
  id: string
  fileName: string
  title: string
  sizeBytes: number
}

export interface LibraryDownload {
  clipId: string
  title: string
  status: "downloading" | "completed" | "failed"
  receivedBytes: number
  totalBytes: number | null
  error: string | null
}

export interface DesktopLibrary {
  getLibrary(): Promise<LocalLibrary>
  revealLibraryCapture(id: string): Promise<void>
  deleteLibraryCapture(id: string): Promise<void>
  updateLibraryCapture(patch: {
    id: string
    title: string
  }): Promise<{ id: string }>
  importLibraryFile(): Promise<StagedImport | null>
  commitStagedLibraryImport(request: {
    id: string
    title: string
    gameName: string
    gameIconUrl: string | null
  }): Promise<{ id: string }>
  discardStagedLibraryImport(id: string): Promise<void>
  exportLibraryCapture(request: {
    id: string
    segments: { startMs: number; endMs: number }[]
    allowServerTrim: boolean
  }): Promise<{
    id: string
    mediaUrl: string
    fileName: string
    contentType: string
    sizeBytes: number
  }>
  releaseLibraryExport(id: string): Promise<void>
  downloadClip(request: {
    clipId: string
    title: string
    sizeBytes: number | null
    durationMs: number | null
    width: number | null
    height: number | null
    gameName: string | null
  }): Promise<LibraryDownload>
  listClipDownloads(): Promise<LibraryDownload[]>
  cancelClipDownload(clipId: string): Promise<void>
}
