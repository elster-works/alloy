import type { JSX } from "@solidjs/web"
import { createSignal, Match, Show, Switch } from "solid-js"

import { t, tp } from "@/i18n"
import { gameHref, userProfileHref } from "@/lib/app-paths"
import { gameDisplayName } from "@/lib/game-display-name"
import { formatCount } from "@/lib/number-format"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { useImageLoaded } from "@/ui/hooks/use-image-loaded"
import { cn } from "@/ui/lib/utils"

import { GameLogo } from "./game-logo"

type GameCardData = {
  id: string
  name: string
  slug: string | null
  heroUrl: string | null
  heroBlurHash: string | null
  gridBlurHash: string | null
  logoUrl: string | null
  /** Public posts for the game; shown under the banner when present. */
  clipCount?: number
}

type GameCardLink =
  | { kind: "game"; slug: string }
  | { kind: "user-clips"; username: string; slug: string }

type GameCardProps = {
  game: GameCardData
  link?: GameCardLink
  class?: string
}

function GameCardBody(props: { game: GameCardData; name: string }) {
  const hero = useImageLoaded(() => props.game.heroUrl)
  // Scoped to the URL, so a card reused for another game retries its logo.
  const [failedLogoUrl, setFailedLogoUrl] = createSignal<string | null>(null)
  const heroSrc = () => (hero.status() === "error" ? null : props.game.heroUrl)
  const hasArt = () =>
    !!(heroSrc() ?? props.game.heroBlurHash ?? props.game.gridBlurHash)
  const logoSrc = () =>
    props.game.logoUrl && failedLogoUrl() !== props.game.logoUrl
      ? props.game.logoUrl
      : null

  return (
    <>
      {/* Anything painted under the hero tints its antialiased corner pixels,
          so the placeholder only stays until the hero covers it. */}
      <Show when={!hero.loaded()}>
        <MediaPlaceholder
          seed={props.game.slug ?? props.game.id}
          blurHash={props.game.heroBlurHash ?? props.game.gridBlurHash}
        />
      </Show>
      <Show when={heroSrc()}>
        {(src) => (
          <img
            ref={hero.ref}
            src={src()}
            alt=""
            aria-hidden="true"
            class="absolute inset-0 size-full object-cover"
            loading="lazy"
            decoding="async"
            onLoad={hero.markLoaded}
            onError={hero.markError}
          />
        )}
      </Show>
      <div
        aria-hidden="true"
        // Without art, only the middle clears up, so the name stands on it.
        class={cn(
          "absolute inset-0",
          hasArt()
            ? "bg-gradient-to-t from-black/70 via-black/25 to-black/15"
            : "bg-[radial-gradient(closest-side,var(--surface)_25%,transparent)]",
        )}
      />
      <div class="absolute inset-0 flex items-center justify-center p-4">
        <Show
          when={logoSrc()}
          fallback={
            <span
              class={cn(
                "line-clamp-2 px-2 text-center text-lg font-semibold tracking-[-0.02em] sm:text-xl",
                hasArt()
                  ? "text-white drop-shadow-[0_2px_12px_oklch(0_0_0_/_0.65)]"
                  : "text-foreground",
              )}
            >
              {props.name}
            </span>
          }
        >
          {(src) => (
            <GameLogo
              src={src()}
              name={props.name}
              variant="card"
              loading="lazy"
              onError={() => setFailedLogoUrl(src())}
            />
          )}
        </Show>
      </div>
    </>
  )
}

function userClipsHref(username: string, slug: string): string {
  const params = new URLSearchParams({ game: slug })
  return `${userProfileHref(username)}/all?${params.toString()}`
}

export function GameCard(props: GameCardProps) {
  const name = () => gameDisplayName(props.game)
  const surface = () =>
    cn(
      "group/game-card flex min-w-0 flex-col gap-2.5 rounded-lg",
      "focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-4 focus-visible:ring-offset-background focus-visible:outline-none",
      props.class,
    )
  const content = (): JSX.Element => (
    <>
      <div
        class={cn(
          "relative isolate aspect-video overflow-hidden rounded-lg",
          "ring-1 ring-white/[0.1] ring-inset",
        )}
      >
        <GameCardBody game={props.game} name={name()} />
        <span
          aria-hidden="true"
          class="pointer-events-none absolute inset-0 rounded-[inherit] ring-1 ring-white/10 transition-[box-shadow] duration-[var(--duration-fast)] ease-[var(--ease-out)] ring-inset group-hover/game-card:ring-2 group-hover/game-card:ring-white/35"
        />
      </div>
      <div class="flex min-w-0 flex-col gap-0.5">
        <span class="text-foreground text-md truncate leading-5 font-semibold tracking-[-0.01em]">
          {name()}
        </span>
        <Show when={props.game.clipCount !== undefined}>
          <span class="text-foreground-faint text-sm leading-5 tabular-nums">
            {tp(props.game.clipCount ?? 0, "{count} post", "{count} posts", {
              count: formatCount(props.game.clipCount ?? 0),
            })}
          </span>
        </Show>
      </div>
    </>
  )

  return (
    <Switch
      fallback={
        <article class={surface()} aria-label={name()}>
          {content()}
        </article>
      }
    >
      <Match when={props.link?.kind === "game" ? props.link : null} keyed>
        {(link) => (
          <a href={gameHref(link.slug)} aria-label={name()} class={surface()}>
            {content()}
          </a>
        )}
      </Match>
      <Match when={props.link?.kind === "user-clips" ? props.link : null} keyed>
        {(link) => (
          <a
            href={userClipsHref(link.username, link.slug)}
            aria-label={t("Show clips for {game}", { game: name() })}
            class={surface()}
          >
            {content()}
          </a>
        )}
      </Match>
    </Switch>
  )
}
