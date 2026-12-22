import type { ComponentProps } from "@solidjs/web"
import {
  Toast,
  ToastAction,
  ToastClose,
  ToastDescription,
  ToastRegion,
  ToastTitle,
} from "@ui-sdk/solid/toast"
import { Match, omit, Show, Switch } from "solid-js"

import { t } from "@/i18n"
import {
  CircleCheckIcon,
  InfoIcon,
  Loader2Icon,
  OctagonXIcon,
  TriangleAlertIcon,
  XIcon,
} from "@/ui/icons"
import { cssVariables } from "@/ui/lib/css-properties"
import { appToaster } from "@/ui/lib/toast"
import { cn, type WithClass } from "@/ui/lib/utils"

type ToasterProps = Omit<
  WithClass<ComponentProps<typeof ToastRegion>>,
  "children" | "toaster"
>

/**
 * Shows the toasts `toast` from lib/toast queues: bottom-right, up to five,
 * stacked behind the newest until the stack is hovered or focused. Mount it
 * once at the app root. The look lives with the `.funkbild-toast*` rules in
 * styles/globals.css.
 */
function FunkbildToaster(props: ToasterProps) {
  const rest = omit(props, "class", "style")

  return (
    <ToastRegion
      toaster={appToaster}
      side="bottom"
      align="end"
      maxVisible={5}
      class={cn("toaster group funkbild-toaster", props.class)}
      style={cssVariables({
        "--width": "380px",
        "font-family": "var(--font-sans)",
      })}
      {...rest}
    >
      {(toast) => (
        <Toast class="funkbild-toast">
          <Show when={toast.type !== "default"}>
            <span data-icon="" class="funkbild-toast-icon">
              <Switch>
                <Match when={toast.type === "success"}>
                  <CircleCheckIcon class="size-4" />
                </Match>
                <Match when={toast.type === "info"}>
                  <InfoIcon class="size-4" />
                </Match>
                <Match when={toast.type === "warning"}>
                  <TriangleAlertIcon class="size-4" />
                </Match>
                <Match when={toast.type === "error"}>
                  <OctagonXIcon class="size-4" />
                </Match>
                <Match when={toast.type === "loading"}>
                  <Loader2Icon class="size-4 animate-spin" />
                </Match>
              </Switch>
            </span>
          </Show>
          <div data-content="">
            <ToastTitle class="funkbild-toast-title" />
            <ToastDescription class="funkbild-toast-description" />
          </div>
          <Show when={toast.action}>
            <ToastAction class="funkbild-toast-action" />
          </Show>
          <ToastClose class="funkbild-toast-close" aria-label={t("Close")}>
            <XIcon class="size-3" stroke-width={2.25} />
          </ToastClose>
        </Toast>
      )}
    </ToastRegion>
  )
}

export { FunkbildToaster as Toaster }
