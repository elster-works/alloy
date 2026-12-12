import { createEffect, createSignal, For, Show } from "solid-js"

import { t } from "@/i18n"
import {
  BITRATES,
  FRAME_RATES,
  PRESETS,
  RESOLUTIONS,
  type Game,
  type GameProcess,
  type RecordingDisplay,
  type RecordingSettings,
} from "@/lib/desktop/recording"
import { errorMessage } from "@/lib/error-message"
import { formatMediaDurationMs } from "@/lib/media-time"
import { Button } from "@/ui/components/button"
import {
  Dialog,
  DialogBody,
  DialogHeader,
  DialogContent,
  DialogTitle,
} from "@/ui/components/dialog"
import { Input } from "@/ui/components/input"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { XIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

import { ChoiceSetting } from "../choice-setting"
import { SettingsSubsection } from "../settings-panel"
import type { RecorderForm } from "./desktop-settings"

const replayLengths = Array.from({ length: 40 }, (_, index) => (index + 1) * 15)

export function CaptureSettings(props: RecorderForm) {
  const [displays, setDisplays] = createSignal<RecordingDisplay[]>([])
  createEffect(
    () => props.settings.captureMode,
    (mode) => {
      if (mode === "display") {
        void props.recording
          .listDisplays?.()
          .then(setDisplays)
          .catch((cause) => toast.error(errorMessage(cause)))
      }
    },
  )
  function displayLabel(id: string) {
    if (!id) return t("Automatic")
    const display = displays().find((item) => item.id === id)
    return display
      ? display.name + " · " + display.width + "×" + display.height
      : id
  }
  return (
    <>
      <ChoiceSetting
        id="capture-mode"
        title={t("Capture source")}
        value={props.settings.captureMode}
        options={["game", "display"] as const}
        getOptionLabel={(mode) =>
          mode === "game" ? t("Game window") : t("Entire display")
        }
        onChange={(captureMode) => props.edit({ captureMode })}
      />
      <Show
        when={props.settings.captureMode === "display"}
        fallback={
          <Show when={typeof props.recording.listGameProcesses === "function"}>
            <GameRules {...props} />
          </Show>
        }
      >
        <ChoiceSetting
          id="capture-display"
          title={t("Display")}
          description={t(
            "Everything visible on this display can appear in your clips.",
          )}
          value={props.settings.selectedDisplayId}
          options={["", ...displays().map((display) => display.id)]}
          getOptionLabel={displayLabel}
          onChange={(selectedDisplayId) => props.edit({ selectedDisplayId })}
        />
      </Show>
      <ChoiceSetting
        id="replay-length"
        title={t("Replay length")}
        value={props.settings.replayBufferSeconds}
        options={replayLengths}
        getOptionLabel={(length) => formatMediaDurationMs(length * 1000)}
        onChange={(replayBufferSeconds) => props.edit({ replayBufferSeconds })}
      />
      <ChoiceSetting
        id="buffer-storage"
        title={t("Buffer storage")}
        value={props.settings.bufferStorage}
        options={["memory", "disk"] as const}
        getOptionLabel={(type) => (type === "memory" ? t("Memory") : t("Disk"))}
        onChange={(bufferStorage) => props.edit({ bufferStorage })}
      />
    </>
  )
}

const codecs = { h264: "H.264", hevc: "HEVC", av1: "AV1" }

export function QualitySettings(props: RecorderForm) {
  const profiles = {
    low: t("Low"),
    standard: t("Standard"),
    high: t("High"),
    custom: t("Custom"),
  }
  const selectPreset = (
    qualityProfile: RecordingSettings["qualityProfile"],
  ) => {
    const quality =
      qualityProfile === "custom"
        ? props.settings.customQuality
        : PRESETS[qualityProfile]
    props.edit({ ...quality, qualityProfile })
  }
  const customize = (values: Partial<RecordingSettings["customQuality"]>) => {
    const { resolution, fps, bitrate } = props.settings
    const customQuality = { resolution, fps, bitrate, ...values }
    props.edit({ ...customQuality, qualityProfile: "custom", customQuality })
  }
  const gpuOptions = () => [
    ...new Set([
      "auto",
      ...(props.status?.availableGpus ?? []),
      props.settings.gpu,
    ]),
  ]
  const codecOptions = () =>
    props.settings.encoder === "software"
      ? (["h264"] as const)
      : (props.status?.availableCodecs ?? [])
  return (
    <SettingsSubsection id="quality" title={t("Video quality")}>
      <SettingRows>
        <ChoiceSetting
          id="capture-quality"
          title={t("Quality preset")}
          value={props.settings.qualityProfile}
          options={["low", "standard", "high", "custom"] as const}
          getOptionLabel={(option) => profiles[option]}
          onChange={selectPreset}
        />
        <ChoiceSetting
          id="capture-resolution"
          title={t("Resolution")}
          value={props.settings.resolution}
          options={RESOLUTIONS}
          getOptionLabel={(value) => (value === "source" ? t("Source") : value)}
          onChange={(resolution) => customize({ resolution })}
        />
        <ChoiceSetting
          id="capture-fps"
          title={t("Frame rate")}
          value={props.settings.fps}
          options={FRAME_RATES}
          getOptionLabel={(fps) => fps + " FPS"}
          onChange={(fps) => customize({ fps })}
        />
        <ChoiceSetting
          id="capture-bitrate"
          title={t("Bitrate")}
          value={props.settings.bitrate}
          options={BITRATES}
          getOptionLabel={(value) =>
            value === "auto" ? t("Automatic") : value + " Mbps"
          }
          onChange={(bitrate) => customize({ bitrate })}
        />
        <ChoiceSetting
          id="capture-encoder"
          title={t("Video encoder")}
          value={props.settings.encoder}
          options={["hardware", "software"] as const}
          getOptionLabel={(encoder) => (encoder === "hardware" ? "GPU" : "CPU")}
          onChange={(encoder) =>
            props.edit({
              encoder,
              codec: encoder === "software" ? "h264" : props.settings.codec,
            })
          }
        />
        <Show
          when={
            props.settings.encoder === "hardware" && gpuOptions().length > 1
          }
        >
          <ChoiceSetting
            id="capture-gpu"
            title="GPU"
            value={props.settings.gpu}
            options={gpuOptions()}
            getOptionLabel={(gpu) =>
              gpu === "auto" ? t("Automatic") : gpu.replace(/^adapter:\d+:/, "")
            }
            onChange={(gpu) => props.edit({ gpu })}
          />
        </Show>
        <Show when={codecOptions().length}>
          <ChoiceSetting
            id="capture-codec"
            title={t("Codec")}
            value={props.settings.codec}
            options={codecOptions()}
            getOptionLabel={(codec) => codecs[codec]}
            onChange={(codec) => props.edit({ codec })}
          />
        </Show>
      </SettingRows>
    </SettingsSubsection>
  )
}

function ruleKey(game: Game) {
  return [game.path, game.executable, game.windowClass]
    .map((part) => part?.trim().toLowerCase() ?? "")
    .join(":")
}

function GameRules(props: RecorderForm) {
  const [apps, setApps] = createSignal<GameProcess[] | null>(null)
  const [loading, setLoading] = createSignal(false)
  const [filter, setFilter] = createSignal("")
  async function pick() {
    setLoading(true)
    try {
      setFilter("")
      setApps(
        (await props.recording.listGameProcesses()).filter(
          (app) => app.path || app.executable,
        ),
      )
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setLoading(false)
    }
  }

  function update(game: Game, mode: "allow" | "deny" | "remove") {
    const keep = (other: Game) => ruleKey(other) !== ruleKey(game)
    const allowedGames = props.settings.allowedGames.filter(keep)
    const deniedGames = props.settings.deniedGames.filter(keep)
    if (mode === "allow") allowedGames.push(game)
    if (mode === "deny") deniedGames.push(game)
    props.edit({ allowedGames, deniedGames })
    setApps(null)
  }

  const matches = () =>
    apps()?.filter((app) =>
      [app.name, app.windowTitle, app.executable, app.path].some((field) =>
        field?.toLowerCase().includes(filter().trim().toLowerCase()),
      ),
    )
  return (
    <>
      <SettingRow
        title={t("Game detection")}
        description={t("Include a game the recorder missed or exclude an app.")}
      >
        <Button
          type="button"
          variant="secondary"
          disabled={loading()}
          onClick={pick}
        >
          {t("Choose app")}
        </Button>
      </SettingRow>
      <For
        each={[...props.settings.allowedGames, ...props.settings.deniedGames]}
      >
        {(game) => (
          <SettingRow
            title={game.name}
            description={
              props.settings.allowedGames.includes(game)
                ? t("Included")
                : t("Excluded")
            }
          >
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("Remove {name}", { name: game.name })}
              onClick={() => update(game, "remove")}
            >
              <XIcon />
            </Button>
          </SettingRow>
        )}
      </For>
      <Dialog
        open={apps() !== null}
        onOpenChange={(open) => {
          if (!open) setApps(null)
        }}
      >
        <DialogContent variant="secondary">
          <DialogHeader>
            <DialogTitle>{t("Choose app")}</DialogTitle>
          </DialogHeader>
          <DialogBody class="space-y-3">
            <Input
              placeholder={t("Search...")}
              aria-label={t("Search")}
              value={filter()}
              onInput={(event) => setFilter(event.currentTarget.value)}
            />
            <div class="max-h-72 overflow-y-auto">
              <For
                each={matches()}
                fallback={
                  <p class="text-foreground-dim text-sm">
                    {t("No matching apps.")}
                  </p>
                }
              >
                {(app) => {
                  const { path, executable, name, iconUrl } = app
                  const game = {
                    id: path
                      ? "path:" + path.toLowerCase()
                      : "process:" + app.processId,
                    path,
                    executable,
                    name,
                    iconUrl,
                    windowClass: null,
                  }
                  return (
                    <div class="flex items-center gap-2 py-2 text-sm">
                      <div class="min-w-0 flex-1">
                        <p class="truncate font-medium">{name}</p>
                        <p
                          class="text-foreground-dim truncate text-xs"
                          title={path ?? undefined}
                        >
                          {app.windowTitle ?? executable}
                        </p>
                      </div>
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        onClick={() => update(game, "deny")}
                      >
                        {t("Exclude")}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        onClick={() => update(game, "allow")}
                      >
                        {t("Include")}
                      </Button>
                    </div>
                  )
                }}
              </For>
            </div>
          </DialogBody>
        </DialogContent>
      </Dialog>
    </>
  )
}
