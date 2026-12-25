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
	actionLadder     action = "ladder"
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

// ladder is the renditions the clip should have.
func (c *Claim) ladder(settings media.Settings, facts media.FingerprintFacts) []media.LadderStep {
	if c.DeferRenditions {
		return nil
	}
	return media.ExpectedLadder(settings, facts)
}

// reusable maps the steps of the clip's ladder that are encoded already to
// the names they are stored under. It is nil when the run has to encode
// everything, as a forced one does.
func (c *Claim) reusable(settings media.Settings, facts media.FingerprintFacts) map[string]string {
	if c.Force || c.Status != "ready" || c.EncodeFingerprint == nil {
		return nil
	}
	return media.ReusableSteps(*c.EncodeFingerprint, settings, facts)
}

// hasLadder reports whether the clip already has every rendition it should,
// so that only surplus ones, names or the link preview are out of date.
func (c *Claim) hasLadder(settings media.Settings, facts media.FingerprintFacts) bool {
	reusable := c.reusable(settings, facts)
	return reusable != nil && !slices.ContainsFunc(c.ladder(settings, facts), func(step media.LadderStep) bool {
		_, ok := reusable[step.Name]
		return !ok
	})
}

// actionFor decides between a full run, a ladder update (the clip has every
// rendition it needs, but not only those), an HDR probe, a thumbnail
// backfill, nothing (the committed media already matches the settings) and
// quarantine (the same encode already failed in this or a later retry
// generation).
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
	current := c.EncodeFingerprint != nil && *c.EncodeFingerprint == expected
	if !current && !c.hasLadder(snap.settings, *c.Facts) {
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
	if !current {
		return actionLadder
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
