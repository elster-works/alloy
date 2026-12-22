import type { RouteProps } from "@solidjs/router"

import { TagsPageInner } from "@/components/routes/tags/tags-page-inner"
import { sanitizeTag } from "@/lib/contracts"
import { usePageTitle } from "@/lib/page-title"

/** `/tags/:tag`: clips with a hashtag. */
export default function TagsPage(props: RouteProps<"/tags/:tag">) {
  usePageTitle(() => `#${sanitizeTag(props.params.tag)}`)
  return <TagsPageInner tag={props.params.tag} />
}
