import { t } from "@/i18n"
import { Loader2Icon, type IconProps } from "@/ui/icons"
import { styledProps } from "@/ui/lib/styled"

function Spinner(props: IconProps) {
  return (
    <Loader2Icon
      role="status"
      aria-label={t("Loading")}
      // Icons are decorative by default; this one is the status message.
      aria-hidden={undefined}
      {...styledProps(props, "size-4 animate-spin")}
    />
  )
}

export { Spinner }
