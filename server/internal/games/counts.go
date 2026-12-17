package games

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/zekurio/alloy/server/internal/db"
)

// ClipCountsMaxAge is how long one process reuses its clip counts. Writes in
// the same process invalidate them at once (InvalidateClipCounts); writes
// made by another process show after at most this long.
const ClipCountsMaxAge = 30 * time.Second

// clipCountsBuildTimeout bounds the aggregate, which runs detached from the
// request that started it.
const clipCountsBuildTimeout = 10 * time.Second

// Media kinds as indexes into the per-kind counts. MediaAll is their sum.
const (
	kindVideo = iota
	kindImage
	kindCount
)

// renamedSnapshotLimit caps the name snapshots a ClipCounts keeps. They are
// its one part that can grow with clips instead of games (a game renamed
// again and again, with clips uploaded under each name), and a search sends
// them all to Postgres. Past the cap it keeps none, and search matches
// snapshots in the database.
const renamedSnapshotLimit = 128

// ClipCounts is one snapshot of the publicly listed clips (CountedClipConditions)
// counted by game, game-name snapshot and media kind. It holds a few integers
// per game, at most renamedSnapshotLimit name snapshots and nothing per
// clip, and no game row: callers read the rows they show, so a game deleted
// or renamed since the snapshot is never shown from it. Immutable once built.
//
// Only the operations whose spec allows counts about 30 seconds old read it:
// the games directory, the feed chips, the game page and global search.
// Admin, per-user and tag counts stay exact.
type ClipCounts struct {
	gen   uint64
	built time.Time

	uncategorised [kindCount]int32
	// games are the games with listed clips, by name asc, id asc (the
	// directory's tie-break). byID indexes them.
	games []gameCounts
	byID  map[string]int32
	// order holds, per media filter (see mediaSlot), the indexes into games
	// with at least one clip of that kind, by count desc, name asc, id asc.
	order [3][]int32
	// renamed are the snapshots Renamed returns; manyRenamed is set, and
	// renamed empty, when there were more than renamedSnapshotLimit.
	renamed     []RenamedSnapshot
	manyRenamed bool
}

type gameCounts struct {
	id     string
	counts [kindCount]int32
	// rank is the position in order per media filter, -1 for none.
	rank [3]int32
}

func mediaSlot(media string) int {
	switch media {
	case MediaVideo:
		return 0
	case MediaImage:
		return 1
	}
	return 2
}

func countFor(counts [kindCount]int32, media string) int {
	switch media {
	case MediaVideo:
		return int(counts[kindVideo])
	case MediaImage:
		return int(counts[kindImage])
	}
	return int(counts[kindVideo] + counts[kindImage])
}

// Game is the number of listed clips of the media kind in a game; 0 when
// the snapshot has none.
func (c *ClipCounts) Game(id, media string) int {
	i, ok := c.byID[id]
	if !ok {
		return 0
	}
	return countFor(c.games[i].counts, media)
}

// Uncategorised is the number of listed clips of the media kind without a
// game.
func (c *ClipCounts) Uncategorised(media string) int {
	return countFor(c.uncategorised, media)
}

// Rank is a game's position in the directory order for the media kind
// (count desc, name asc, id asc), or -1 when it has no clips of that kind.
func (c *ClipCounts) Rank(id, media string) int {
	i, ok := c.byID[id]
	if !ok {
		return -1
	}
	return int(c.games[i].rank[mediaSlot(media)])
}

// Ranked returns the ids of the games with clips of the media kind in
// directory order, from position offset, at most limit.
func (c *ClipCounts) Ranked(media string, offset, limit int) []string {
	order := c.order[mediaSlot(media)]
	offset = min(max(offset, 0), len(order))
	order = order[offset:min(len(order), offset+max(limit, 0))]
	ids := make([]string, len(order))
	for i, j := range order {
		ids[i] = c.games[j].id
	}
	return ids
}

// RankedLen is the number of games with clips of the media kind.
func (c *ClipCounts) RankedLen(media string) int {
	return len(c.order[mediaSlot(media)])
}

// RenamedSnapshot is a game-name snapshot on listed clips that differs from
// the game's name.
type RenamedSnapshot struct {
	GameID string
	Name   string
	counts [kindCount]int32
}

// Count is the number of listed clips of the media kind with the snapshot.
func (r *RenamedSnapshot) Count(media string) int { return countFor(r.counts, media) }

// Renamed lists the snapshots that differ from their game's current name,
// case-insensitively, in the game's name order. A snapshot equal to the name
// matches a search exactly when the name does, so only these need their own
// check. Usually there are none. ok is false when there were more than
// renamedSnapshotLimit: then none are kept, and the caller reads the clips.
func (c *ClipCounts) Renamed() (snapshots []RenamedSnapshot, ok bool) {
	return c.renamed, !c.manyRenamed
}

// countsCache keeps the current snapshot. gen moves on every invalidation; a
// snapshot built under an older generation is never stored or reused.
type countsCache struct {
	mu     sync.Mutex
	gen    uint64
	cur    *ClipCounts
	builds flight[uint64, *ClipCounts]
}

// InvalidateClipCounts drops this process's clip counts, so the next read
// counts again. Call it after a write that changes which clips are listed
// or under which game: publishing, deleting, or changing a clip's game or
// privacy, and after a game changes.
func (s *Service) InvalidateClipCounts() {
	s.counts.mu.Lock()
	s.counts.gen++
	s.counts.cur = nil
	s.counts.mu.Unlock()
}

// ClipCounts returns a snapshot at most ClipCountsMaxAge old. Concurrent
// misses share one aggregate.
func (s *Service) ClipCounts(ctx context.Context) (*ClipCounts, error) {
	c := &s.counts
	c.mu.Lock()
	gen, cur := c.gen, c.cur
	c.mu.Unlock()
	if cur != nil && s.now().Sub(cur.built) < ClipCountsMaxAge {
		return cur, nil
	}
	return c.builds.do(ctx, gen, func(ctx context.Context) (*ClipCounts, error) {
		ctx, cancel := context.WithTimeout(ctx, clipCountsBuildTimeout)
		defer cancel()
		counts, err := s.countClips(ctx, gen)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.gen == gen {
			c.cur = counts
		}
		c.mu.Unlock()
		return counts, nil
	})
}

// countClips runs the aggregate: one index-only pass over the listed clips
// (clip_listed_game_idx), grouped by game, name snapshot and media kind. The
// rows come in the games' name order so Go never compares names itself:
// Postgres collation decides, as it does in every listing.
func (s *Service) countClips(ctx context.Context, gen uint64) (*ClipCounts, error) {
	out := &ClipCounts{gen: gen, built: s.now(), byID: make(map[string]int32)}
	var (
		gameID   *string
		kind     string
		count    int32
		renamed  bool
		snapshot *string
	)
	err := db.ForEach(ctx, s.pool, []any{&gameID, &kind, &count, &renamed, &snapshot}, func() {
		k := kindVideo
		if kind == MediaImage {
			k = kindImage
		}
		if gameID == nil {
			out.uncategorised[k] += count
			return
		}
		i, ok := out.byID[*gameID]
		if !ok {
			i = int32(len(out.games))
			out.byID[*gameID] = i
			out.games = append(out.games, gameCounts{id: *gameID})
		}
		out.games[i].counts[k] += count
		if renamed && !out.manyRenamed {
			n := len(out.renamed)
			if n == 0 || out.renamed[n-1].GameID != *gameID || out.renamed[n-1].Name != *snapshot {
				if n == renamedSnapshotLimit {
					out.renamed, out.manyRenamed = nil, true
					return
				}
				out.renamed = append(out.renamed, RenamedSnapshot{GameID: *gameID, Name: *snapshot})
				n++
			}
			out.renamed[n-1].counts[k] += count
		}
	},
		`with k as (
			select c.game_id, c.game, c.media_kind, count(*)::int as n
			from clip c
			where `+CountedClipConditions(MediaAll)+`
			group by c.game_id, c.game, c.media_kind
		 )
		 select k.game_id, k.media_kind, k.n,
			coalesce(lower(k.game) <> lower(g.name), false), k.game
		 from k
		 left join game g on g.id = k.game_id
		 where k.game_id is null or g.id is not null
		 order by g.name, g.id, k.game`)
	if err != nil {
		return nil, fmt.Errorf("count listed clips: %w", err)
	}
	for slot, media := range [3]string{MediaVideo, MediaImage, MediaAll} {
		var order []int32
		for i := range out.games {
			if countFor(out.games[i].counts, media) > 0 {
				order = append(order, int32(i))
			}
		}
		// Stable over the name order, so ties keep name asc, id asc.
		slices.SortStableFunc(order, func(a, b int32) int {
			return cmp.Compare(countFor(out.games[b].counts, media), countFor(out.games[a].counts, media))
		})
		out.order[slot] = order
		for i := range out.games {
			out.games[i].rank[slot] = -1
		}
		for pos, i := range order {
			out.games[i].rank[slot] = int32(pos)
		}
	}
	return out, nil
}
