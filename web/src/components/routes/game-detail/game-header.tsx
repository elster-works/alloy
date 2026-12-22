import { createSignal, Show } from "solid-js"

import type { GameListItem } from "@/api/schema.gen"
import { GameLogo } from "@/components/game/game-logo"
import { t, tp } from "@/i18n"
import { GAME_BANNER_HEIGHT_CLASS } from "@/lib/banner-layout"
import { gameDisplayName } from "@/lib/game-display-name"
import { formatCount } from "@/lib/number-format"
import { MediaPlaceholder } from "@/ui/components/media-placeholder"
import { cn } from "@/ui/lib/utils"

function releaseYear(releaseDate: string | null): number | null {
  if (!releaseDate) return null
  const year = new Date(releaseDate).getUTCFullYear()
  return Number.isFinite(year) ? year : null
}

export function GameHeader(props: { game: GameListItem }) {
  return (
    <header class="w-full min-w-0">
      <GameHeroBanner game={props.game} />
    </header>
  )
}

function GameHeroBanner(props: { game: GameListItem }) {
  // Image URLs that failed to load, so a game with new artwork retries it.
  const [failedUrls, setFailedUrls] = createSignal<readonly string[]>([])
  const headerUrl = () =>
    props.game.heroUrl && !failedUrls().includes(props.game.heroUrl)
      ? props.game.heroUrl
      : null
  const hasArt = () =>
    !!(headerUrl() ?? props.game.heroBlurHash ?? props.game.gridBlurHash)
  const logoUrl = () =>
    props.game.logoUrl && !failedUrls().includes(props.game.logoUrl)
      ? props.game.logoUrl
      : null
  const year = () => releaseYear(props.game.releaseDate)
  const name = () => gameDisplayName(props.game)
  const onImageError = (url: string) => {
    setFailedUrls((previous) =>
      previous.includes(url) ? previous : [...previous, url],
    )
  }

  return (
    <section
      class={cn(
        "bg-surface-raised relative w-full overflow-hidden",
        GAME_BANNER_HEIGHT_CLASS,
      )}
    >
      <MediaPlaceholder
        seed={props.game.slug ?? props.game.id}
        blurHash={props.game.heroBlurHash ?? props.game.gridBlurHash}
        shape="banner"
      />
      <Show when={headerUrl()}>
        {(url) => (
          <img
            src={url()}
            alt=""
            aria-hidden="true"
            class="absolute inset-0 size-full object-cover"
            decoding="async"
            onError={() => onImageError(url())}
          />
        )}
      </Show>
      <div
        aria-hidden="true"
        // The banner fades into the page so no seam shows above the toolbar;
        // over art, light themes keep a dark scrim under the white text.
        class={cn(
          "absolute inset-x-0 bottom-0 h-2/3 bg-gradient-to-t to-transparent",
          hasArt()
            ? "dark:from-background dark:via-background/60 from-black/90 via-black/50"
            : "from-background via-background/60",
        )}
      />
      <Show when={hasArt()}>
        {/* Shades the corner behind the logo and stats, so they hold up over
            bright key art. */}
        <div
          aria-hidden="true"
          class="absolute inset-y-0 left-0 w-2/3 bg-gradient-to-r from-black/60 via-black/25 to-transparent"
        />
        {/* A matching edge on the right, so key art with dark bands reads as
            framed rather than letterboxed. */}
        <div
          aria-hidden="true"
          class="absolute inset-y-0 right-0 w-1/4 bg-gradient-to-l from-black/45 to-transparent"
        />
      </Show>

      <div class="absolute inset-x-0 bottom-0 flex items-end gap-3 px-[var(--app-content-padding)] pb-7 sm:gap-4">
        <div class="flex min-w-0 flex-1 flex-col gap-3">
          <div class="flex min-w-0 items-center gap-3">
            <Show
              when={logoUrl()}
              fallback={
                <h1
                  class={cn(
                    "font-display min-w-0 truncate text-2xl max-sm:text-xl sm:text-3xl",
                    hasArt()
                      ? "text-white drop-shadow-[0_2px_12px_oklch(0_0_0_/_0.65)]"
                      : "text-foreground",
                  )}
                >
                  {name()}
                </h1>
              }
            >
              {(url) => (
                <GameLogo
                  src={url()}
                  name={name()}
                  variant="header"
                  onError={() => onImageError(url())}
                />
              )}
            </Show>
          </div>

          <div
            class={cn(
              "flex flex-wrap items-center gap-x-2 gap-y-1 text-[15px] font-medium",
              hasArt()
                ? "text-white/80 drop-shadow-[0_1px_6px_oklch(0_0_0_/_0.6)]"
                : "text-foreground-muted",
            )}
          >
            {/* The logo art shows the name as artwork; the heading carries it
                for assistive tech, so the page title never depends on an
                image and the name isn't printed twice. */}
            <Show when={logoUrl()}>
              <h1 class="sr-only">{name()}</h1>
            </Show>
            <HeroStat
              value={props.game.clipCount}
              label={tp(props.game.clipCount, "post", "posts")}
            />
            <Show when={year()}>
              {(value) => (
                <>
                  <HeroDot />
                  <span>
                    {t("Released")} {value()}
                  </span>
                </>
              )}
            </Show>
          </div>
        </div>
      </div>
    </section>
  )
}

function HeroStat(props: { value: number; label: string }) {
  return (
    <span class="inline-flex items-baseline gap-1">
      <span class="tabular-nums">{formatCount(props.value)}</span>
      <span>{props.label}</span>
    </span>
  )
}

function HeroDot() {
  return <span class="opacity-55">{"·"}</span>
}
