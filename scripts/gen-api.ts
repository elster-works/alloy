// Generates web/src/api/schema.gen.ts from api/openapi.yaml: one exported type
// per component schema, an `Operations` interface keyed by operationId, and
// the runtime method/path table the client needs. Run `pnpm gen:api` after
// the spec changes and commit the result.
//
// The spec is the only input, and it uses a small, regular subset of OpenAPI
// 3.1, so this stays a single file instead of a generator dependency.

import { readFile, writeFile } from "node:fs/promises"
import { fileURLToPath } from "node:url"

import { parse } from "yaml"

type Json = null | boolean | number | string | Json[] | { [key: string]: Json }
type Node = { [key: string]: Json }

const specPath = fileURLToPath(new URL("../api/openapi.yaml", import.meta.url))
const outPath = fileURLToPath(
  new URL("../web/src/api/schema.gen.ts", import.meta.url),
)

const spec = node(parse(await readFile(specPath, "utf8")))
const components = node(spec.components)

function isNode(value: Json | undefined): value is Node {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function node(value: Json | undefined): Node {
  return isNode(value) ? value : {}
}

function list(value: Json | undefined): Json[] {
  return Array.isArray(value) ? value : []
}

function refName(ref: string, section: string): string {
  const prefix = `#/components/${section}/`
  if (!ref.startsWith(prefix)) throw new Error(`Unsupported $ref: ${ref}`)
  return ref.slice(prefix.length)
}

function deref(value: Json | undefined, section: string): Node {
  const item = node(value)
  if (typeof item.$ref !== "string") return item
  const target = node(components[section])[refName(item.$ref, section)]
  if (!isNode(target)) throw new Error(`Dangling $ref: ${item.$ref}`)
  return target
}

function propertyKey(name: string): string {
  return /^[A-Za-z_$][\w$]*$/.test(name) ? name : JSON.stringify(name)
}

function literal(value: Json): string {
  return JSON.stringify(value)
}

function union(parts: string[]): string {
  const unique = [...new Set(parts)]
  return unique.length === 1 ? (unique[0] ?? "never") : unique.join(" | ")
}

function objectType(schema: Node, indent: string): string {
  const properties = node(schema.properties)
  const required = new Set(list(schema.required).map(String))
  const inner = `${indent}  `
  const lines = Object.entries(properties).map(([name, value]) => {
    const optional = required.has(name) ? "" : "?"
    return `${inner}${propertyKey(name)}${optional}: ${typeOf(value, inner)}`
  })
  const extra = schema.additionalProperties
  if (extra === true) lines.push(`${inner}[key: string]: unknown`)
  else if (isNode(extra)) {
    lines.push(`${inner}[key: string]: ${typeOf(extra, inner)}`)
  }
  if (lines.length === 0) return "Record<string, never>"
  return `{\n${lines.join("\n")}\n${indent}}`
}

function typeOf(value: Json | undefined, indent = ""): string {
  const schema = node(value)
  if (typeof schema.$ref === "string") return refName(schema.$ref, "schemas")
  if ("const" in schema) return literal(schema.const ?? null)
  if (Array.isArray(schema.enum)) return union(schema.enum.map(literal))

  const variants = list(schema.oneOf).concat(list(schema.anyOf))
  if (variants.length > 0) {
    return union(variants.map((variant) => wrap(typeOf(variant, indent))))
  }
  if (Array.isArray(schema.allOf)) {
    const parts = schema.allOf.map((part) => wrap(typeOf(part, indent)))
    if (isNode(schema.properties)) parts.push(objectType(schema, indent))
    return parts.join(" & ")
  }

  const types = Array.isArray(schema.type) ? schema.type : [schema.type]
  if (types[0] === undefined) {
    return isNode(schema.properties) ? objectType(schema, indent) : "unknown"
  }
  return union(
    types.map((type) => {
      switch (type) {
        case "string":
          return "string"
        case "integer":
        case "number":
          return "number"
        case "boolean":
          return "boolean"
        case "null":
          return "null"
        case "array":
          return `${wrap(typeOf(schema.items, indent))}[]`
        case "object":
          return objectType(schema, indent)
        default:
          throw new Error(`Unsupported schema type: ${String(type)}`)
      }
    }),
  )
}

function wrap(type: string): string {
  return /[|&]/.test(type) && !type.startsWith("{") ? `(${type})` : type
}

function docComment(schema: Node): string {
  const text =
    typeof schema.description === "string" ? schema.description.trim() : ""
  if (!text) return ""
  const body = text
    .replaceAll("*/", "*\\/")
    .split("\n")
    .map((line) => ` * ${line}`.trimEnd())
    .join("\n")
  return `/**\n${body}\n */\n`
}

function parameterObject(parameters: Node[], location: string): string | null {
  const selected = parameters.filter((item) => item.in === location)
  if (selected.length === 0) return null
  const lines = selected.map((item) => {
    const optional = item.required === true ? "" : "?"
    return `      ${propertyKey(String(item.name))}${optional}: ${typeOf(item.schema, "      ")}`
  })
  return `{\n${lines.join("\n")}\n    }`
}

function bodyType(operation: Node): string | null {
  if (operation.requestBody === undefined) return null
  const content = node(deref(operation.requestBody, "requestBodies").content)
  const json = node(content["application/json"])
  if (isNode(json.schema)) return typeOf(json.schema, "    ")
  // Raw uploads (image bytes, clip parts) and multipart forms go to fetch
  // unchanged; the caller supplies the content type for raw bytes.
  return "RawBody"
}

function responseType(operation: Node): string {
  const parts: string[] = []
  for (const [status, value] of Object.entries(node(operation.responses))) {
    if (!status.startsWith("2")) continue
    const content = node(deref(value, "responses").content)
    const mediaTypes = Object.keys(content)
    if (mediaTypes.length === 0) parts.push("void")
    else if (isNode(node(content["application/json"]).schema)) {
      parts.push(typeOf(node(content["application/json"]).schema, "    "))
    } else parts.push("Response")
  }
  return parts.length > 0 ? union(parts) : "Response"
}

const METHODS = ["get", "post", "put", "patch", "delete"] as const

const schemaTypes = Object.entries(node(components.schemas))
  .map(([name, value]) => {
    const schema = node(value)
    return `${docComment(schema)}export type ${name} = ${typeOf(schema)}\n`
  })
  .join("\n")

const operationTypes: string[] = []
const operationTable: string[] = []

for (const [path, pathValue] of Object.entries(node(spec.paths))) {
  const pathItem = node(pathValue)
  const shared = list(pathItem.parameters)
  for (const method of METHODS) {
    if (!isNode(pathItem[method])) continue
    const operation = pathItem[method]
    const id = String(operation.operationId)
    const parameters = shared
      .concat(list(operation.parameters))
      .map((item) => deref(item, "parameters"))
    const pathParams = parameterObject(parameters, "path")
    const queryParams = parameterObject(parameters, "query")
    const queryRequired = parameters.some(
      (item) => item.in === "query" && item.required === true,
    )
    const body = bodyType(operation)
    const bodyRequired =
      body !== null &&
      deref(operation.requestBody, "requestBodies").required === true
    const fields = [
      pathParams ? `    path: ${pathParams}` : null,
      queryParams
        ? `    query${queryRequired ? "" : "?"}: ${queryParams}`
        : null,
      body ? `    body${bodyRequired ? "" : "?"}: ${body}` : null,
      `    response: ${responseType(operation)}`,
    ].filter((field) => field !== null)
    const summary =
      typeof operation.summary === "string" ? operation.summary : ""
    operationTypes.push(
      `  /** ${summary} — \`${method.toUpperCase()} ${path}\` */\n  ${id}: {\n${fields.join("\n")}\n  }`,
    )
    operationTable.push(
      `  ${id}: [${literal(method.toUpperCase())}, ${literal(path)}],`,
    )
  }
}

const output = `// Generated by scripts/gen-api.ts from api/openapi.yaml. Do not edit.

/** A request body sent as is: raw bytes for uploads, FormData for forms. */
export type RawBody = Blob | ArrayBuffer | FormData

${schemaTypes}
export interface Operations {
${operationTypes.join("\n")}
}

export type OperationId = keyof Operations

export const OPERATIONS: Readonly<
  Record<OperationId, readonly [method: string, path: string]>
> = {
${operationTable.join("\n")}
}
`

await writeFile(outPath, output)
process.stdout.write(
  `Wrote ${operationTable.length} operations and ${Object.keys(node(components.schemas)).length} schemas to web/src/api/schema.gen.ts\n`,
)
