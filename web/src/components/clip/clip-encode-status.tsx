import type { Clip } from "@/api/schema.gen"
import {
  encodeStageLabel,
  QueueProgressBar,
} from "@/components/upload/queue-progress"

type EncodeState = Pick<Clip, "encodeProgress" | "encodeStage"> &
  Partial<Pick<Clip, "encodeTier" | "encodeTierIndex" | "encodeTierCount">>

/**
 * The stage and progress of a clip that is still encoding, over its poster
 * in the player. Its own chunk: a clip that plays never needs it, so the
 * viewer loads it only for a clip that is still being processed.
 */
export function ClipEncodeStatus(props: { media: EncodeState }) {
  return (
    <>
      <span class="text-sm font-medium text-white/90">
        {encodeStageLabel(props.media)}
        {props.media.encodeProgress > 0
          ? ` · ${props.media.encodeProgress}%`
          : ""}
      </span>
      <QueueProgressBar
        value={props.media.encodeProgress}
        indeterminate={props.media.encodeProgress <= 0}
        class="w-full"
      />
    </>
  )
}
