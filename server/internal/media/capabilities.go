package media

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	capabilityProbeTimeout = 15 * time.Second
	// capabilityOutputLimit bounds what one probe keeps of each stream.
	capabilityOutputLimit = 1 << 20
)

// Encoder probe outcomes.
const (
	EncoderOK      = "ok"
	EncoderFailed  = "failed"
	EncoderMissing = "missing"
)

// EncoderProbe is one codec × acceleration probe. Status is EncoderMissing
// when the encoder is not compiled into the binary, EncoderFailed when it is
// listed but a test encode errored (e.g. no GPU present), and EncoderOK when
// a test encode succeeded.
type EncoderProbe struct {
	Codec        Codec        `json:"codec"`
	Acceleration Acceleration `json:"acceleration"`
	Encoder      string       `json:"encoder"`
	Status       string       `json:"status"`
	// Error is the last non-empty stderr line of a failed probe.
	Error string `json:"error,omitempty"`
}

// Capabilities is what the configured ffmpeg can encode.
type Capabilities struct {
	FFmpegPath string `json:"ffmpegPath"`
	// Version is the first line of `ffmpeg -version`; nil when the binary
	// could not be started.
	Version  *string        `json:"version"`
	Jellyfin bool           `json:"jellyfin"`
	ProbedAt time.Time      `json:"probedAt"`
	Encoders []EncoderProbe `json:"encoders"`
}

type capabilityCache struct {
	mu       sync.Mutex
	device   string
	cached   *Capabilities
	inflight *capabilityProbe
}

type capabilityProbe struct {
	device string
	done   chan struct{}
	result Capabilities
}

// ProbeCapabilities reports what the configured ffmpeg can encode, testing
// the encoders against vaapiDevice (DefaultVAAPIDevice when empty). The
// result is cached per device, and concurrent callers for one device share
// a single probe, so repeated refreshes do not run the encoder matrix
// again. The probe itself runs to completion even if ctx ends; ctx only
// bounds the wait.
func (t *Tools) ProbeCapabilities(ctx context.Context, vaapiDevice string, refresh bool) (Capabilities, error) {
	if vaapiDevice == "" {
		vaapiDevice = DefaultVAAPIDevice
	}
	c := &t.capabilities
	c.mu.Lock()
	if c.cached != nil && !refresh && c.device == vaapiDevice {
		result := *c.cached
		c.mu.Unlock()
		return result, nil
	}
	probe := c.inflight
	if probe == nil || probe.device != vaapiDevice {
		probe = &capabilityProbe{device: vaapiDevice, done: make(chan struct{})}
		c.inflight = probe
		go func() {
			result := t.probeCapabilities(vaapiDevice)
			c.mu.Lock()
			probe.result = result
			c.device, c.cached = vaapiDevice, &probe.result
			if c.inflight == probe {
				c.inflight = nil
			}
			c.mu.Unlock()
			close(probe.done)
		}()
	}
	c.mu.Unlock()

	select {
	case <-probe.done:
		return probe.result, nil
	case <-ctx.Done():
		return Capabilities{}, ctx.Err()
	}
}

func (t *Tools) probeCapabilities(vaapiDevice string) Capabilities {
	ctx := context.Background()
	caps := Capabilities{FFmpegPath: t.FFmpeg, ProbedAt: time.Now().UTC()}
	version := t.runProbe(ctx, []string{"-version"})
	if version.spawnFailed {
		caps.Encoders = missingEncoderProbes()
		return caps
	}
	if line := firstNonEmptyLine(version.stdout); line != "" {
		caps.Version = &line
	}
	caps.Jellyfin = strings.Contains(strings.ToLower(version.stdout), "jellyfin")

	present := map[string]bool{}
	if listed := t.runProbe(ctx, []string{"-hide_banner", "-encoders"}); listed.ok {
		present = parseFFmpegEncoders(listed.stdout)
	}
	for _, codec := range Codecs {
		for _, accel := range Accelerations {
			name, ok := Encoder(codec, accel)
			if !ok || !present[name] {
				caps.Encoders = append(caps.Encoders, EncoderProbe{Codec: codec, Acceleration: accel, Encoder: EncoderName(codec, accel), Status: EncoderMissing})
				continue
			}
			s := DefaultSettings()
			s.VideoCodec, s.HardwareAcceleration, s.VAAPIDevice = codec, accel, vaapiDevice
			probe := EncoderProbe{Codec: codec, Acceleration: accel, Encoder: name, Status: EncoderOK}
			args, err := functionalProbeArgs(s)
			if err != nil {
				probe.Status, probe.Error = EncoderFailed, err.Error()
			} else if result := t.runProbe(ctx, args); !result.ok {
				probe.Status, probe.Error = EncoderFailed, lastNonEmptyLine(result.stderr)
			}
			caps.Encoders = append(caps.Encoders, probe)
		}
	}
	return caps
}

var encoderLine = regexp.MustCompile(`^\s*[VASDT.]{6}\s+(\S+)\s`)

func parseFFmpegEncoders(output string) map[string]bool {
	encoders := map[string]bool{}
	for line := range strings.SplitSeq(output, "\n") {
		if m := encoderLine.FindStringSubmatch(line); m != nil {
			encoders[m[1]] = true
		}
	}
	return encoders
}

// functionalProbeArgs encodes one frame of a black test pattern with the
// settings' encoder and discards it.
func functionalProbeArgs(s Settings) ([]string, error) {
	maxrate := 0
	if s.HardwareAcceleration == AccelVAAPI {
		maxrate = 1000
	}
	video, err := encoderVideoArgs(s, "", maxrate, false)
	if err != nil {
		return nil, err
	}
	args := append([]string{}, batchArgs...)
	args = append(args, encoderGlobalArgs(s)...)
	args = append(args,
		"-f", "lavfi",
		"-i", "color=black:s=256x256:r=30:d=0.1",
		"-vf", videoFilterChain(s, []string{"scale=-2:256:flags=lanczos"}, false),
	)
	args = append(args, video...)
	return append(args, "-frames:v", "1", "-f", "null", "-"), nil
}

func missingEncoderProbes() []EncoderProbe {
	var probes []EncoderProbe
	for _, codec := range Codecs {
		for _, accel := range Accelerations {
			probes = append(probes, EncoderProbe{Codec: codec, Acceleration: accel, Encoder: EncoderName(codec, accel), Status: EncoderMissing})
		}
	}
	return probes
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return "encoder probe failed"
}

type probeResult struct {
	ok          bool
	stdout      string
	stderr      string
	spawnFailed bool
}

// runProbe runs one capability probe; failures are part of the result.
func (t *Tools) runProbe(ctx context.Context, args []string) probeResult {
	var stdout, stderr boundedLines
	stdout.limit, stderr.limit = capabilityOutputLimit, capabilityOutputLimit
	err := Run(ctx, Process{
		Name:         "ffmpeg",
		Command:      t.FFmpeg,
		Args:         args,
		Timeout:      capabilityProbeTimeout,
		OnStdoutLine: stdout.add,
		OnStderrLine: stderr.add,
	})
	result := probeResult{stdout: stdout.String(), stderr: stderr.String()}
	switch Kind(err) {
	case FailureNone:
		result.ok = err == nil
		if err != nil {
			result.stderr, result.spawnFailed = err.Error(), true
		}
	case FailureExit:
	case FailureTimeout:
		result.stderr += "\nprobe timed out"
	default:
		result.stderr, result.spawnFailed = err.Error(), true
	}
	return result
}

// boundedLines collects lines up to a byte limit and drops the rest.
type boundedLines struct {
	b     strings.Builder
	limit int
}

func (l *boundedLines) add(line string) {
	if l.b.Len()+len(line)+1 > l.limit {
		return
	}
	if l.b.Len() > 0 {
		l.b.WriteByte('\n')
	}
	l.b.WriteString(line)
}

func (l *boundedLines) String() string { return l.b.String() }
