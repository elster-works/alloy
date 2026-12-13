package media

import (
	"encoding/json"
	"math"
)

// FingerprintFacts are the source facts an encode depends on besides the
// settings.
type FingerprintFacts struct {
	Height int
	// SourceFPS is the persisted source frame rate; 0 means unknown.
	SourceFPS   int
	TrimStartMs *int64
	TrimEndMs   *int64
}

// ExpectedLadder is the ladder an encode with these facts produces.
func ExpectedLadder(s Settings, facts FingerprintFacts) []LadderStep {
	var fps *float64
	if facts.SourceFPS != 0 {
		v := float64(facts.SourceFPS)
		fps = &v
	}
	return EffectiveLadder(s, facts.Height, fps)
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

type fingerprint struct {
	Quality      int               `json:"q"`
	AudioBitrate int               `json:"a"`
	Cut          *[2]int64         `json:"cut"`
	Steps        []fingerprintStep `json:"steps"`
}

// EncodeFingerprint summarises everything that shapes a clip's encoded
// media. A stored fingerprint that differs from the current one means the
// renditions are stale. Only the effective ladder matters for this clip.
func EncodeFingerprint(s Settings, facts FingerprintFacts) string {
	fp := fingerprint{Quality: s.Quality, AudioBitrate: s.AudioBitrateKbps, Steps: []fingerprintStep{}}
	if facts.TrimStartMs != nil && facts.TrimEndMs != nil {
		fp.Cut = &[2]int64{*facts.TrimStartMs, *facts.TrimEndMs}
	}
	for _, step := range ExpectedLadder(s, facts) {
		fp.Steps = append(fp.Steps, fingerprintStep{
			Name: step.Name, Height: step.Height, FPS: step.FPS, CapFPS: step.CapFPS,
			Maxrate: step.Tier.MaxrateKbps, Codec: step.Codec, OG: step.OG,
		})
	}
	data, err := json.Marshal(fp)
	if err != nil {
		panic(err) // plain structs always marshal
	}
	return string(data)
}
