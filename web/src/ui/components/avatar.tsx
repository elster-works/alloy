import type { ComponentProps } from "@solidjs/web"
import {
  Avatar as AvatarPrimitive,
  AvatarFallback as AvatarFallbackPrimitive,
  AvatarImage as AvatarImagePrimitive,
} from "@ui-sdk/solid/avatar"
import { omit, Show } from "solid-js"

import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { UserIcon } from "@/ui/icons"
import { mergeRefs } from "@/ui/lib/merge-refs"
import { divSlot } from "@/ui/lib/styled"
import { cn, type WithClass } from "@/ui/lib/utils"

const avatarRootSizeClasses = [
  "data-[size=sm]:size-5",
  "data-[size=md]:size-7",
  "data-[size=nav]:size-8",
  "data-[size=lg]:size-9",
  "data-[size=xl]:size-12",
  "data-[size=2xl]:size-24",
]

type AvatarRootProps = WithClass<ComponentProps<typeof AvatarPrimitive>> & {
  size?: "sm" | "md" | "nav" | "lg" | "xl" | "2xl"
}

/**
 * UI SDK's Avatar keeps a loaded image on screen while a new `src` loads
 * and shows the fallback while nothing has loaded, so it needs no remount
 * per image.
 */
function AvatarRoot(props: AvatarRootProps) {
  const rest = omit(props, "class", "size")

  return (
    <AvatarPrimitive
      data-size={props.size ?? "md"}
      class={cn(
        "group/avatar relative inline-flex shrink-0 overflow-hidden select-none",
        "items-center justify-center rounded-full bg-neutral-200 text-foreground",
        ...avatarRootSizeClasses,
        props.class,
      )}
      {...rest}
    />
  )
}

/**
 * The image, with a muted mask over the fallback while a not-yet-seen image
 * loads, so the person glyph doesn't flash before the photo.
 */
function AvatarImage(
  props: WithClass<ComponentProps<typeof AvatarImagePrimitive>>,
) {
  const rest = omit(props, "class", "ref")
  const image = useImageLoaded(() => props.src || undefined)
  const showLoadingMask = () =>
    !!props.src && image.status() !== "loaded" && image.status() !== "error"
  // Native listeners leave the caller's onLoad/onError untouched.
  const track = (element: HTMLImageElement) => {
    image.ref(element)
    element.addEventListener("load", image.markLoaded)
    element.addEventListener("error", image.markError)
  }

  return (
    <>
      <AvatarImagePrimitive
        ref={mergeRefs(track, props.ref)}
        class={cn("size-full object-cover", props.class)}
        {...rest}
      />
      <Show when={showLoadingMask()}>
        <span
          aria-hidden="true"
          data-slot="avatar-image-loading"
          class="bg-muted absolute inset-0 z-10"
        />
      </Show>
    </>
  )
}

/**
 * Placeholder shown when a user has no avatar image: a person glyph on the
 * caller-supplied tint. Children are only for the rare non-user avatar.
 */
function AvatarFallback(
  props: WithClass<ComponentProps<typeof AvatarFallbackPrimitive>>,
) {
  const rest = omit(props, "class", "children")

  return (
    <AvatarFallbackPrimitive
      class={cn(
        "grid size-full place-items-center text-center leading-none",
        props.class,
      )}
      {...rest}
    >
      {props.children ?? <UserIcon aria-hidden="true" class="size-[55%]" />}
    </AvatarFallbackPrimitive>
  )
}

export type UserAvatar = {
  src?: string
  bg: string
  fg: string
}

/** Use the user's colors on the placeholder, and by default behind the photo. */
export function TintedAvatar(props: {
  avatar: UserAvatar
  alt?: string
  size?: AvatarRootProps["size"]
  class?: string
  "aria-hidden"?: "true"
  fallbackOnly?: boolean
  priority?: boolean
}) {
  const tint = () => ({ background: props.avatar.bg, color: props.avatar.fg })
  return (
    <AvatarRoot
      size={props.size}
      class={props.class}
      aria-hidden={props["aria-hidden"]}
      style={props.fallbackOnly ? undefined : tint()}
    >
      <Show when={props.avatar.src}>
        {(src) => (
          <AvatarImage
            src={src()}
            alt={props.alt ?? ""}
            fetchpriority={props.priority ? "high" : undefined}
            loading={props.priority ? "eager" : undefined}
          />
        )}
      </Show>
      <AvatarFallback style={tint()} />
    </AvatarRoot>
  )
}

const AvatarGroup = divSlot(
  "avatar-group",
  "group/avatar-group flex -space-x-2 *:data-[slot=avatar]:ring-2 *:data-[slot=avatar]:ring-background",
)

export { AvatarRoot as Avatar, AvatarFallback, AvatarGroup, AvatarImage }
