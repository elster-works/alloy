// Router queries share these prefixes so a write can refresh a whole family
// without importing all its reads. For a single query use its .key or .keyFor().
export const queryPrefix = {
  clips: "clips/",
  users: "users/",
  games: "games/",
  feed: "feed/",
  tags: "tags/",
  search: "search/",
} as const
