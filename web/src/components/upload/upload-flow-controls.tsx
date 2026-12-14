import type { JSX } from "@solidjs/web"
import { createContext, useContext } from "solid-js"

import { useWebUploadAction, type WebUploadAction } from "./web-upload-action"

const WebUploadActionContext = createContext<WebUploadAction>()

export function useWebUploadActionContext(): WebUploadAction {
  return useContext(WebUploadActionContext)
}

/** One pick-and-publish flow per app shell. */
export function UploadFlowProvider(props: { children: JSX.Element }) {
  const webUploadAction = useWebUploadAction()

  return (
    <WebUploadActionContext value={webUploadAction}>
      {props.children}
    </WebUploadActionContext>
  )
}
