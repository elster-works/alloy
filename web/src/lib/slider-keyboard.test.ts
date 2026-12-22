import assert from "node:assert/strict"
import { join } from "node:path"
import { after, before, describe, it } from "node:test"

import { createServer, type ViteDevServer } from "vite"

import type * as SliderKeyboardModule from "@/lib/slider-keyboard"
import type { SliderKeyPress, SliderRange } from "@/lib/slider-keyboard"

const srcDir = join(import.meta.dirname, "..")

let server: ViteDevServer
let sliderKeyValue: typeof SliderKeyboardModule.sliderKeyValue

before(async () => {
  server = await createServer({
    root: join(srcDir, ".."),
    configFile: false,
    logLevel: "error",
    resolve: {
      alias: { "@": srcDir },
    },
    server: { middlewareMode: true, ws: false },
  })
  // SAFETY: ssrLoadModule returns the evaluated module namespace for this exact file.
  const sliderMod = (await server.ssrLoadModule(
    join(srcDir, "lib/slider-keyboard.ts"),
  )) as typeof SliderKeyboardModule
  sliderKeyValue = sliderMod.sliderKeyValue
})

after(async () => {
  await server.close()
})

function press(
  key: string,
  modifiers: Partial<SliderKeyPress> = {},
): SliderKeyPress {
  return {
    key,
    shiftKey: false,
    altKey: false,
    ctrlKey: false,
    metaKey: false,
    ...modifiers,
  }
}

const range: SliderRange = {
  value: 50,
  min: 10,
  max: 100,
  step: 1,
  pageStep: 20,
}

describe("sliderKeyValue", () => {
  it("moves one step with the arrow keys", () => {
    assert.equal(sliderKeyValue(press("ArrowRight"), range), 51)
    assert.equal(sliderKeyValue(press("ArrowUp"), range), 51)
    assert.equal(sliderKeyValue(press("ArrowLeft"), range), 49)
    assert.equal(sliderKeyValue(press("ArrowDown"), range), 49)
  })

  it("moves a page with Page Up, Page Down and Shift", () => {
    assert.equal(sliderKeyValue(press("PageUp"), range), 70)
    assert.equal(sliderKeyValue(press("PageDown"), range), 30)
    assert.equal(
      sliderKeyValue(press("ArrowRight", { shiftKey: true }), range),
      70,
    )
    assert.equal(
      sliderKeyValue(press("ArrowDown", { shiftKey: true }), range),
      30,
    )
  })

  it("jumps to the bounds with Home and End", () => {
    assert.equal(sliderKeyValue(press("Home"), range), 10)
    assert.equal(sliderKeyValue(press("End"), range), 100)
  })

  it("stops at the bounds and keeps the key", () => {
    const low = { ...range, value: 10 }
    const high = { ...range, value: 95 }
    assert.equal(sliderKeyValue(press("ArrowLeft"), low), 10)
    assert.equal(sliderKeyValue(press("PageDown"), low), 10)
    assert.equal(sliderKeyValue(press("PageUp"), high), 100)
  })

  it("does not drift with fractional steps", () => {
    let value = 0
    for (let i = 0; i < 3; i++) {
      value =
        sliderKeyValue(press("ArrowUp"), {
          value,
          min: 0,
          max: 1,
          step: 0.1,
          pageStep: 0.2,
        }) ?? Number.NaN
    }
    assert.equal(value, 0.3)
  })

  it("never rounds past a bound that is not a round number", () => {
    const seek = {
      value: 30,
      min: 0,
      max: 33.36666649,
      step: 5,
      pageStep: 10,
    }
    assert.equal(sliderKeyValue(press("ArrowRight"), seek), 33.36666649)
    assert.equal(sliderKeyValue(press("End"), seek), 33.36666649)
  })

  it("stays put when there is no room to move", () => {
    // The end of a 500 ms clip, which must stay a second after its start.
    const stuck = {
      value: 500,
      min: 1000,
      max: 500,
      step: 100,
      pageStep: 1000,
    }
    for (const key of ["ArrowRight", "ArrowLeft", "PageUp", "Home", "End"]) {
      assert.equal(sliderKeyValue(press(key), stuck), 500, key)
    }
  })

  it("leaves other keys and browser shortcuts alone", () => {
    for (const key of [" ", "Enter", "Tab", "5", "k", "Escape"]) {
      assert.equal(sliderKeyValue(press(key), range), null, key)
    }
    assert.equal(
      sliderKeyValue(press("ArrowLeft", { altKey: true }), range),
      null,
    )
    assert.equal(sliderKeyValue(press("Home", { ctrlKey: true }), range), null)
    assert.equal(sliderKeyValue(press("End", { metaKey: true }), range), null)
  })
})
