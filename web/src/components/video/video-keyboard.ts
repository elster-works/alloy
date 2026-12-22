const KEYBOARD_SEEK_SECONDS = 5
const KEYBOARD_LONG_SEEK_SECONDS = 10
const KEYBOARD_VOLUME_STEP = 0.1

export type VideoKeyCommand = {
  togglePlay: () => void
  toggleMute: () => void
  seekBy: (delta: number) => void
  seekTo: (seconds: number) => void
  seekPercent: (percent: number) => void
  volumeBy: (delta: number) => void
  toggleFullscreen: () => void
}

/**
 * Widgets that move with the arrow keys, type ahead with letters and digits,
 * or pick with Space.
 */
const KEYBOARD_WIDGET_SELECTOR = [
  "input",
  "select",
  "textarea",
  ...[
    "combobox",
    "grid",
    "listbox",
    "menu",
    "menubar",
    "radiogroup",
    "searchbox",
    "slider",
    "spinbutton",
    "tablist",
    "textbox",
    "tree",
  ].map((role) => `[role='${role}']`),
].join(",")

/** Text fields, sliders, menus and the like handle their own keys. */
export function ownsKeyboardInput(target: HTMLElement): boolean {
  return (
    target.isContentEditable ||
    target.closest(KEYBOARD_WIDGET_SELECTOR) !== null
  )
}

function isSpaceKey(e: KeyboardEvent): boolean {
  return e.key === " " || e.code === "Space"
}

/**
 * Whether the shortcuts of a player may take a key pressed while focus is
 * inside it, or the focused control needs the key itself.
 */
function playerMayTakeKey(event: KeyboardEvent, player: HTMLElement): boolean {
  const { target } = event
  if (target === player) return true
  if (!(target instanceof HTMLElement) || ownsKeyboardInput(target)) {
    return false
  }
  if (!target.closest("button, a[href], [role='button']")) return true
  if (event.key === "Enter") return false
  // Letter shortcuts such as K reach the player from its buttons too. Space
  // activates the focused button, Mute or Fullscreen included, unless the
  // browser shows no focus ring because the mouse put the focus there.
  // Chromium shows one from the first key press on.
  return !isSpaceKey(event) || !target.matches(":focus-visible")
}

/**
 * The player's `keydown` handler. It listens on the player itself, so letter
 * and digit shortcuts work only while focus is inside that player (WCAG 2.2,
 * 2.1.4 Character Key Shortcuts) and never act on, or move focus to, a player
 * somebody isn't using.
 */
export function handlePlayerKeyDown(
  event: KeyboardEvent,
  player: HTMLElement,
  command: VideoKeyCommand,
  options: { enableHorizontalSeek?: boolean } = {},
): void {
  if (!playerMayTakeKey(event, player)) return
  if (!handleVideoKeyCommand(event, command, options)) return
  // Some browsers still press a focused button when Space is released, so
  // focus moves off the button to the player around it.
  if (isSpaceKey(event) && event.target !== player) {
    player.focus({ preventScroll: true })
  }
}

/**
 * Whether a key was pressed on the page itself: no control or dialog has
 * focus that could want it.
 */
export function isPageKeyPress(event: KeyboardEvent): boolean {
  if (event.defaultPrevented) return false
  if (event.altKey || event.ctrlKey || event.metaKey) return false
  const { target } = event
  return !(
    target instanceof HTMLElement &&
    (ownsKeyboardInput(target) ||
      target.closest(
        "button, summary, a[href], [role='dialog'], [role='alertdialog'], [tabindex]:not([tabindex='-1'])",
      ))
  )
}

function handleVideoKeyCommand(
  e: KeyboardEvent,
  command: VideoKeyCommand,
  options: { enableHorizontalSeek?: boolean } = {},
): boolean {
  if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey) return false
  const key = e.key.toLowerCase()
  const enableHorizontalSeek = options.enableHorizontalSeek ?? true

  if (isSpaceKey(e) || key === "k") {
    e.preventDefault()
    command.togglePlay()
    return true
  }
  if (enableHorizontalSeek && e.key === "ArrowLeft") {
    e.preventDefault()
    command.seekBy(-KEYBOARD_SEEK_SECONDS)
    return true
  }
  if (enableHorizontalSeek && e.key === "ArrowRight") {
    e.preventDefault()
    command.seekBy(KEYBOARD_SEEK_SECONDS)
    return true
  }
  if (key === "j") {
    e.preventDefault()
    command.seekBy(-KEYBOARD_LONG_SEEK_SECONDS)
    return true
  }
  if (key === "l") {
    e.preventDefault()
    command.seekBy(KEYBOARD_LONG_SEEK_SECONDS)
    return true
  }
  if (e.key === "ArrowUp") {
    e.preventDefault()
    command.volumeBy(KEYBOARD_VOLUME_STEP)
    return true
  }
  if (e.key === "ArrowDown") {
    e.preventDefault()
    command.volumeBy(-KEYBOARD_VOLUME_STEP)
    return true
  }
  if (e.key === "Home") {
    e.preventDefault()
    command.seekTo(0)
    return true
  }
  if (e.key === "End") {
    e.preventDefault()
    command.seekTo(Number.POSITIVE_INFINITY)
    return true
  }
  if (/^[0-9]$/.test(key)) {
    e.preventDefault()
    command.seekPercent(Number(key) / 10)
    return true
  }
  if (key === "m") {
    e.preventDefault()
    command.toggleMute()
    return true
  }
  if (key === "f") {
    e.preventDefault()
    command.toggleFullscreen()
    return true
  }

  return false
}
