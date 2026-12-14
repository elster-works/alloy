import type { RouteProps } from "@solidjs/router"

import { userProfileHref } from "@/lib/app-paths"
import { parseProfileClipSearch } from "@/lib/profile-all-search"
import { searchHref, useRouteSearch } from "@/lib/route-search"

import { Navigate } from "../navigate"

/**
 * Screenshots are part of the profile's Posts view now; old links land
 * there with the Screenshots filter on.
 */
export default function ProfileScreenshotsRedirect(
  props: RouteProps<"/u/:username/screenshots">,
) {
  const search = useRouteSearch(parseProfileClipSearch)
  const href = () => {
    const { sort, game } = search()
    return searchHref(`${userProfileHref(props.params.username)}/all`, {
      sort,
      game,
      media: "image",
    })
  }
  return <Navigate href={href()} />
}
