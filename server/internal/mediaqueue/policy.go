package mediaqueue

import (
	"slices"
	"strings"

	"github.com/elster-works/funkbild/server/internal/media"
)

// action is what a claimed run does.
type action string

const (
	actionFull       action = "full"
	actionProbeHDR   action = "probe-hdr"
	actionThumbnail  action = "thumbnail"
	actionSkip       action = "skip"
	actionQuarantine action = "quarantine"
)

func (c *Claim) isImage() bool {
	return c.Row.SourceContentType != nil && strings.HasPrefix(*c.Row.SourceContentType, "image/")
}

const sourceOnlyFingerprint = "source-only"

// Source-only drafts have no settings-dependent outputs. Their fingerprint
// stays current across ladder changes but never matches a full encode.
func (c *Claim) fingerprint(settings media.Settings, facts media.FingerprintFacts) string {
	if c.DeferRenditions {
		return sourceOnlyFingerprint
	}
	return media.EncodeFingerprint(settings, facts)
}

// actionFor decides between a full run, an HDR probe, a thumbnail backfill, nothing
// (the committed media already matches the settings) and quarantine (the
// same encode already failed in this or a later retry generation).
func actionFor(c *Claim, snap *snapshot) action {
	if c.isImage() || c.Force || c.Status != "ready" || c.Facts == nil {
		return actionFull
	}
	expected := c.fingerprint(snap.settings, *c.Facts)
	failedGeneration := 0
	if c.EncodeFailedGeneration != nil {
		failedGeneration = *c.EncodeFailedGeneration
	}
	if c.EncodeFailedFingerprint != nil && *c.EncodeFailedFingerprint == expected &&
		failedGeneration >= snap.generation.RetryFailuresGeneration {
		return actionQuarantine
	}
	if c.EncodeFingerprint == nil || *c.EncodeFingerprint != expected {
		return actionFull
	}
	needsCut := c.Facts.TrimStartMs != nil && c.Facts.TrimEndMs != nil
	if (c.Row.CutKey != nil) != needsCut {
		return actionFull
	}
	if !c.DeferRenditions && c.Row.SourceHDR == nil && c.Row.SourceKey != nil &&
		slices.ContainsFunc(snap.settings.Tiers, func(t media.Tier) bool { return t.HDR }) {
		return actionProbeHDR
	}
	if c.Row.ThumbKey == nil && c.Row.ThumbFailedAt == nil && c.Row.SourceKey != nil {
		return actionThumbnail
	}
	return actionSkip
}

// MaxAttempts is how many runs a request gets before it fails for good. A
// run that dies without reporting (a crash, or a stall until its lease
// expires) still spends its attempt, so a clip that takes the server down
// cannot do so on every boot.
const MaxAttempts = 3
