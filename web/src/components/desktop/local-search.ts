import { createSignal } from "solid-js"

// Keep local file searches out of the server-backed suggestions and URLs.
export const [localQuery, setLocalQuery] = createSignal("")
