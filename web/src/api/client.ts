// The typed client for the v1 API, keyed by operationId:
//
//   const clip = await api.getClip({ path: { clipId } })
//   const page = await api.listFeed({ query: { sort: "top" } })
//   <img src={apiUrl("getClipThumbnail", { path: { clipId }, query: { v } })} />
//
// Types and the method/path table come from api/openapi.yaml
// (`pnpm gen:api`). Conventions the client relies on are in api/README.md:
// JSON bodies, the `{ error: { code, message, details? } }` envelope, 204 for
// actions without a result, raw bytes for uploads.

import {
  OPERATIONS,
  type OperationId,
  type Operations,
  type RawBody,
} from "./schema.gen"

const API_BASE = "/api/v1"

type QueryValue = string | number | boolean | null | undefined
type PathParams = Readonly<Record<string, string | number>>
type QueryParams = Readonly<Record<string, QueryValue | readonly QueryValue[]>>

interface RequestOptions {
  signal?: AbortSignal
  /** Content type of a raw body (uploads). JSON and FormData set their own. */
  contentType?: string
  /** Let the request outlive the page, for writes sent while leaving it. */
  keepalive?: boolean
}

type PathInput<K extends OperationId> = Operations[K] extends {
  path: infer Path
}
  ? { path: Path }
  : { path?: undefined }

type QueryInput<K extends OperationId> = Operations[K] extends {
  query: infer Query
}
  ? { query: Query }
  : Operations[K] extends { query?: infer Query }
    ? { query?: Query }
    : { query?: undefined }

type BodyInput<K extends OperationId> = Operations[K] extends {
  body: infer Body
}
  ? { body: Body }
  : Operations[K] extends { body?: infer Body }
    ? { body?: Body }
    : { body?: undefined }

type ApiRequest<K extends OperationId> = PathInput<K> &
  QueryInput<K> &
  BodyInput<K> &
  RequestOptions

type ApiResponse<K extends OperationId> = Operations[K]["response"]

/** Operations with nothing required can be called without an argument. */
type ApiArgs<K extends OperationId> =
  Partial<ApiRequest<K>> extends ApiRequest<K>
    ? [request?: ApiRequest<K>]
    : [request: ApiRequest<K>]

type Api = {
  readonly [K in OperationId]: (...args: ApiArgs<K>) => Promise<ApiResponse<K>>
}

/**
 * A non-2xx answer. `code` is the stable snake_case identifier to branch on;
 * `message` is English text for logs and fallbacks (see `errorMessage` in
 * `@/lib/error-message` for the translated, user-facing text).
 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details: unknown
  /** Seconds from `Retry-After`, on `429 rate_limited`. */
  readonly retryAfterSec: number | null

  constructor(
    status: number,
    code: string,
    message: string,
    details: unknown,
    retryAfterSec: number | null,
  ) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.code = code
    this.details = details
    this.retryAfterSec = retryAfterSec
  }
}

/** True for an `ApiError`, optionally only one of the given codes. */
export function isApiError(
  error: unknown,
  ...codes: string[]
): error is ApiError {
  if (!(error instanceof ApiError)) return false
  return codes.length === 0 || codes.includes(error.code)
}

/** A request that never reached the server (offline, DNS, aborted). */
export function isNetworkError(error: unknown): boolean {
  return error instanceof TypeError
}

type UnauthorizedListener = (error: ApiError) => void
let unauthorizedListener: UnauthorizedListener | null = null

/** Called for every `401`, so the app can re-check a session that ended. */
export function onUnauthorized(listener: UnauthorizedListener | null): void {
  unauthorizedListener = listener
}

interface UrlInput {
  path?: PathParams
  query?: QueryParams
}

function buildUrl(operation: OperationId, input: UrlInput | undefined): string {
  const template = OPERATIONS[operation][1]
  const path = template.replace(/\{(\w+)\}/g, (_match, name: string) => {
    const value = input?.path?.[name]
    if (value === undefined) {
      throw new Error(`${operation}: missing path parameter "${name}"`)
    }
    return encodeURIComponent(String(value))
  })

  const search = new URLSearchParams()
  for (const [name, value] of Object.entries(input?.query ?? {})) {
    const values: readonly QueryValue[] = Array.isArray(value) ? value : [value]
    for (const item of values) {
      if (item !== null && item !== undefined) search.append(name, String(item))
    }
  }
  const query = search.toString()
  return query ? `${API_BASE}${path}?${query}` : `${API_BASE}${path}`
}

type UrlArgs<K extends OperationId> =
  Partial<PathInput<K> & QueryInput<K>> extends PathInput<K> & QueryInput<K>
    ? [input?: PathInput<K> & QueryInput<K>]
    : [input: PathInput<K> & QueryInput<K>]

type ApiUrl = <K extends OperationId>(
  operation: K,
  ...args: UrlArgs<K>
) => string

/**
 * The URL of an operation, for places the browser fetches itself: `<img>`,
 * `<video>`, downloads, `EventSource`.
 */
// SAFETY: `ApiUrl` narrows `buildUrl`'s input to the path and query the spec
// declares for the operation; both are plain string/number records.
const apiUrl = buildUrl as ApiUrl

function isRawBody(body: unknown): body is RawBody {
  return (
    body instanceof Blob ||
    body instanceof ArrayBuffer ||
    body instanceof FormData
  )
}

interface ErrorEnvelope {
  code: string
  message: string
  details: unknown
}

function parseErrorEnvelope(payload: unknown): ErrorEnvelope | null {
  if (typeof payload !== "object" || payload === null) return null
  if (!("error" in payload)) return null
  const error = payload.error
  if (typeof error !== "object" || error === null) return null
  if (!("code" in error) || typeof error.code !== "string") return null
  const message =
    "message" in error && typeof error.message === "string" ? error.message : ""
  return {
    code: error.code,
    message,
    details: "details" in error ? error.details : undefined,
  }
}

export function retryAfterSeconds(header: string | null): number | null {
  const seconds = Number(header)
  return Number.isFinite(seconds) && seconds > 0 ? seconds : null
}

/** Upload parts use XHR for progress events. Both transports share the API error envelope. */
export function apiErrorFromResponse(
  response: Response | XMLHttpRequest,
  text: string,
): ApiError {
  let envelope: ErrorEnvelope | null = null
  try {
    envelope = parseErrorEnvelope(JSON.parse(text))
  } catch {
    // A proxy or crash answered without the JSON envelope.
  }
  const retryAfter =
    "getResponseHeader" in response
      ? response.getResponseHeader("Retry-After")
      : response.headers.get("Retry-After")
  return new ApiError(
    response.status,
    envelope?.code ?? `http_${response.status}`,
    envelope?.message || response.statusText || `HTTP ${response.status}`,
    envelope?.details,
    retryAfterSeconds(retryAfter),
  )
}

interface AnyRequest extends UrlInput, RequestOptions {
  body?: unknown
}

async function send(
  operation: OperationId,
  request: AnyRequest | undefined,
): Promise<unknown> {
  const headers = new Headers({ Accept: "application/json" })
  const init: RequestInit = {
    method: OPERATIONS[operation][0],
    headers,
    credentials: "same-origin",
  }
  if (request?.signal) init.signal = request.signal
  if (request?.keepalive) init.keepalive = true

  const body = request?.body
  if (isRawBody(body)) {
    init.body = body
    // fetch writes the multipart boundary itself for FormData.
    if (!(body instanceof FormData)) {
      const type =
        request?.contentType || (body instanceof Blob ? body.type : "")
      headers.set("Content-Type", type || "application/octet-stream")
    }
  } else if (body !== undefined) {
    init.body = JSON.stringify(body)
    headers.set("Content-Type", "application/json")
  }

  const response = await fetch(buildUrl(operation, request), init)
  if (!response.ok) {
    const error = apiErrorFromResponse(
      response,
      await response.text().catch(() => ""),
    )
    if (error.status === 401) unauthorizedListener?.(error)
    throw error
  }
  if (response.status === 204) return undefined
  const type = response.headers.get("Content-Type") ?? ""
  return type.includes("application/json") ? response.json() : response
}

/**
 * `api.<operationId>(request)` for every operation in the spec. Resolves
 * with the decoded JSON body, `undefined` for `204`, or the `Response` for
 * non-JSON answers; rejects with `ApiError` for any non-2xx status.
 */
// SAFETY: the proxy answers every property with a function that forwards to
// `send`, and `Api` only has operationId keys, so each key is an OperationId.
// The resolved value is the JSON the spec declares for that operation.
const api = new Proxy(
  {},
  {
    get: (_target, operation: OperationId) => (request?: AnyRequest) =>
      send(operation, request),
  },
) as Api

export { api, apiUrl }
