/**
 * Sanitize a `?redirect=` target for the login page. Only same-origin absolute
 * paths are allowed: protocol-relative (`//host`) and backslash variants are
 * rejected so the value can never send the user to another origin.
 */
export function sanitizeLoginRedirect(cause: unknown): string | null {
  if (typeof cause !== "string" || !cause.startsWith("/")) return null
  // URL parsing drops tabs and line breaks, so "/\t/host" also means "//host".
  if (/^\/[\t\n\r]*[/\\]/.test(cause)) return null
  return cause
}
