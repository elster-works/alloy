/**
 * Loads the clip viewer chunk, for the `(app)` layout's viewer slot and for
 * cards that warm it on hover or focus before the click that opens it.
 */
export async function loadClipViewer() {
  const module = await import("./clip-viewer-dialog")
  return { default: module.ClipViewerDialog }
}
