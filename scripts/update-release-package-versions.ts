import { readFileSync, writeFileSync } from "node:fs"

const [version, ...extra] = process.argv.slice(2)
if (
  !version ||
  !/^\d+\.\d+\.\d+(-rc\.[1-9]\d*)?$/.test(version) ||
  extra.length
) {
  console.error(
    "Usage: node scripts/update-release-package-versions.ts X.Y.Z[-rc.N]",
  )
  process.exit(1)
}

// Replace only the version field to preserve the formatting checked by pnpm.
const file = "package.json"
const text = readFileSync(file, "utf8")
const field = /^(  "version": )"[^"]*"/m
if (!field.test(text))
  throw new Error("package.json has no top-level version line")
writeFileSync(file, text.replace(field, `$1"${version}"`))
