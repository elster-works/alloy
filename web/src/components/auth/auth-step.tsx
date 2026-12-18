import type { JSX } from "@solidjs/web"

/**
 * A heading and description over one step of a sign-in page (enroll,
 * recover, recovery key).
 */
export function AuthStep(props: {
  title: string
  description: string
  children?: JSX.Element
}) {
  return (
    <>
      <div class="mb-5">
        <h1 class="text-foreground text-xl font-semibold tracking-tight">
          {props.title}
        </h1>
        <p class="text-foreground-muted mt-1 text-sm leading-relaxed text-pretty">
          {props.description}
        </p>
      </div>
      {props.children}
    </>
  )
}
