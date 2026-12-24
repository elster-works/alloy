import { HeaderSearch } from "@/components/search/header-search"
import { t } from "@/i18n"
import {
  AppHeader,
  AppHeaderActions,
  AppHeaderBrand,
} from "@/ui/components/app-header"
import { FunkbildLogo } from "@/ui/components/funkbild-logo"

import { HeaderNav } from "./header-nav"
import { UserMenu } from "./user-menu"

export function HomeHeader() {
  return (
    <AppHeader>
      <AppHeaderBrand class="max-md:hidden">
        <a
          href="/"
          aria-label={t("Home")}
          class="focus-visible:ring-ring flex items-center rounded-sm outline-none focus-visible:ring-2"
        >
          <FunkbildLogo
            size={28}
            showText
            spacing={8}
            textClassName="max-xl:hidden"
          />
        </a>
      </AppHeaderBrand>
      <a
        href="/"
        data-slot="app-header-brand"
        aria-label={t("Home")}
        class="flex items-center justify-self-start pl-1.5 md:hidden"
      >
        <FunkbildLogo size={32} />
      </a>
      <HeaderNav />
      <HeaderSearch />
      <AppHeaderActions class="h-full gap-2">
        <UserMenu />
      </AppHeaderActions>
    </AppHeader>
  )
}
