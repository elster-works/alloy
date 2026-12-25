# Transcoding, hardware acceleration, and HDR

Funkbild transcodes uploaded videos with `ffmpeg` into a configurable quality
ladder. All transcoding variables are listed in
[`environment.md`](environment.md#transcoding) and can be overridden live under
**Settings → Administration → Transcoding** (except
`FUNKBILD_TRANSCODE_CONCURRENCY`, `FUNKBILD_TRANSCODE_THREADS`, and
`FUNKBILD_FFMPEG_PATH`, which are deploy-time only).

## Deferred draft renditions

Untrimmed private videos uploaded with `deferRenditions` (including everything
uploaded by a `clips:upload_draft` token such as `funkbild-sync`) skip rendition
encoding on upload. Funkbild extracts a poster, thumbnails, and the editor audio
waveform, then serves the uploaded source file directly while the clip stays an
untrimmed private draft.

Full rendition transcoding runs automatically the first time you trim the clip
or change its privacy to `unlisted` or `public`. This avoids spending CPU/GPU
time and disk space on raw recordings you never publish.

## Default ladder and codecs

Without overrides, Funkbild encodes H.264 (`libx264`) with 128 kbps AAC audio
across three tiers:

| Height | Max FPS | Bitrate   | OG embed |
| ------ | ------- | --------- | -------- |
| 1080p  | 60      | 8000 kbps | Yes      |
| 720p   | 60      | 5000 kbps | No       |
| 480p   | 30      | 2500 kbps | No       |

Tiers taller than the source clip are skipped so Funkbild never upscales. Each tier
in `FUNKBILD_TRANSCODE_TIERS` accepts `height`, `maxFps`, `maxrateKbps`, and
optional `codec` (`h264`, `hevc`, or `av1`), `og` (which tier serves embed/OG
players), and `hdr`.

### Bitrate

A tier's `maxrateKbps` is its only quality setting. Every encoder aims for that
bitrate, so a minute of 1080p at 8000 kbps takes about 60 MB whichever hardware
encodes it. Except for `libsvtav1`, which accepts only a target, it is also the
limit over a few seconds.

Hardware encoders are less exact, above all on clips of a few seconds. On an
Intel Arc A380, most test clips came out within 10% of the target, and
`av1_vaapi` up to a third above it.

Trimming a clip also writes one H.264 file at the source's size and frame rate.
Its bitrate follows from those. At 1080p60 it is about 19 Mbps, or down to half
of that when the source itself has a low bitrate.

### When clips are encoded again

Funkbild keeps the renditions of existing clips until the ones they should have
change. After you save new settings, it checks every clip in the background:

- A new tier, or a tier with another codec, bitrate, height, or frame rate, is
  encoded for the clips it applies to. Their other renditions stay as they are. A
  new 1440p tier leaves clips recorded in 1080p alone.
- Removing a tier deletes its renditions and re-encodes nothing. Neither does
  choosing another tier for link previews.
- A new audio bitrate re-encodes every rendition.
- Another hardware encoder, or an update of Funkbild or `ffmpeg`, re-encodes
  nothing. To redo one clip anyway, an admin can use **Re-encode** in its menu.

## Hardware acceleration

Supported values for `FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION`:

| Value          | H.264               | HEVC                | AV1         |
| -------------- | ------------------- | ------------------- | ----------- |
| `none`         | `libx264`           | `libx265`           | `libsvtav1` |
| `nvenc`        | `h264_nvenc`        | `hevc_nvenc`        | `av1_nvenc` |
| `qsv`          | `h264_qsv`          | `hevc_qsv`          | `av1_qsv`   |
| `vaapi`        | `h264_vaapi`        | `hevc_vaapi`        | `av1_vaapi` |
| `videotoolbox` | `h264_videotoolbox` | `hevc_videotoolbox` | Unsupported |

### `ffmpeg` discovery

When `FUNKBILD_FFMPEG_PATH` is unset, Funkbild checks known `jellyfin-ffmpeg` paths
first (`/usr/lib/jellyfin-ffmpeg/ffmpeg`, `/usr/share/jellyfin-ffmpeg/ffmpeg`,
`/opt/homebrew/opt/jellyfin-ffmpeg/bin/ffmpeg`,
`/usr/local/opt/jellyfin-ffmpeg/bin/ffmpeg`) before falling back to `ffmpeg` on
`PATH`. `FUNKBILD_FFPROBE_PATH` follows the sibling `ffprobe` binary.

### NixOS

The default NixOS package ships `pkgs.ffmpeg-headless`, which has software
encoders only. For VA-API, Intel Quick Sync, or NVENC:

```nix
{ pkgs, ... }:
{
  hardware.graphics = {
    enable = true;
    extraPackages = with pkgs; [
      intel-media-driver # Intel VA-API (iHD)
      vpl-gpu-rt         # Intel Quick Sync (12th gen and newer)
    ];
  };

  services.funkbild-server = {
    enable = true;
    ffmpegPackage = pkgs.jellyfin-ffmpeg;
    accelerationDevices = [ "/dev/dri/renderD128" ];
    environment = {
      FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION = "qsv"; # or "vaapi" / "nvenc"
    };
  };
}
```

Setting `accelerationDevices` grants the service `DeviceAllow` for those exact
nodes and adds the service user to the `video` and `render` groups while keeping
the rest of the systemd sandbox intact. For `vaapi`, set
`FUNKBILD_TRANSCODE_VAAPI_DEVICE` if your render node is not `/dev/dri/renderD128`.

### Container image

The published `ghcr.io/elster-works/funkbild` image bundles `ffmpeg-headless` (software
encoding only). To use hardware acceleration in Docker, either:

- Mount a host `jellyfin-ffmpeg` build (and its shared libraries / DRI drivers)
  or build a custom image with `jellyfin-ffmpeg` and set `FUNKBILD_FFMPEG_PATH`,
  then pass the GPU device through (for example `devices: ["/dev/dri:/dev/dri"]`
  for VA-API/QSV, or the NVIDIA Container Toolkit for NVENC).
- Or build the Nix package directly with `ffmpegPackage = pkgs.jellyfin-ffmpeg`.

## HDR

Funkbild detects PQ (`smpte2084`) and HLG (`arib-std-b67`) video sources:

- **SDR playback and posters:** Every eligible tier always produces an SDR
  rendition, and posters/thumbnails are tone-mapped to SDR in linear RGB using
  `zscale` and `tonemap` (your `ffmpeg` build must include both filters).
- **Optional HDR renditions:** Set `"hdr": true` on a tier in
  `FUNKBILD_TRANSCODE_TIERS` to also encode a 10-bit HDR version alongside SDR at
  the same bitrate. AV1 tiers encode HDR as 10-bit AV1; H.264 and HEVC tiers
  encode HDR as HEVC Main 10 (`hvc1`).
- **Existing clips:** Turning on `"hdr": true` for the first time automatically
  probes older clips and rebuilds the ladder for HDR sources.
