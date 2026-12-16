import {
  createMemo,
  createSignal,
  Errored,
  For,
  latest,
  Loading,
  Show,
} from "solid-js"

import { ListFooter } from "@/components/feedback/list-footer"
import { SettingsEmpty } from "@/components/routes/settings/settings-empty"
import { t, tp } from "@/i18n"
import { publicConfig } from "@/lib/public-config"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import { Button } from "@/ui/components/button"
import { LoadingState } from "@/ui/components/loading-state"
import { Spinner } from "@/ui/components/spinner"
import { SearchXIcon, UsersIcon } from "@/ui/icons"

import { AdminCollectionToolbar } from "./admin-collection-toolbar"
import { getAdminGroups } from "./admin-groups-card"
import { adminLoadError } from "./admin-load-error"
import { InviteDialog } from "./admin-passkey-link"
import { useAdminUsers } from "./admin-user-hooks"
import { UserCard } from "./admin-user-list"

export function AdminUsersCard(props: { currentUserId: string }) {
  const [search, setSearch] = createSignal("")
  // The list follows the box once typing pauses, so the box itself never
  // waits on a request.
  const normalizedSearch = useDebouncedValue(() => search().trim(), 250)
  const adminUsers = useAdminUsers(() => props.currentUserId, normalizedSearch)
  const groups = createMemo(() => getAdminGroups())
  // A new search has no rows yet; the previous ones would answer the wrong
  // question, so a spinner stands in until it lands. Revalidating the same
  // search keeps the rows on screen.
  const searching = () => latest(normalizedSearch) !== normalizedSearch()

  return (
    // Search and revalidation keep the controls mounted after the first load.
    <Loading fallback={<LoadingState variant="panel" />}>
      <div class="flex flex-col gap-4">
        <AdminCollectionToolbar
          count={
            <Errored fallback={null}>
              {adminUsers.total()} {tp(adminUsers.total(), "user", "users")}
            </Errored>
          }
          label={t("Search users")}
          search={search()}
          onSearch={setSearch}
        >
          <Show when={publicConfig().passkeyEnabled}>
            <InviteDialog />
          </Show>
        </AdminCollectionToolbar>
        <Errored fallback={adminLoadError(t("Failed to load users"))}>
          <Show
            when={!searching()}
            fallback={
              <div class="text-foreground-muted grid place-items-center py-3">
                <Spinner class="size-4" />
              </div>
            }
          >
            <Show
              when={adminUsers.list.items().length > 0}
              fallback={
                <SettingsEmpty
                  icon={normalizedSearch() ? SearchXIcon : UsersIcon}
                  title={
                    normalizedSearch() ? t("No users found") : t("No users yet")
                  }
                >
                  <Show when={normalizedSearch()}>
                    <Button variant="secondary" onClick={() => setSearch("")}>
                      {t("Clear search")}
                    </Button>
                  </Show>
                </SettingsEmpty>
              }
            >
              <div class="border-border bg-surface divide-border flex flex-col divide-y overflow-hidden rounded-xl border">
                <For each={adminUsers.list.items()} keyed={(user) => user.id}>
                  {(user) => (
                    <UserCard
                      user={user()}
                      groups={groups()}
                      self={user().id === props.currentUserId}
                      busy={adminUsers.busyId() === user().id}
                      onUpdate={(changes) =>
                        adminUsers.update(user().id, changes)
                      }
                      onDelete={() => adminUsers.remove(user().id)}
                    />
                  )}
                </For>
              </div>
              <ListFooter
                list={adminUsers.list}
                errorTitle={t("Couldn't load more users")}
              />
            </Show>
          </Show>
        </Errored>
      </div>
    </Loading>
  )
}
