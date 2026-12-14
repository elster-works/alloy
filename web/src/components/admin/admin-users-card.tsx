import { createSignal, Errored, For, latest, Loading, Show } from "solid-js"

import { ListEmpty } from "@/components/feedback/empty-state"
import { ListFooter } from "@/components/feedback/list-footer"
import { t, tp } from "@/i18n"
import { publicConfig } from "@/lib/public-config"
import { useDebouncedValue } from "@/lib/use-debounced-value"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/ui/components/input-group"
import { LoadingState } from "@/ui/components/loading-state"
import { Spinner } from "@/ui/components/spinner"
import { SearchIcon, XIcon } from "@/ui/icons"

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
  // A new search has no rows yet; the previous ones would answer the wrong
  // question, so a spinner stands in until it lands. Revalidating the same
  // search keeps the rows on screen.
  const searching = () => latest(normalizedSearch) !== normalizedSearch()

  return (
    // Search and revalidation keep the controls mounted after the first load.
    <Loading fallback={<LoadingState variant="panel" />}>
      <div class="flex flex-col gap-3">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <span class="text-foreground-muted text-sm tabular-nums">
            <Errored fallback={null}>
              {adminUsers.total()} {tp(adminUsers.total(), "user", "users")}
            </Errored>
          </span>
          <div class="flex w-full items-center gap-2 sm:w-auto">
            <InputGroup class="w-full sm:max-w-xs">
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                value={search()}
                onInput={(event) => setSearch(event.currentTarget.value)}
                placeholder={t("Search users")}
                aria-label={t("Search users")}
              />
              <Show when={search()}>
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t("Clear search")}
                    onClick={() => setSearch("")}
                  >
                    <XIcon />
                  </InputGroupButton>
                </InputGroupAddon>
              </Show>
            </InputGroup>
            {/* An invite makes a passkey account. With passkeys off, people
                join by signing in with the provider. */}
            <Show when={publicConfig().passkeyEnabled}>
              <InviteDialog />
            </Show>
          </div>
        </div>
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
                <ListEmpty
                  title={
                    normalizedSearch() ? t("No users found") : t("No users yet")
                  }
                />
              }
            >
              <div class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,360px),1fr))] gap-3">
                <For each={adminUsers.list.items()} keyed={(user) => user.id}>
                  {(user) => (
                    <UserCard
                      user={user()}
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
