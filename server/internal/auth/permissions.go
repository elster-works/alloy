package auth

import (
	"slices"
	"strings"
)

const (
	// PermClipsRead grants read access to clips, media, downloads, own library,
	// queue, storage usage, and browsing on auth-gated instances.
	PermClipsRead = "clips:read"
	// PermClipsUploadDraft grants private-only clip uploads (with auto-deferred
	// renditions), upload lifecycle, game lookup/identify, storage usage, and
	// reading the caller's own clip status by ID.
	PermClipsUploadDraft = "clips:upload_draft"
	// PermClipsUpload grants uploading clips with any privacy (private,
	// unlisted, public). Implies PermClipsUploadDraft.
	PermClipsUpload = "clips:upload"
	// PermClipsWrite grants editing own clips (metadata, privacy/publish, trim,
	// poster, screenshot replace, re-encode, batch update, queue dismissal).
	PermClipsWrite = "clips:write"
	// PermClipsDelete grants deleting own clips (single or batch).
	PermClipsDelete = "clips:delete"
	// PermProfileWrite grants editing own profile, avatar/banner, themes, and
	// user blocks.
	PermProfileWrite = "profile:write"

	// PermClipsModerate grants viewing, editing, deleting, re-encoding, and
	// re-announcing any user's clips.
	PermClipsModerate = "clips:moderate"
	// PermGamesManage grants managing the game catalog and custom game artwork.
	PermGamesManage = "games:manage"
	// PermUsersManage grants listing/updating/suspending/deleting users,
	// setting quotas, assigning groups (within own permissions), and creating
	// invites and passkey links.
	PermUsersManage = "users:manage"
	// PermInstanceManage grants managing instance configuration, webhooks, and
	// permission groups.
	PermInstanceManage = "instance:manage"
)

// AllPermissions lists every valid permission in canonical order.
var AllPermissions = []string{
	PermClipsRead,
	PermClipsUploadDraft,
	PermClipsUpload,
	PermClipsWrite,
	PermClipsDelete,
	PermProfileWrite,
	PermClipsModerate,
	PermGamesManage,
	PermUsersManage,
	PermInstanceManage,
}

// PermSet is a compact bitmask of permissions.
type PermSet uint32

const (
	bitClipsRead PermSet = 1 << iota
	bitClipsUploadDraft
	bitClipsUpload
	bitClipsWrite
	bitClipsDelete
	bitProfileWrite
	bitClipsModerate
	bitGamesManage
	bitUsersManage
	bitInstanceManage
)

// PermAll holds every defined permission.
const PermAll = bitClipsRead | bitClipsUploadDraft | bitClipsUpload | bitClipsWrite |
	bitClipsDelete | bitProfileWrite | bitClipsModerate | bitGamesManage |
	bitUsersManage | bitInstanceManage

var permBits = map[string]PermSet{
	PermClipsRead:        bitClipsRead,
	PermClipsUploadDraft: bitClipsUploadDraft,
	PermClipsUpload:      bitClipsUpload,
	PermClipsWrite:       bitClipsWrite,
	PermClipsDelete:      bitClipsDelete,
	PermProfileWrite:     bitProfileWrite,
	PermClipsModerate:    bitClipsModerate,
	PermGamesManage:      bitGamesManage,
	PermUsersManage:      bitUsersManage,
	PermInstanceManage:   bitInstanceManage,
}

// PermBit returns the single-permission bit for name, or (0, false) if unknown.
func PermBit(name string) (PermSet, bool) {
	b, ok := permBits[name]
	return b, ok
}

// ValidPermission reports whether name is a defined permission.
func ValidPermission(name string) bool {
	_, ok := permBits[name]
	return ok
}

// ParsePermSet parses a slice of permission names into a PermSet. It returns
// false if any element is not a valid permission.
func ParsePermSet(names []string) (PermSet, bool) {
	var set PermSet
	for _, name := range names {
		b, ok := permBits[name]
		if !ok {
			return 0, false
		}
		set |= b
	}
	return set, true
}

// ParsePermCSV parses a comma-separated list of permission names (as returned
// by SQL string_agg / array_to_string). Unknown tokens are ignored.
func ParsePermCSV(raw string) PermSet {
	if raw == "" {
		return 0
	}
	var set PermSet
	for raw != "" {
		var item string
		if i := strings.IndexByte(raw, ','); i >= 0 {
			item, raw = raw[:i], raw[i+1:]
		} else {
			item, raw = raw, ""
		}
		if b, ok := permBits[item]; ok {
			set |= b
		}
	}
	return set
}

// ParseScopeParam parses a space-separated OAuth-style scope parameter into a
// canonical permission list and bitmask. Empty, malformed, or unknown items
// fail validation.
func ParseScopeParam(raw string) ([]string, PermSet, bool) {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return nil, 0, false
	}
	set, ok := ParsePermSet(fields)
	if !ok || set == 0 {
		return nil, 0, false
	}
	return set.Names(), set, true
}

// Expand returns p with implied permissions filled in (clips:upload implies
// clips:upload_draft).
func (p PermSet) Expand() PermSet {
	if p&bitClipsUpload != 0 {
		p |= bitClipsUploadDraft
	}
	return p
}

// Has reports whether p grants perm (accounting for clips:upload implying
// clips:upload_draft).
func (p PermSet) Has(perm string) bool {
	b, ok := permBits[perm]
	if !ok {
		return false
	}
	return p.Expand()&b != 0
}

// HasAny reports whether p grants at least one of perms.
func (p PermSet) HasAny(perms ...string) bool {
	exp := p.Expand()
	for _, perm := range perms {
		if b, ok := permBits[perm]; ok && exp&b != 0 {
			return true
		}
	}
	return false
}

// HasAll reports whether p grants every permission in perms.
func (p PermSet) HasAll(perms ...string) bool {
	exp := p.Expand()
	for _, perm := range perms {
		b, ok := permBits[perm]
		if !ok || exp&b == 0 {
			return false
		}
	}
	return true
}

// Contains reports whether p covers every permission in other (accounting for
// implications).
func (p PermSet) Contains(other PermSet) bool {
	return p.Expand()&other.Expand() == other.Expand()
}

// IsAdmin reports whether p holds full administrative control (both
// instance:manage and users:manage), used for last-admin lockout protection.
func (p PermSet) IsAdmin() bool {
	return p&(bitInstanceManage|bitUsersManage) == (bitInstanceManage | bitUsersManage)
}

// IntersectPerms computes the effective permissions of a token capped to its
// user's current permissions, preserving exact requested bits while respecting
// that clips:upload implies clips:upload_draft in both directions.
func IntersectPerms(user, token PermSet) PermSet {
	res := user & token
	if token&bitClipsUpload != 0 && user&bitClipsUpload == 0 && user&bitClipsUploadDraft != 0 {
		res |= bitClipsUploadDraft
	}
	if user&bitClipsUpload != 0 && token&bitClipsUploadDraft != 0 {
		res |= bitClipsUploadDraft
	}
	return res
}

// Names returns the permissions in p in canonical order. Always returns a
// non-nil slice so JSON encodes [] instead of null.
func (p PermSet) Names() []string {
	out := make([]string, 0, len(AllPermissions))
	for _, name := range AllPermissions {
		if p&permBits[name] != 0 {
			out = append(out, name)
		}
	}
	return out
}

// NormalizePermissions validates and deduplicates permission names into
// canonical order.
func NormalizePermissions(names []string) ([]string, PermSet, bool) {
	set, ok := ParsePermSet(names)
	if !ok {
		return nil, 0, false
	}
	return set.Names(), set, true
}

// EqualPermissions reports whether two permission lists represent the same set.
func EqualPermissions(a, b []string) bool {
	pa, oka := ParsePermSet(a)
	pb, okb := ParsePermSet(b)
	return oka && okb && slices.Equal(pa.Names(), pb.Names())
}
