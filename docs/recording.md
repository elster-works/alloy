# Recording clips and screenshots

Funkbild does not include a built-in recorder. Capture gameplay with your GPU
driver, your OS tools, or OBS Studio, save files to a local folder, and either
upload them in the browser or let `funkbild-sync` watch that folder and upload new
captures as private drafts.

## What Funkbild expects

Configure your recorder with these constraints in mind:

- **Container and formats:** Videos must be MP4 (`video/mp4`). Screenshots can
  be PNG, JPEG, or WebP.
- **One audio track:** Funkbild only reads the first audio track when building
  waveforms, trims, and renditions. If your recorder splits game audio and
  microphone onto separate tracks, mix them onto Track 1.
- **Codecs and HDR:** H.264, H.265/HEVC, and AV1 are accepted, including HDR
  (PQ and HLG). Private drafts uploaded by `funkbild-sync` play directly from the
  source file until you trim or publish them, so **H.264 + AAC** is the safest
  choice if you want untrimmed drafts to play in every browser.

## Windows

### NVIDIA App (Instant Replay)

For NVIDIA GPUs, install the
[NVIDIA App](https://www.nvidia.com/en-us/software/nvidia-app/) and enable the
in-game overlay (`Alt+Z`):

- Turn on **Instant Replay** and set the replay length, quality, and output
  directory. Save a clip with `Alt+F10`.
- Under the overlay's audio settings, choose **Create a single track** so game
  audio and your microphone are mixed onto Track 1.

Files are saved as `.mp4` directly to the configured Videos folder.

### AMD Software: Adrenalin Edition

For AMD GPUs, use the Full Installation of
[AMD Software: Adrenalin Edition](https://www.amd.com/en/products/software/adrenalin.html)
(Minimal and Driver-Only installs omit recording). See AMD's
[recording settings guide (DH3-023)](https://www.amd.com/en/resources/support-articles/faqs/DH3-023.html).

- Open **Record & Stream → Settings**, enable **Instant Replay**, and set the
  buffer length and **Media Save Location**.
- Keep **Separate Microphone Track** off so your microphone is mixed into the
  video's audio track rather than written as a sidecar `.m4a` file.

### Xbox Game Bar and Snipping Tool

Windows 10 and 11 include
[Xbox Game Bar](https://support.xbox.com/en-US/help/friends-social-activity/share-socialize/record-game-clips-game-bar-windows-10),
which works on any GPU (including Intel Arc, since Intel removed built-in
capture from Intel Graphics Software):

- Press `Win+G` to open Game Bar, `Win+Alt+R` to start/stop recording, or
  `Win+Alt+G` to save the last moments after enabling background recording under
  **Settings → Gaming → Captures**.
- Clips (`.mp4`) and screenshots (`.png`) land in `Videos\Captures`.

For non-game screenshots and quick screen clips on Windows 11,
[Snipping Tool](https://support.microsoft.com/en-us/windows/use-snipping-tool-to-capture-screenshots-00246869-1843-655f-f220-97299b865f6b)
(`Win+Shift+S`) saves `.png` screenshots and `.mp4` recordings.

For more control over codecs, audio routing, or replay buffer length on Windows
(especially on Intel GPUs), use [OBS Studio](#obs-studio).

## Linux

### GPU Screen Recorder

[GPU Screen Recorder](https://git.dec05eba.com/gpu-screen-recorder/about/) is a
low-overhead, ShadowPlay-style recorder for Wayland and X11 across AMD, Intel,
and NVIDIA GPUs. It ships as a CLI, a windowed frontend
([GPU Screen Recorder GTK](https://git.dec05eba.com/gpu-screen-recorder-gtk/about/)),
and a fullscreen overlay
([GPU Screen Recorder UI](https://git.dec05eba.com/gpu-screen-recorder-ui/about/)).

- **Install:** Official builds are on
  [Flathub](https://flathub.org/en/apps/com.dec05eba.gpu_screen_recorder), in
  Arch Linux's extra repository (`gpu-screen-recorder`), or from source. On
  NixOS, set `programs.gpu-screen-recorder.enable = true;`. For AMD/Intel
  monitor capture via Flatpak, install it system-wide
  (`flatpak install --system com.dec05eba.gpu_screen_recorder`).
- **Container and audio:** Set the container to **MP4** (`-c mp4`) and the audio
  codec to **AAC** (`-ac aac`). The default audio codec is Opus, which Safari
  does not play in MP4.
- **Single audio track:** Merge desktop audio and your microphone into one
  track. In the CLI, join sources with `|` in a single `-a` flag (for example,
  `-a "default_output|default_input"`); passing separate `-a` flags writes
  separate tracks.

Example CLI replay command saving 60-second clips to `~/Videos/Replays` (trigger
a save with `pkill -SIGUSR1 -f '^gpu-screen-recorder'`):

```bash
gpu-screen-recorder -w screen -f 60 -r 60 -c mp4 -ac aac -a "default_output|default_input" -o ~/Videos/Replays
```

### OBS Studio on Linux

See [OBS Studio](#obs-studio) below and the official
[OBS Linux installation guide](https://obsproject.com/kb/linux-installation)
(Flathub is recommended outside Ubuntu).

## macOS

### OBS Studio on macOS

[OBS Studio](#obs-studio) is the main option for MP4 clips and instant replay on
macOS:

- On macOS 13 and later, use the built-in **macOS Screen Capture** source
  (ScreenCaptureKit) to capture display video and system/app audio together; see
  the
  [macOS desktop audio capture guide](https://obsproject.com/kb/macos-desktop-audio-capture-guide)
  and the
  [macOS permissions guide](https://obsproject.com/kb/macos-permissions-guide).
- Change **Recording Format** from the macOS default (`Hybrid MOV`) to **Hybrid
  MP4 (`.mp4`)**.

### Built-in Screenshot toolbar

macOS can capture screenshots and screen recordings natively with `Shift+Cmd+5`;
see Apple's guides to
[taking screenshots](https://support.apple.com/en-us/102646) and
[recording the screen](https://support.apple.com/en-us/102618).

- **Screenshots** (`Shift+Cmd+3`, `Shift+Cmd+4`, or `Shift+Cmd+5`) save as
  `.png` by default. Set **Options → Save to** to a folder watched by
  `funkbild-sync` to sync them automatically.
- **Screen recordings** save as `.mov`, have no replay buffer, and do not
  capture system audio on their own, so prefer OBS Studio for video clips.

## Cross-platform

### OBS Studio

[OBS Studio](https://obsproject.com/download) runs on Windows, Linux, and macOS.
Start with the
[OBS Quick Start Guide](https://obsproject.com/kb/quick-start-guide), then apply
these settings for Funkbild:

- **Recording Format:** Under **Settings → Output**, choose **Hybrid MP4
  (`.mp4`)** ([Hybrid MP4 docs](https://obsproject.com/kb/hybrid-mp4)). It stays
  recoverable if OBS crashes and writes a standard `.mp4` directly, without
  leaving a second `.mkv` file in your watched folder.
- **Encoder:** Select your GPU's
  [hardware encoder](https://obsproject.com/kb/hardware-encoding) (NVENC on
  NVIDIA, AMF or VA-API on AMD, QuickSync or VA-API on Intel, Apple VideoToolbox
  on macOS).
- **Replay Buffer:** Enable **Replay Buffer** under **Settings → Output**, set
  the duration and memory limit, and bind **Save Replay** under **Settings →
  Hotkeys**. Pass `--startreplaybuffer` at launch
  ([launch parameters](https://obsproject.com/kb/launch-parameters)) to start it
  automatically.
- **Audio:** Open **Edit → Advanced Audio Properties** and check **Track 1** for
  every source you want in your clips (game/desktop audio and microphone).

### Steam Game Recording

[Steam Game Recording](https://store.steampowered.com/gamerecording) works on
Windows, Linux, SteamOS (Steam Deck), and macOS for any game that supports the
Steam Overlay, including non-Steam games. See the
[Steam Game Recording FAQ](https://help.steampowered.com/en/faqs/view/23B7-49AD-4A28-9590).

Steam stores its background timeline in an internal segmented format, not plain
`.mp4` files, so `funkbild-sync` cannot watch Steam's raw recording directory
directly. After clipping a moment in Steam, use **Share → Export video file** to
save an `.mp4` into your watched folder (or upload it in the browser).
