import { query, revalidate } from "@solidjs/router"
import { action, createMemo, createSignal, type Accessor } from "solid-js"

import { api } from "@/api/client"
import type { UpdateAdminUserRequest } from "@/api/schema.gen"
import { t } from "@/i18n"
import { createInfiniteList } from "@/lib/infinite-list"
import { invalidateStorageUsage } from "@/lib/user-queries"

const getAdminUsersPage = query(
  (search: string, cursor: string | null) =>
    api.listAdminUsers({
      query: { search: search || undefined, cursor: cursor ?? undefined },
    }),
  "adminUsers",
)

export function useAdminUsers(
  currentUserId: Accessor<string>,
  search: Accessor<string>,
) {
  const list = createInfiniteList({
    page: (cursor) => getAdminUsersPage(search(), cursor),
    id: (user) => user.id,
  })
  // Only the first page carries the total. The list shares this request.
  const firstPage = createMemo(() => getAdminUsersPage(search(), null))
  const [busyId, setBusyId] = createSignal<string | null>(null)

  async function onRow(userId: string, write: () => Promise<void>) {
    setBusyId(userId)
    try {
      await write()
    } finally {
      setBusyId((current) => (current === userId ? null : current))
    }
  }

  // Deletion changes the total. Other writes can patch the loaded row in place.
  const remove = action(async function* (userId: string) {
    await api.deleteAdminUser({ path: { userId } })
    yield
    revalidate(getAdminUsersPage.key)
  })

  const update = action(async function* (
    userId: string,
    changes: UpdateAdminUserRequest,
  ) {
    const updated = await api.updateAdminUser({
      path: { userId },
      body: changes,
    })
    yield
    list.patch(userId, updated)
    if (userId === currentUserId() && "storageQuotaBytes" in changes)
      invalidateStorageUsage()
  })

  return {
    list,
    total: () => firstPage().total,
    busyId,
    remove: (userId: string) => onRow(userId, () => remove(userId)),
    async update(userId: string, changes: UpdateAdminUserRequest) {
      if (userId === currentUserId() && changes.role === "user") {
        throw new Error(
          t(
            "Demote yourself from the profile page after promoting another admin first.",
          ),
        )
      }
      await onRow(userId, () => update(userId, changes))
    },
  }
}
