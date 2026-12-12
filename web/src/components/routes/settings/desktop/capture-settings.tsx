import { createEffect, createSignal, For, Show } from "solid-js"

import { recorderLabel } from "@/components/desktop/recording-activity"
import { t } from "@/i18n"
import type { DesktopRecording } from "@/lib/desktop/bridge"
import type {
  Game,
  GameProcess,
  RecordingDisplay,
} from "@/lib/desktop/recording"
import { errorMessage } from "@/lib/error-message"
import { formatBytes, storageUsagePercent } from "@/lib/storage-format"
import { Button } from "@/ui/components/button"
import { ConfirmActionDialog } from "@/ui/components/confirm-action-dialog"
import {
  Dialog,
  DialogBody,
  DialogHeader,
  DialogContent,
  DialogTitle,
} from "@/ui/components/dialog"
import { Input } from "@/ui/components/input"
import { Progress } from "@/ui/components/progress"
import { SettingRow, SettingRows } from "@/ui/components/setting-row"
import { Switch } from "@/ui/components/switch"
import { XIcon } from "@/ui/icons"
import { toast } from "@/ui/lib/toast"

import { ChoiceSetting } from "../choice-setting"
import { SettingsSubsection } from "../settings-panel"
import type { RecorderForm } from "./desktop-settings"
import { ShortcutSettings } from "./shortcut-settings"

export function CaptureSettings(props: RecorderForm) {
  return (
    <>
      <SettingsSubsection id="recording" title={t("Recording settings")}>
        <SettingRows>
          <ReplayRow {...props} />
          <CaptureSource {...props} />
        </SettingRows>
      </SettingsSubsection>
      <Show when={typeof props.recording.getShortcuts === "function"}>
        <ShortcutSettings {...props} />
      </Show>
      <Show when={typeof props.recording.selectOutputFolder === "function"}>
        <SettingsSubsection id="folder" title={t("Capture folder")}>
          <SettingRows>
            <FolderRow
              recording={props.recording}
              folder={props.settings.outputFolder}
              onSelect={props.folderSelected}
            />
          </SettingRows>
        </SettingsSubsection>
      </Show>
    </>
  )
}

function ReplayRow(props: RecorderForm) {
  const [confirmRestart, setConfirmRestart] = createSignal(false)
  const [restarting, setRestarting] = createSignal(false)
  const [restartError, setRestartError] = createSignal<string | null>(null)
  async function restart() {
    setRestartError(null)
    setRestarting(true)
    try {
      await props.restart()
      setConfirmRestart(false)
    } catch (cause) {
      setRestartError(errorMessage(cause))
    } finally {
      setRestarting(false)
    }
  }

  return (
    <SettingRow
      class="py-2"
      title={t("Replay buffer")}
      description={
        <Show
          when={props.status}
          fallback={t(
            "Keep a rolling recording so you can save the last moments with a shortcut.",
          )}
        >
          {(current) => (
            <span class="flex items-center gap-1.5">
              <span
                class={[
                  "size-1.5 shrink-0 rounded-full",
                  current().replayActive ? "bg-live" : "bg-foreground-faint",
                ]}
              />
              {[
                recorderLabel(current()),
                current().message ??
                  current().activeGame ??
                  current().activeDisplay?.name,
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          )}
        </Show>
      }
    >
      <div class="flex items-center gap-4">
        <Show when={typeof props.recording.restartBackend === "function"}>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            disabled={restarting()}
            onClick={() => {
              setRestartError(null)
              setConfirmRestart(true)
            }}
          >
            {t("Restart recorder")}
          </Button>
          <ConfirmActionDialog
            open={confirmRestart()}
            onOpenChange={setConfirmRestart}
            title={t("Restart the recorder?")}
            description={t(
              "Recording will pause and the current replay buffer will be cleared.",
            )}
            confirmLabel={t("Restart recorder")}
            pendingLabel={t("Restarting…")}
            pending={restarting()}
            error={restartError()}
            onConfirm={restart}
            confirmVariant="primary"
          />
        </Show>
        <Switch
          checked={props.settings.enabled}
          onCheckedChange={(enabled) => props.edit({ enabled })}
        />
      </div>
    </SettingRow>
  )
}

function CaptureSource(props: RecorderForm) {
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
        compact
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
          compact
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
    </>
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
        class="py-2"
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
            class="py-2"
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

function FolderRow(props: {
  recording: DesktopRecording
  folder: string
  onSelect: (path: string) => void
}) {
  const [info, setInfo] = createSignal<Awaited<
    ReturnType<DesktopRecording["getStorageInfo"]>
  > | null>(null)
  const [picking, setPicking] = createSignal(false)
  createEffect(
    () => props.folder,
    () => {
      let current = true
      setInfo(null)
      void props.recording
        .getStorageInfo?.()
        .then((value) => {
          if (current) setInfo(value)
        })
        .catch(() => undefined)
      return () => {
        current = false
      }
    },
  )
  async function choose() {
    setPicking(true)
    try {
      // The chooser applies the folder in the host immediately.
      const folder = await props.recording.selectOutputFolder()
      if (folder) props.onSelect(folder)
    } catch (cause) {
      toast.error(errorMessage(cause))
    } finally {
      setPicking(false)
    }
  }
  return (
    <SettingRow
      title={
        <span class="break-all">{info()?.outputFolder ?? props.folder}</span>
      }
      footer={
        <Show when={info()}>
          {(space) => (
            <Show when={space().totalBytes > 0}>
              <Progress
                value={storageUsagePercent(
                  space().totalBytes - space().availableBytes,
                  space().totalBytes,
                )}
                aria-label={t("Disk usage")}
              />
            </Show>
          )}
        </Show>
      }
      description={
        <Show when={info()}>
          {(space) => {
            const values = () => ({
              used: formatBytes(space().clipsBytes),
              free: formatBytes(space().availableBytes),
            })
            return space().totalBytes > 0
              ? t("{used} in captures · {free} of {total} free", {
                  ...values(),
                  total: formatBytes(space().totalBytes),
                })
              : t("{used} in captures · {free} free", values())
          }}
        </Show>
      }
    >
      <Button
        type="button"
        variant="secondary"
        disabled={picking()}
        onClick={choose}
      >
        {t("Choose folder")}
      </Button>
    </SettingRow>
  )
}
