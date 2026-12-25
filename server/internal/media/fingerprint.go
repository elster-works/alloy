package media

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// FingerprintFacts are the source facts an encode depends on besides the
// settings.
type FingerprintFacts struct {
	Height    int
	SourceHDR bool
	// SourceFPS is the persisted source frame rate; 0 means unknown.
	SourceFPS   int
	TrimStartMs *int64
	TrimEndMs   *int64
}

// PersistedSourceFPS is the frame rate stored on the clip row: rounded, and
// 0 when unknown.
func PersistedSourceFPS(fps *float64) int {
	if fps == nil || math.IsNaN(*fps) || math.IsInf(*fps, 0) {
		return 0
	}
	return int(math.Round(*fps))
}

type fingerprintStep struct {
	Name    string `json:"n"`
	Height  int    `json:"h"`
	FPS     int    `json:"fps"`
	CapFPS  bool   `json:"cap"`
	Maxrate int    `json:"mr"`
	Codec   Codec  `json:"c"`
	OG      bool   `json:"og"`
}

// output is the step without what can change while its file stays the same:
// its name, which depends on the other tiers, and the link preview flag.
func (s fingerprintStep) output() fingerprintStep {
	s.OG = false
	if strings.HasSuffix(s.Name, hdrNameSuffix) {
		s.Name = hdrNameSuffix
	} else {
		s.Name = ""
	}
	return s
}

type fingerprint struct {
	SourceHDR    bool              `json:"hdr,omitempty"`
	AudioBitrate int               `json:"a"`
	Cut          *[2]int64         `json:"cut"`
	Steps        []fingerprintStep `json:"steps"`
}

// EncodeFingerprint summarises everything that shapes a clip's encoded
// media. A stored fingerprint that differs from the current one means the
// renditions are stale. Only the effective ladder matters for this clip.
func EncodeFingerprint(s Settings, facts FingerprintFacts) string {
	data, err := json.Marshal(newFingerprint(s, facts))
	if err != nil {
		panic(err) // plain structs always marshal
	}
	return string(data)
}

func newFingerprint(s Settings, facts FingerprintFacts) fingerprint {
	fp := fingerprint{SourceHDR: facts.SourceHDR, AudioBitrate: s.AudioBitrateKbps, Steps: []fingerprintStep{}}
	if facts.TrimStartMs != nil && facts.TrimEndMs != nil {
		fp.Cut = &[2]int64{*facts.TrimStartMs, *facts.TrimEndMs}
	}
	for _, step := range ExpectedLadder(s, facts) {
		fp.Steps = append(fp.Steps, fingerprintStep{
			Name: step.Name, Height: step.Height, FPS: step.FPS, CapFPS: step.CapFPS,
			Maxrate: step.Tier.MaxrateKbps, Codec: step.Codec, OG: step.OG,
		})
	}
	return fp
}

// ReusableSteps finds the steps of the ladder for s and facts that a clip
// with the stored fingerprint has encoded already. It maps the name of each
// to the name it was encoded under. It returns nil when nothing the clip has
// can be reused: the fingerprint describes no ladder, or the cut, the audio
// or the source's dynamic range changed, which every rendition depends on.
func ReusableSteps(stored string, s Settings, facts FingerprintFacts) map[string]string {
	var have fingerprint
	if err := json.Unmarshal([]byte(stored), &have); err != nil {
		return nil
	}
	want := newFingerprint(s, facts)
	sameCut := (have.Cut == nil) == (want.Cut == nil) && (have.Cut == nil || *have.Cut == *want.Cut)
	if !sameCut || have.AudioBitrate != want.AudioBitrate || have.SourceHDR != want.SourceHDR {
		return nil
	}
	names := map[string]string{}
	for _, step := range want.Steps {
		i := slices.IndexFunc(have.Steps, func(old fingerprintStep) bool { return old.output() == step.output() })
		if i >= 0 {
			names[step.Name] = have.Steps[i].Name
		}
	}
	return names
}
