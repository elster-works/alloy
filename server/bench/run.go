package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"
)

type verifyKind int

const (
	verifyNone verifyKind = iota
	verifyItems
	verifySearch
	verifyObject
)

type scenario struct {
	Name    string
	Method  string
	Path    string
	Auth    bool
	Headers map[string]string
	Values  []string // replace {} in Path, cycling through the seed
	Verify  verifyKind
	// Status is the one status that counts as success; zero accepts any 2xx.
	Status int
	// Depth, when set, measures a page that many clips into the listing:
	// setup follows nextCursor from Path until it is that deep, then the
	// scenario requests the page at that cursor.
	Depth int
	// Prime sends one request for every value before the warmup, so each
	// measured request repeats one the server has already answered.
	Prime bool
	// FirstViews makes every request a (clip, account) pair nothing else
	// in the run touches, so each one takes the write path. The scenario
	// ends when the pairs run out, and it has no warmup, which would use
	// them up.
	FirstViews bool
	// VerifyValue replaces {} in the verify request, for a scenario whose
	// measured values must stay untouched until they are measured.
	VerifyValue string
}

// The view scenarios keep to their own accounts so that neither changes
// what the other measures. tokens[0] has the view history the seed wrote.
const (
	repeatViewAccount = 1
	firstViewAccounts = 2 // the first of them; every later token is one too
)

// firstViewPairs is how many requests of a FirstViews scenario are first
// views.
func (sc scenario) firstViewPairs(tokens []string) int {
	return len(sc.Values) * (len(tokens) - firstViewAccounts)
}

func (sc scenario) ok(status int) bool {
	if sc.Status != 0 {
		return status == sc.Status
	}
	return status >= 200 && status <= 299
}

func scenarios(data seedData) []scenario {
	queries := make([]string, len(data.SearchTerms))
	for i, term := range data.SearchTerms {
		queries[i] = url.QueryEscape(term)
	}
	rangeHeader := map[string]string{"Range": "bytes=0-65535"}
	// A seek into the middle of a production-sized rendition: 256 KiB from
	// 8 MiB in, which is what a player asks for after a scrub.
	seekHeader := map[string]string{"Range": "bytes=8388608-8650751"}
	// "*" matches any validator, so the scenario needs no ETag from the seed.
	revalidate := map[string]string{"If-None-Match": "*"}
	return []scenario{
		{Name: "health", Method: "GET", Path: "/health"},
		// The app shell is rebuilt for every page load; a clip permalink adds
		// the link-preview lookup.
		{Name: "shell", Method: "GET", Path: "/"},
		{Name: "shell_clip", Method: "GET", Path: "/games/" + data.GameSlugs[0] + "/clips/{}", Values: data.ClipIDs},
		// The two reads the web app's home page makes, as it makes them.
		{Name: "feed_home", Method: "GET", Path: "/api/v1/feed?filter=all&media=video&sort=recent&limit=20", Verify: verifyItems},
		{Name: "feed_chips", Method: "GET", Path: "/api/v1/feed/chips?media=video", Verify: verifyItems},
		{Name: "feed_recent", Method: "GET", Path: "/api/v1/feed?sort=recent&limit=24", Verify: verifyItems},
		{Name: "feed_top", Method: "GET", Path: "/api/v1/feed?sort=top&limit=24", Verify: verifyItems},
		// A page about 4000 clips into the recent feed, where the keyset
		// cursor decides how much of the index a page reads.
		{Name: "feed_recent_deep", Method: "GET", Path: "/api/v1/feed?sort=recent&limit=24", Verify: verifyItems, Depth: 4000},
		{Name: "clip_detail", Method: "GET", Path: "/api/v1/clips/{}", Values: data.ClipIDs, Verify: verifyObject},
		{Name: "clip_detail_auth", Method: "GET", Path: "/api/v1/clips/{}", Auth: true, Values: data.ClipIDs, Verify: verifyObject},
		{Name: "session", Method: "GET", Path: "/api/v1/auth/session", Auth: true, Verify: verifyObject},
		{Name: "search", Method: "GET", Path: "/api/v1/search?q={}", Values: queries, Verify: verifySearch},
		{Name: "games_list", Method: "GET", Path: "/api/v1/games?limit=24", Verify: verifyItems},
		{Name: "game_detail", Method: "GET", Path: "/api/v1/games/{}", Values: data.GameSlugs, Verify: verifyObject},
		{Name: "profile", Method: "GET", Path: "/api/v1/users/{}", Values: data.Usernames, Verify: verifyObject},
		{Name: "profile_clips", Method: "GET", Path: "/api/v1/users/{}/clips?limit=24", Values: data.Usernames, Verify: verifyItems},
		{Name: "tag_clips", Method: "GET", Path: "/api/v1/tags/{}/clips", Values: data.Tags, Verify: verifyItems},
		{Name: "thumbnail", Method: "GET", Path: "/api/v1/clips/{}/media/thumbnail", Values: data.ClipIDs},
		{Name: "thumbnail_webp", Method: "GET", Path: "/api/v1/clips/{}/media/thumbnail?w=320", Values: data.ClipIDs},
		{Name: "rendition_range", Method: "GET", Path: "/api/v1/clips/{}/media/renditions/720p", Headers: rangeHeader, Values: data.ClipIDs},
		{Name: "rendition_full", Method: "GET", Path: "/api/v1/clips/{}/media/renditions/720p", Values: data.ClipIDs},
		{Name: "thumbnail_revalidate", Method: "GET", Path: "/api/v1/clips/{}/media/thumbnail?w=640", Headers: revalidate, Values: data.ClipIDs, Status: http.StatusNotModified},
		{Name: "showcase_seek", Method: "GET", Path: "/api/v1/clips/{}/media/renditions/" + data.ShowcaseRenditions[0], Headers: seekHeader, Values: data.ShowcaseClipIDs, Status: http.StatusPartialContent},
		// Authenticated on purpose: anonymous views are rate limited to 60 per
		// address per 10 minutes, which would make the scenario measure 429s.
		// One account views every clip once before the warmup, so every
		// measured request is a repeat that the server only looks up.
		{Name: "view", Method: "POST", Path: "/api/v1/clips/{}/views", Auth: true, Prime: true, Values: data.ClipIDs},
		// The write path: a view the clip has not had yet, by accounts the
		// scenario above does not use. The last clip is kept for the verify
		// request.
		{Name: "view_first", Method: "POST", Path: "/api/v1/clips/{}/views", Auth: true, FirstViews: true,
			Values: data.ClipIDs[:len(data.ClipIDs)-1], VerifyValue: data.ClipIDs[len(data.ClipIDs)-1]},
	}
}

type settings struct {
	DurationMS  int64  `json:"duration_ms"`
	WarmupMS    int64  `json:"warmup_ms"`
	Concurrency int    `json:"concurrency"`
	Only        string `json:"only,omitempty"`
	// AcceptEncoding is sent with every request; empty asks for identity.
	AcceptEncoding string `json:"accept_encoding"`
	// Seed is a hash of seed.json, the rows the run reads, and Media a hash
	// of the files under the storage root.
	Seed  string `json:"seed"`
	Media string `json:"media"`
	// Workload has one entry per scenario, in the order they ran: its name
	// and a hash of what it sends.
	Workload []string `json:"workload"`
}

// comparable reports whether two runs measured the same workload. A
// scenario leaves rows and warm caches behind for the ones after it, so the
// scenarios have to match in order. One run may go on with more scenarios
// than the other: those have nothing to compare with, and nothing before
// them changes.
func (s settings) comparable(other settings) bool {
	shared := min(len(s.Workload), len(other.Workload))
	return s.DurationMS == other.DurationMS && s.WarmupMS == other.WarmupMS &&
		s.Concurrency == other.Concurrency &&
		s.AcceptEncoding == other.AcceptEncoding &&
		s.Seed == other.Seed && s.Media == other.Media &&
		shared > 0 && slices.Equal(s.Workload[:shared], other.Workload[:shared])
}

// fingerprint names the scenario and hashes everything that decides what
// it sends. The values themselves come from the seed, which has its own
// hash.
func (sc scenario) fingerprint() string {
	headers := make([]string, 0, len(sc.Headers))
	for key, value := range sc.Headers {
		headers = append(headers, key+": "+value)
	}
	slices.Sort(headers)
	sum := sha256.Sum256(fmt.Appendf(nil, "%s %s %t %d %d %t %t %q %d %q",
		sc.Method, sc.Path, sc.Auth, sc.Verify, sc.Status, sc.Prime, sc.FirstViews,
		sc.VerifyValue, sc.Depth, headers))
	return sc.Name + ":" + hex.EncodeToString(sum[:4])
}

type latencyStats struct {
	P50MS float64 `json:"p50_ms"`
	P90MS float64 `json:"p90_ms"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
}

type scenarioResult struct {
	Name   string `json:"name"`
	Method string `json:"method"`
	Path   string `json:"path"`
	// Requests are the answers that succeeded. Every figure below is over
	// these; a scenario with any error is failed and not compared.
	Requests               int64        `json:"requests"`
	Errors                 int64        `json:"errors"`
	RequestsPerSecond      float64      `json:"requests_per_second"`
	LatencyMS              latencyStats `json:"latency_ms"`
	ResponseBytes          int64        `json:"response_bytes"`
	ResponseBytesPerSecond float64      `json:"response_bytes_per_second"`
	// WireBytesPerRequest is what the client read off its connections per
	// answer: status line, headers, chunk framing and the encoded body.
	WireBytesPerRequest       float64 `json:"wire_bytes_per_request"`
	CPUSeconds                float64 `json:"cpu_seconds"`
	CPUMillisecondsPerRequest float64 `json:"cpu_milliseconds_per_request"`
	// DBCPUMeasured is false when the run had no --postgres-pid or the
	// backends' times could not be read consistently; the figures are then
	// zero and mean nothing.
	DBCPUMeasured               bool    `json:"db_cpu_measured"`
	DBCPUSeconds                float64 `json:"db_cpu_seconds"`
	DBCPUMillisecondsPerRequest float64 `json:"db_cpu_milliseconds_per_request"`
	PeakRSSBytes                int64   `json:"peak_rss_bytes"`
	ErrorSample                 string  `json:"error_sample,omitempty"`
	Verified                    bool    `json:"verified"`
	// Skipped scenarios have no figures: the verify request failed, or
	// requests failed while measuring. SkipReason says which.
	Skipped    bool   `json:"skipped"`
	SkipReason string `json:"skip_reason,omitempty"`
}

type memorySummary struct {
	IdleRSSBytes  int64 `json:"idle_rss_bytes"`
	IdleHWMBytes  int64 `json:"idle_hwm_bytes"`
	FinalRSSBytes int64 `json:"final_rss_bytes"`
	FinalHWMBytes int64 `json:"final_hwm_bytes"`
	PeakRSSBytes  int64 `json:"peak_rss_bytes"`
}

type resultsFile struct {
	Label       string `json:"label"`
	GeneratedAt string `json:"generated_at"`
	BaseURL     string `json:"base_url"`
	PID         int    `json:"pid"`
	// Revision and WebBuild say what was measured: the commit (with
	// "+changes" for a modified tree) and a hash of the web build's files.
	Revision  string           `json:"revision,omitempty"`
	WebBuild  string           `json:"web_build,omitempty"`
	Settings  settings         `json:"settings"`
	Scenarios []scenarioResult `json:"scenarios"`
	Memory    memorySummary    `json:"memory"`
}

type driveResult struct {
	// Requests are the answers that succeeded; Latency has one entry each.
	Requests    int64
	Errors      int64
	Bytes       int64
	Latency     []time.Duration
	Elapsed     time.Duration
	ErrorSample string
}

// countingConn adds up what the client reads, so a response's size on the
// wire includes the framing net/http hides.
type countingConn struct {
	net.Conn
	read *atomic.Int64
}

func (c countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	return n, err
}

func runBench(_ context.Context, args []string) error {
	fl := flag.NewFlagSet("run", flag.ContinueOnError)
	label := fl.String("label", "", "name recorded in the results, such as baseline")
	baseURL := fl.String("base-url", "", "server base URL")
	pid := fl.Int("pid", 0, "server process id")
	storage := fl.String("storage", "", "storage root written by seed")
	out := fl.String("out", "", "results JSON")
	duration := fl.Duration("duration", 10*time.Second, "measured duration per scenario")
	warmup := fl.Duration("warmup", 2*time.Second, "warmup duration per scenario")
	concurrency := fl.Int("concurrency", 64, "concurrent keep-alive connections")
	only := fl.String("only", "", "comma-separated scenario names")
	acceptEncoding := fl.String("accept-encoding", browserAcceptEncoding, "Accept-Encoding of every request; empty asks for identity")
	postgresPID := fl.Int("postgres-pid", 0, "postmaster process id, to measure database CPU")
	revision := fl.String("revision", "", "what is being measured, recorded in the results")
	webBuild := fl.String("web-build", "", "hash of the web build, recorded in the results")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *label == "" || *baseURL == "" || *storage == "" || *out == "" || *pid <= 0 {
		return errors.New("run needs --label, --base-url, --pid, --storage and --out")
	}
	if *duration <= 0 || *warmup < 0 || *concurrency <= 0 {
		return errors.New("--duration and --concurrency must be positive; --warmup may be zero")
	}
	*baseURL = strings.TrimRight(*baseURL, "/")

	data, sessions, seedHash, err := loadRunInputs(*storage)
	if err != nil {
		return err
	}
	if len(sessions.Tokens) <= firstViewAccounts || len(data.ClipIDs) < 2 {
		return errors.New("the seed has too few sessions or clips; re-run seed")
	}
	media, err := mediaFingerprint(*storage)
	if err != nil {
		return err
	}

	all := scenarios(data)
	for i := range all {
		if *acceptEncoding == "" {
			continue
		}
		headers := map[string]string{"Accept-Encoding": *acceptEncoding}
		for key, value := range all[i].Headers {
			headers[key] = value
		}
		all[i].Headers = headers
	}
	selected, err := selectScenarios(all, *only)
	if err != nil {
		return err
	}

	var wireRead atomic.Int64
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return countingConn{Conn: conn, read: &wireRead}, nil
		},
		MaxIdleConns:        *concurrency * 2,
		MaxIdleConnsPerHost: *concurrency,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
		ForceAttemptHTTP2:   false,
	}
	client := &http.Client{
		Transport: transport,
		// Requests run to their end, also past the measured time. This
		// bounds one that hangs.
		Timeout: time.Minute,
		// A redirect is an answer of its own, and none is expected.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()

	if _, _, err := readStatus(*pid); err != nil {
		return fmt.Errorf("read /proc/%d: %w", *pid, err)
	}
	time.Sleep(500 * time.Millisecond)
	idleRSS, idleHWM, err := readStatus(*pid)
	if err != nil {
		return err
	}

	results := resultsFile{
		Label:       *label,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		BaseURL:     *baseURL,
		PID:         *pid,
		Revision:    *revision,
		WebBuild:    *webBuild,
		Settings: settings{
			DurationMS:     duration.Milliseconds(),
			WarmupMS:       warmup.Milliseconds(),
			Concurrency:    *concurrency,
			Only:           *only,
			AcceptEncoding: *acceptEncoding,
			Seed:           seedHash,
			Media:          media,
		},
		Memory: memorySummary{IdleRSSBytes: idleRSS, IdleHWMBytes: idleHWM},
	}

	for _, sc := range selected {
		results.Settings.Workload = append(results.Settings.Workload, sc.fingerprint())
	}

	failures := 0
	for _, sc := range selected {
		// Everything before the measurement has to work too: figures taken
		// after a failed verify, prime or warmup describe something else.
		var prepareErr error
		if sc.Depth > 0 {
			sc, prepareErr = followCursor(client, *baseURL, sc, sessions.Tokens)
		}
		path := sc.path(0)
		if prepareErr == nil {
			prepareErr = verifyScenario(client, *baseURL, sc, sessions.Tokens)
		}
		var viewsBefore []int64
		if prepareErr == nil {
			viewsBefore, prepareErr = prepareScenario(client, *baseURL, sc, *concurrency, *warmup, sessions.Tokens)
		}
		if prepareErr != nil {
			failures++
			fmt.Fprintf(os.Stderr, "verify FAIL %-22s %s %s\n  %v\n", sc.Name, sc.Method, path, prepareErr)
			results.Scenarios = append(results.Scenarios, scenarioResult{
				Name:       sc.Name,
				Method:     sc.Method,
				Path:       path,
				Skipped:    true,
				SkipReason: prepareErr.Error(),
			})
			continue
		}
		fmt.Printf("verify ok   %-22s %s %s\n", sc.Name, sc.Method, path)

		cpuStart, err := readCPU(*pid)
		if err != nil {
			return err
		}
		dbStart, dbMeasured := readPostgresCPU(*postgresPID)
		wireStart := wireRead.Load()
		stopSampling := samplePeakRSS(*pid)
		// Answers per clip, for the check of a FirstViews scenario.
		var answered []atomic.Int64
		if sc.FirstViews {
			answered = make([]atomic.Int64, len(sc.Values))
		}
		dr := drive(client, *baseURL, sc, *concurrency, sessions.Tokens, *duration, sc.limit(sessions.Tokens), answered)
		peak := stopSampling()
		wire := wireRead.Load() - wireStart
		cpuEnd, err := readCPU(*pid)
		if err != nil {
			return err
		}
		dbEnd, dbEndMeasured := readPostgresCPU(*postgresPID)
		if cpuEnd < cpuStart {
			return fmt.Errorf("%s: the server's CPU time went backwards; is process %d still the server?", sc.Name, *pid)
		}
		cpu := cpuEnd - cpuStart
		// A total that went backwards was not read consistently.
		dbMeasured = dbMeasured && dbEndMeasured && dbEnd >= dbStart
		var dbCPU time.Duration
		if dbMeasured {
			dbCPU = dbEnd - dbStart
		}

		res := scenarioResult{
			Name:        sc.Name,
			Method:      sc.Method,
			Path:        path,
			Requests:    dr.Requests,
			Errors:      dr.Errors,
			ErrorSample: dr.ErrorSample,
			Verified:    true,
		}
		if dr.Errors == 0 && dr.Requests > 0 && sc.FirstViews {
			// The count may trail the requests by a few seconds.
			if err := waitForViews(client, *baseURL, sc, viewsBefore, answered); err != nil {
				dr.Errors, dr.ErrorSample = 1, err.Error()
				res.Errors, res.ErrorSample = dr.Errors, dr.ErrorSample
			}
		}
		if dr.Errors > 0 || dr.Requests == 0 {
			// Failing fast is cheap. Figures from a run with failures would
			// flatter whatever broke.
			failures++
			res.Skipped = true
			res.SkipReason = fmt.Sprintf("%d of %d requests failed: %s", dr.Errors, dr.Errors+dr.Requests, dr.ErrorSample)
			fmt.Fprintf(os.Stderr, "run FAIL    %-22s %s\n", sc.Name, res.SkipReason)
			results.Scenarios = append(results.Scenarios, res)
			continue
		}
		res.RequestsPerSecond = perSecond(dr.Requests, dr.Elapsed)
		res.LatencyMS = percentileStats(dr.Latency)
		res.ResponseBytes = dr.Bytes
		res.ResponseBytesPerSecond = perSecond(dr.Bytes, dr.Elapsed)
		// Every request ran to its end, so the bytes are whole answers.
		res.WireBytesPerRequest = float64(wire) / float64(dr.Requests)
		res.CPUSeconds = cpu.Seconds()
		res.CPUMillisecondsPerRequest = millisecondsPerRequest(cpu, dr.Requests)
		res.DBCPUMeasured = dbMeasured
		res.DBCPUSeconds = dbCPU.Seconds()
		res.DBCPUMillisecondsPerRequest = millisecondsPerRequest(dbCPU, dr.Requests)
		res.PeakRSSBytes = peak
		results.Scenarios = append(results.Scenarios, res)
		if peak > results.Memory.PeakRSSBytes {
			results.Memory.PeakRSSBytes = peak
		}
	}

	time.Sleep(5 * time.Second)
	finalRSS, finalHWM, err := readStatus(*pid)
	if err != nil {
		return err
	}
	results.Memory.FinalRSSBytes = finalRSS
	results.Memory.FinalHWMBytes = finalHWM

	if err := writeJSON(*out, results); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n\n", *out)
	printTable(results)
	if failures > 0 {
		return fmt.Errorf("%d scenario(s) failed and have no figures", failures)
	}
	return nil
}

func loadRunInputs(storage string) (data seedData, sessions sessionsData, seedHash string, err error) {
	raw, err := os.ReadFile(storage + "/seed.json")
	if err != nil {
		return data, sessions, "", fmt.Errorf("read seed.json (run seed first): %w", err)
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return data, sessions, "", fmt.Errorf("parse seed.json: %w", err)
	}
	if len(data.ClipIDs) == 0 || len(data.Usernames) == 0 || len(data.GameSlugs) == 0 || len(data.Tags) == 0 || len(data.SearchTerms) == 0 ||
		len(data.ShowcaseClipIDs) == 0 || len(data.ShowcaseRenditions) == 0 {
		return data, sessions, "", errors.New("seed.json is missing scenario data; re-run seed")
	}
	sum := sha256.Sum256(raw)
	seedHash = hex.EncodeToString(sum[:6])
	raw, err = os.ReadFile(storage + "/sessions.json")
	if err != nil {
		return data, sessions, "", fmt.Errorf("read sessions.json (run seed first): %w", err)
	}
	if err := json.Unmarshal(raw, &sessions); err != nil {
		return data, sessions, "", fmt.Errorf("parse sessions.json: %w", err)
	}
	return data, sessions, seedHash, nil
}

// clipViewCount reads a clip's view count as the API reports it.
func clipViewCount(client *http.Client, baseURL, clipID string) (int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/clips/"+clipID, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var clip struct {
		ViewCount *int64 `json:"viewCount"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&clip); err != nil || clip.ViewCount == nil {
		return 0, fmt.Errorf("read the view count of %s: status %d", clipID, resp.StatusCode)
	}
	return *clip.ViewCount, nil
}

// viewSamples are the clips of a FirstViews scenario whose counts are
// checked: the two ends of the list and its middle.
func (sc scenario) viewSamples() []int {
	last := len(sc.Values) - 1
	return slices.Compact([]int{0, min(1, last), last / 2, last})
}

// prepareScenario brings the server to the state the measurement starts
// from. For a FirstViews scenario that is only reading the counts it will
// check afterwards, which it returns.
func prepareScenario(client *http.Client, baseURL string, sc scenario, concurrency int, warmup time.Duration, tokens []string) ([]int64, error) {
	if sc.FirstViews {
		var counts []int64
		for _, index := range sc.viewSamples() {
			count, err := clipViewCount(client, baseURL, sc.Values[index])
			if err != nil {
				return nil, err
			}
			counts = append(counts, count)
		}
		return counts, nil
	}
	if sc.Prime {
		if dr := drive(client, baseURL, sc, concurrency, tokens, time.Minute, len(sc.Values), nil); dr.Errors > 0 || dr.Requests != int64(len(sc.Values)) {
			return nil, fmt.Errorf("prime: %d of %d requests succeeded: %s", dr.Requests, len(sc.Values), dr.ErrorSample)
		}
	}
	if warmup > 0 {
		if dr := drive(client, baseURL, sc, concurrency, tokens, warmup, math.MaxInt, nil); dr.Errors > 0 {
			return nil, fmt.Errorf("warmup: %d of %d requests failed: %s", dr.Errors, dr.Errors+dr.Requests, dr.ErrorSample)
		}
	}
	return nil, nil
}

// waitForViews confirms the first-view requests were counted: each sampled
// clip's count went up by the number of views it was sent, each from
// another account. The server may apply counts a few seconds late.
func waitForViews(client *http.Client, baseURL string, sc scenario, before []int64, answered []atomic.Int64) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		var behind string
		for i, index := range sc.viewSamples() {
			want := before[i] + answered[index].Load()
			now, err := clipViewCount(client, baseURL, sc.Values[index])
			if err != nil {
				return err
			}
			if now > want {
				return fmt.Errorf("first views were counted twice: %s has %d views, expected %d", sc.Values[index], now, want)
			}
			if now < want && behind == "" {
				behind = fmt.Sprintf("%s has %d views, expected %d", sc.Values[index], now, want)
			}
		}
		if behind == "" {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("first views were not all counted: " + behind)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func selectScenarios(all []scenario, only string) ([]scenario, error) {
	if strings.TrimSpace(only) == "" {
		return all, nil
	}
	wanted := map[string]bool{}
	for _, name := range strings.Split(only, ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			wanted[name] = true
		}
	}
	var selected []scenario
	for _, sc := range all {
		if wanted[sc.Name] {
			selected = append(selected, sc)
			delete(wanted, sc.Name)
		}
	}
	for name := range wanted {
		return nil, fmt.Errorf("unknown scenario %q", name)
	}
	if len(selected) == 0 {
		return nil, errors.New("--only selected no scenarios")
	}
	return selected, nil
}

func (sc scenario) path(n int) string {
	if len(sc.Values) == 0 {
		return sc.Path
	}
	return strings.Replace(sc.Path, "{}", sc.Values[n%len(sc.Values)], 1)
}

// limit is how many requests the scenario has to give.
func (sc scenario) limit(tokens []string) int {
	if sc.FirstViews {
		return sc.firstViewPairs(tokens)
	}
	return math.MaxInt
}

// request builds request n of the scenario. The verify request is n = -1.
func (sc scenario) request(baseURL string, tokens []string, n int) (*http.Request, error) {
	path := sc.path(max(n, 0))
	if n < 0 && sc.VerifyValue != "" {
		path = strings.Replace(sc.Path, "{}", sc.VerifyValue, 1)
	}
	req, err := http.NewRequest(sc.Method, baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "alloy-bench/1")
	if sc.Auth {
		token := tokens[0]
		switch {
		case sc.FirstViews:
			// One account after the other goes through every clip.
			accounts := len(tokens) - firstViewAccounts
			token = tokens[firstViewAccounts+(max(n, 0)/len(sc.Values))%accounts]
		case sc.Prime:
			token = tokens[repeatViewAccount]
		}
		req.Header.Set("Cookie", "alloy_session="+token)
	}
	for key, value := range sc.Headers {
		req.Header.Set(key, value)
	}
	if sc.Method != http.MethodGet && sc.Method != http.MethodHead {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	return req, nil
}

func verifyScenario(client *http.Client, baseURL string, sc scenario, tokens []string) error {
	req, err := sc.request(baseURL, tokens, -1)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return fmt.Errorf("read body: %w", readErr)
	}
	if !sc.ok(resp.StatusCode) {
		return fmt.Errorf("status %d: %s", resp.StatusCode, truncate(string(body), 2000))
	}
	if sc.Verify == verifyNone {
		return nil
	}
	// Check the body the measured requests get, in the encoding they get.
	switch encoding := resp.Header.Get("Content-Encoding"); encoding {
	case "":
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("gzip body: %w", err)
		}
		if body, err = io.ReadAll(zr); err != nil {
			return fmt.Errorf("gzip body: %w", err)
		}
	default:
		return fmt.Errorf("cannot check a %q body", encoding)
	}
	return checkVerify(body, sc.Verify)
}

// followCursor pages through sc's listing until sc.Depth clips are behind
// it and returns sc fixed on the page at that cursor. It asks for identity
// responses, since it reads the JSON.
func followCursor(client *http.Client, baseURL string, sc scenario, tokens []string) (scenario, error) {
	plain := sc
	plain.Headers = map[string]string{}
	base := sc.Path
	seen := 0
	for seen < sc.Depth {
		var page struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"nextCursor"`
		}
		req, err := plain.request(baseURL, tokens, 0)
		if err == nil {
			var resp *http.Response
			if resp, err = client.Do(req); err == nil {
				if resp.StatusCode != http.StatusOK {
					err = fmt.Errorf("status %d after %d clips", resp.StatusCode, seen)
				} else {
					err = json.NewDecoder(resp.Body).Decode(&page)
				}
				resp.Body.Close()
			}
		}
		if err != nil {
			return sc, fmt.Errorf("follow cursor: %w", err)
		}
		if page.NextCursor == nil {
			return sc, fmt.Errorf("listing ends after %d clips, before depth %d", seen+len(page.Items), sc.Depth)
		}
		seen += len(page.Items)
		plain.Path = base + "&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	sc.Path = plain.Path
	return sc, nil
}

func checkVerify(body []byte, kind verifyKind) error {
	if kind == verifyNone {
		return nil
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return fmt.Errorf("expected JSON: %w (%s)", err, truncate(string(body), 500))
	}
	switch kind {
	case verifyItems:
		var items []any
		switch v := value.(type) {
		case []any:
			items = v
		case map[string]any:
			items, _ = v["items"].([]any)
		default:
			return fmt.Errorf("expected array or object with items, got %T", value)
		}
		if len(items) == 0 {
			return fmt.Errorf("expected non-empty items array (%s)", truncate(string(body), 500))
		}
	case verifySearch:
		obj, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("expected search object, got %T", value)
		}
		for _, key := range []string{"clips", "games", "users"} {
			if items, ok := obj[key].([]any); ok && len(items) > 0 {
				return nil
			}
		}
		return fmt.Errorf("search returned no clips, games or users (%s)", truncate(string(body), 500))
	case verifyObject:
		obj, ok := value.(map[string]any)
		if !ok || len(obj) == 0 {
			return fmt.Errorf("expected non-empty JSON object (%s)", truncate(string(body), 500))
		}
	}
	return nil
}

// drive sends requests on every connection until the time is up or the
// scenario has no more to give. No request starts after that, and those in
// flight run to their end: a request cut off would leave part of an answer
// in the byte counts, and work in the server, that no figure accounts for.
// Elapsed runs until the last answer. answered, when given, counts the
// successful requests by value.
func drive(client *http.Client, baseURL string, sc scenario, concurrency int, tokens []string, duration time.Duration, limit int, answered []atomic.Int64) driveResult {
	var seq atomic.Int64
	start := time.Now()
	deadline := start.Add(duration)
	var wg sync.WaitGroup
	results := make([]driveResult, concurrency)
	for slot := range results {
		wg.Go(func() {
			var local driveResult
			fail := func(sample string) {
				local.Errors++
				if local.ErrorSample == "" {
					local.ErrorSample = sample
				}
			}
			for time.Now().Before(deadline) {
				n := int(seq.Add(1) - 1)
				if n >= limit {
					break
				}
				req, err := sc.request(baseURL, tokens, n)
				if err != nil {
					fail(err.Error())
					continue
				}
				// A worker can lose the CPU on the way here. The check that
				// counts is the one right before the request goes out.
				began := time.Now()
				if !began.Before(deadline) {
					break
				}
				resp, err := client.Do(req)
				if err != nil {
					fail(err.Error())
					continue
				}
				written, readErr := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				switch {
				case readErr != nil:
					fail(readErr.Error())
				case !sc.ok(resp.StatusCode):
					fail(fmt.Sprintf("status %d", resp.StatusCode))
				default:
					local.Requests++
					local.Latency = append(local.Latency, time.Since(began))
					local.Bytes += written
					if answered != nil {
						answered[n%len(answered)].Add(1)
					}
				}
			}
			results[slot] = local
		})
	}
	wg.Wait()

	out := driveResult{Elapsed: time.Since(start)}
	for _, r := range results {
		out.Requests += r.Requests
		out.Errors += r.Errors
		out.Bytes += r.Bytes
		out.Latency = append(out.Latency, r.Latency...)
		if out.ErrorSample == "" {
			out.ErrorSample = r.ErrorSample
		}
	}
	return out
}

func percentileStats(latencies []time.Duration) latencyStats {
	if len(latencies) == 0 {
		return latencyStats{}
	}
	slices.Sort(latencies)
	at := func(q float64) float64 {
		index := int(math.Ceil(q*float64(len(latencies)))) - 1
		return float64(latencies[index].Microseconds()) / 1000
	}
	return latencyStats{
		P50MS: at(0.50),
		P90MS: at(0.90),
		P99MS: at(0.99),
		MaxMS: at(1),
	}
}

func perSecond(n int64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 0
	}
	return float64(n) / elapsed.Seconds()
}

func millisecondsPerRequest(cpu time.Duration, requests int64) float64 {
	if requests <= 0 {
		return 0
	}
	return float64(cpu.Microseconds()) / 1000 / float64(requests)
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}

func readStatus(pid int) (rss, hwm int64, err error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, 0, err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[0] != "VmRSS:" && fields[0] != "VmHWM:") {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0, 0, err
		}
		if fields[0] == "VmRSS:" {
			rss = kb * 1024
		} else {
			hwm = kb * 1024
		}
	}
	return rss, hwm, nil
}

func readCPU(pid int) (time.Duration, error) {
	// Linux reports these in USER_HZ, which is 100 on every architecture
	// Alloy targets.
	cpu, _, err := readProcessCPU(pid, false)
	return cpu, err
}

// browserAcceptEncoding is what current Chromium, Firefox and Safari send.
// Measuring with it exercises the path real traffic takes.
const browserAcceptEncoding = "gzip, deflate, br, zstd"

// readPostgresCPU is the CPU time of the Postgres instance: every live
// child of the postmaster, plus what the postmaster has reaped. Backends
// are forked per connection, so no single process carries the total. It
// reports false when there is no postmaster to read or its backends kept
// exiting while they were being added up.
func readPostgresCPU(postmaster int) (time.Duration, bool) {
	if postmaster <= 0 {
		return 0, false
	}
	for range 5 {
		reaped, _, err := readProcessCPU(postmaster, true)
		if err != nil {
			return 0, false
		}
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return 0, false
		}
		var live time.Duration
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			cpu, parent, err := readProcessCPU(pid, false)
			if err == nil && parent == postmaster {
				live += cpu
			}
		}
		// A backend the postmaster reaped meanwhile is in neither sum or
		// in both. An unchanged reaped total rules that out.
		again, _, err := readProcessCPU(postmaster, true)
		if err == nil && again == reaped {
			return reaped + live, true
		}
	}
	return 0, false
}

// readProcessCPU returns a process's user and system time and its parent.
// withChildren adds the time of the children it has waited for.
func readProcessCPU(pid int, withChildren bool) (cpu time.Duration, parent int, err error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, err
	}
	text := string(raw)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0, 0, errors.New("malformed /proc stat")
	}
	// After the comm field: state is field 3, ppid 4, utime 14, stime 15,
	// cutime 16 and cstime 17.
	fields := strings.Fields(text[end+1:])
	if len(fields) < 15 {
		return 0, 0, errors.New("short /proc stat")
	}
	if parent, err = strconv.Atoi(fields[1]); err != nil {
		return 0, 0, err
	}
	last := 12
	if withChildren {
		last = 14
	}
	var ticks uint64
	for _, field := range fields[11 : last+1] {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		ticks += n
	}
	return time.Duration(ticks) * time.Second / 100, parent, nil
}

func samplePeakRSS(pid int) func() int64 {
	peak, _, _ := readStatus(pid)
	done := make(chan struct{})
	result := make(chan int64)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				result <- peak
				return
			case <-ticker.C:
				rss, _, _ := readStatus(pid)
				peak = max(peak, rss)
			}
		}
	}()
	return func() int64 {
		close(done)
		rss, _, _ := readStatus(pid)
		return max(<-result, rss)
	}
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func printTable(results resultsFile) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "scenario\trequests\terrors\trps\tp50 ms\tp90 ms\tp99 ms\tmax ms\twire B/req\tcpu ms/req\tdb cpu ms/req\tpeak RSS MiB")
	for _, sc := range results.Scenarios {
		if sc.Skipped {
			fmt.Fprintf(w, "%s\t-\t-\t-\t-\t-\t-\t-\t-\t-\t-\t%s\n", sc.Name, "failed: "+truncate(sc.SkipReason, 80))
			continue
		}
		dbCPU := "-"
		if sc.DBCPUMeasured {
			dbCPU = fmt.Sprintf("%.3f", sc.DBCPUMillisecondsPerRequest)
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%.0f\t%.2f\t%.2f\t%.2f\t%.2f\t%.0f\t%.3f\t%s\t%.1f\n",
			sc.Name, sc.Requests, sc.Errors, sc.RequestsPerSecond,
			sc.LatencyMS.P50MS, sc.LatencyMS.P90MS, sc.LatencyMS.P99MS, sc.LatencyMS.MaxMS,
			sc.WireBytesPerRequest,
			sc.CPUMillisecondsPerRequest,
			dbCPU,
			float64(sc.PeakRSSBytes)/(1024*1024),
		)
	}
	w.Flush()
	fmt.Printf("\nmemory %s: idle RSS %.1f MiB, peak RSS %.1f MiB, final RSS %.1f MiB (HWM %.1f MiB)\n",
		results.Label,
		float64(results.Memory.IdleRSSBytes)/(1024*1024),
		float64(results.Memory.PeakRSSBytes)/(1024*1024),
		float64(results.Memory.FinalRSSBytes)/(1024*1024),
		float64(results.Memory.FinalHWMBytes)/(1024*1024),
	)
}
