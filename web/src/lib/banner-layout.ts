/**
 * The game page's hero banner: the same 4:1 shape and 375px cap as the profile
 * banner, with a floor so the logo and stats keep room on narrow viewports.
 */
export const GAME_BANNER_HEIGHT_CLASS =
  "aspect-[4/1] min-h-[96px] max-h-[375px]"

/**
 * The profile page's banner: matches the 4:1 (1500x375) upload crop up to its
 * native height. Wider viewports cap at 375px while centering the whole banner
 * over a blurred full-bleed backdrop.
 */
export const PROFILE_PAGE_BANNER_HEIGHT_CLASS = "aspect-[4/1] max-h-[375px]"

/**
 * Strictly fixed banner aspect for the floating profile card and its settings
 * preview. Unlike `GAME_BANNER_HEIGHT_CLASS` (which the game-detail header pins
 * with min/max heights), this stays a single locked ratio so the rendered
 * banner always matches the crop boundary exactly (crop output is 1500×375).
 */
export const PROFILE_BANNER_ASPECT_CLASS = "aspect-[4/1]"
