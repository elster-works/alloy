import { For } from "solid-js"

import type { ClipRow } from "@/lib/clip-queries"

import { type ClipCardHiddenField, ClipCardTrigger } from "./clip-card-trigger"
import { ClipGrid } from "./clip-grid"
import { type ClipListMore, ClipListProvider } from "./clip-list-context"

type ClipCardListProps = {
  rows: readonly ClipRow[]
  isOwnedByViewer: (row: ClipRow) => boolean
  hide?: ClipCardHiddenField
  /**
   * The page's paged list (`more={list}`), so the viewer opened from a card
   * can load the next page as it steps toward the end.
   */
  more?: ClipListMore
}

export function ClipCardList(props: ClipCardListProps) {
  return (
    <ClipListProvider rows={props.rows} more={props.more}>
      <ClipGrid>
        <For each={props.rows} keyed={(row) => row.id}>
          {(row, index) => (
            <ClipCardTrigger
              row={row()}
              showVisibilityStatus={props.isOwnedByViewer(row())}
              hide={props.hide}
              priority={index() < 4}
            />
          )}
        </For>
      </ClipGrid>
    </ClipListProvider>
  )
}
