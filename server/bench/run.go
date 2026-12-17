package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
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
	Name           string
	Method         string
	Path           string
	Auth           bool
	RotateSessions bool
	Headers        map[string]string
	Values         []string // replace {} in Path, cycling through the seed
	Verify         verifyKind
	// Status is the one status that counts as success; zero accepts any 2xx.
	Status int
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
		{Name: "view", Method: "POST", Path: "/api/v1/clips/{}/views", Auth: true, RotateSessions: true, Values: data.ClipIDs},
	}
}

type settings struct {
	DurationMS  int64  `json:"duration_ms"`
	WarmupMS    int64  `json:"warmup_ms"`
	Concurrency int    `json:"concurrency"`
	Only        string `json:"only,omitempty"`
	// AcceptEncoding is sent with every request; empty asks for identity.
	AcceptEncoding string `json:"accept_encoding"`
}

type latencyStats struct {
	P50MS float64 `json:"p50_ms"`
	P90MS float64 `json:"p90_ms"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
}

type scenarioResult struct {
	Name                   string       `json:"name"`
	Method                 string       `json:"method"`
	Path                   string       `json:"path"`
	Requests               int64        `json:"requests"`
	Errors                 int64        `json:"errors"`
	RequestsPerSecond      float64      `json:"requests_per_second"`
	LatencyMS              latencyStats `json:"latency_ms"`
	ResponseBytes          int64        `json:"response_bytes"`
	ResponseBytesPerSecond float64      `json:"response_bytes_per_second"`
	// WireBytesPerRequest is the response as sent: the encoded body plus the
	// status line and headers.
	WireBytesPerRequest       float64 `json:"wire_bytes_per_request"`
	CPUSeconds                float64 `json:"cpu_seconds"`
	CPUMillisecondsPerRequest float64 `json:"cpu_milliseconds_per_request"`
	// The database figures are zero when the run had no --postgres-pid.
	DBCPUSeconds                float64 `json:"db_cpu_seconds"`
	DBCPUMillisecondsPerRequest float64 `json:"db_cpu_milliseconds_per_request"`
	PeakRSSBytes                int64   `json:"peak_rss_bytes"`
	ErrorSample                 string  `json:"error_sample,omitempty"`
	Verified                    bool    `json:"verified"`
	Skipped                     bool    `json:"skipped"`
	SkipReason                  string  `json:"skip_reason,omitempty"`
}

type memorySummary struct {
	IdleRSSBytes  int64 `json:"idle_rss_bytes"`
	IdleHWMBytes  int64 `json:"idle_hwm_bytes"`
	FinalRSSBytes int64 `json:"final_rss_bytes"`
	FinalHWMBytes int64 `json:"final_hwm_bytes"`
	PeakRSSBytes  int64 `json:"peak_rss_bytes"`
}

type resultsFile struct {
	Label       string           `json:"label"`
	GeneratedAt string           `json:"generated_at"`
	BaseURL     string           `json:"base_url"`
	PID         int              `json:"pid"`
	Settings    settings         `json:"settings"`
	Scenarios   []scenarioResult `json:"scenarios"`
	Memory      memorySummary    `json:"memory"`
}

type driveResult struct {
	Requests    int64
	Errors      int64
	Bytes       int64
	HeaderBytes int64
	Latency     []time.Duration
	Elapsed     time.Duration
	ErrorSample string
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

	data, sessions, err := loadRunInputs(*storage)
	if err != nil {
		return err
	}
	if len(sessions.Tokens) == 0 {
		return errors.New("sessions.json has no tokens; re-run seed")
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

	transport := &http.Transport{
		Proxy:               nil,
		MaxIdleConns:        *concurrency * 2,
		MaxIdleConnsPerHost: *concurrency,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
		ForceAttemptHTTP2:   false,
	}
	client := &http.Client{Transport: transport}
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
		Settings: settings{
			DurationMS:     duration.Milliseconds(),
			WarmupMS:       warmup.Milliseconds(),
			Concurrency:    *concurrency,
			Only:           *only,
			AcceptEncoding: *acceptEncoding,
		},
		Memory: memorySummary{IdleRSSBytes: idleRSS, IdleHWMBytes: idleHWM},
	}

	failures := 0
	for _, sc := range selected {
		path := sc.path(0)
		verifyErr := verifyScenario(client, *baseURL, sc, sessions.Tokens)
		if verifyErr != nil {
			failures++
			fmt.Fprintf(os.Stderr, "verify FAIL %-22s %s %s\n  %v\n", sc.Name, sc.Method, path, verifyErr)
			results.Scenarios = append(results.Scenarios, scenarioResult{
				Name:       sc.Name,
				Method:     sc.Method,
				Path:       path,
				Skipped:    true,
				SkipReason: verifyErr.Error(),
			})
			continue
		}
		fmt.Printf("verify ok   %-22s %s %s\n", sc.Name, sc.Method, path)

		if *warmup > 0 {
			warmCtx, cancel := context.WithTimeout(context.Background(), *warmup)
			_ = drive(warmCtx, client, *baseURL, sc, *concurrency, sessions.Tokens)
			cancel()
		}

		cpuStart, err := readCPU(*pid)
		if err != nil {
			return err
		}
		dbStart, err := readPostgresCPU(*postgresPID)
		if err != nil {
			return err
		}
		stopSampling := samplePeakRSS(*pid)
		ctx, cancel := context.WithTimeout(context.Background(), *duration)
		dr := drive(ctx, client, *baseURL, sc, *concurrency, sessions.Tokens)
		cancel()
		peak := stopSampling()
		cpuEnd, err := readCPU(*pid)
		if err != nil {
			return err
		}
		dbEnd, err := readPostgresCPU(*postgresPID)
		if err != nil {
			return err
		}
		cpu := max(0, cpuEnd-cpuStart)
		dbCPU := max(0, dbEnd-dbStart)

		res := scenarioResult{
			Name:                        sc.Name,
			Method:                      sc.Method,
			Path:                        path,
			Requests:                    dr.Requests,
			Errors:                      dr.Errors,
			RequestsPerSecond:           perSecond(dr.Requests, dr.Elapsed),
			LatencyMS:                   percentileStats(dr.Latency),
			ResponseBytes:               dr.Bytes,
			ResponseBytesPerSecond:      perSecond(dr.Bytes, dr.Elapsed),
			WireBytesPerRequest:         float64(dr.Bytes+dr.HeaderBytes) / float64(max(1, dr.Requests-dr.Errors)),
			CPUSeconds:                  cpu.Seconds(),
			CPUMillisecondsPerRequest:   millisecondsPerRequest(cpu, dr.Requests),
			DBCPUSeconds:                dbCPU.Seconds(),
			DBCPUMillisecondsPerRequest: millisecondsPerRequest(dbCPU, dr.Requests),
			PeakRSSBytes:                peak,
			ErrorSample:                 dr.ErrorSample,
			Verified:                    true,
		}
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
		return fmt.Errorf("%d scenario(s) failed verification and were skipped", failures)
	}
	return nil
}

func loadRunInputs(storage string) (seedData, sessionsData, error) {
	var data seedData
	var sessions sessionsData
	raw, err := os.ReadFile(storage + "/seed.json")
	if err != nil {
		return data, sessions, fmt.Errorf("read seed.json (run seed first): %w", err)
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return data, sessions, fmt.Errorf("parse seed.json: %w", err)
	}
	if len(data.ClipIDs) == 0 || len(data.Usernames) == 0 || len(data.GameSlugs) == 0 || len(data.Tags) == 0 || len(data.SearchTerms) == 0 {
		return data, sessions, errors.New("seed.json is missing scenario data; re-run seed")
	}
	raw, err = os.ReadFile(storage + "/sessions.json")
	if err != nil {
		return data, sessions, fmt.Errorf("read sessions.json (run seed first): %w", err)
	}
	if err := json.Unmarshal(raw, &sessions); err != nil {
		return data, sessions, fmt.Errorf("parse sessions.json: %w", err)
	}
	return data, sessions, nil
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

func (sc scenario) request(ctx context.Context, baseURL string, tokens []string, n int) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, sc.Method, baseURL+sc.path(n), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "alloy-bench/1")
	if sc.Auth {
		if !sc.RotateSessions {
			n = 0
		}
		req.Header.Set("Cookie", "alloy_session="+tokens[n%len(tokens)])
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := sc.request(ctx, baseURL, tokens, 0)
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
	if sc.Verify != verifyNone && resp.Header.Get("Content-Encoding") != "" {
		// The shape check wants the JSON itself; ask again without an encoding.
		plain := sc
		plain.Headers = map[string]string{}
		for key, value := range sc.Headers {
			if key != "Accept-Encoding" {
				plain.Headers[key] = value
			}
		}
		return verifyScenario(client, baseURL, plain, tokens)
	}
	return checkVerify(body, sc.Verify)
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

func drive(ctx context.Context, client *http.Client, baseURL string, sc scenario, concurrency int, tokens []string) driveResult {
	var seq atomic.Int64
	start := time.Now()
	var wg sync.WaitGroup
	results := make([]driveResult, concurrency)
	for slot := range results {
		wg.Go(func() {
			var local driveResult
			for ctx.Err() == nil {
				n := int(seq.Add(1) - 1)
				req, err := sc.request(ctx, baseURL, tokens, n)
				if err != nil {
					local.Errors++
					local.Requests++
					continue
				}
				began := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					if ctx.Err() != nil {
						break
					}
					local.Errors++
					local.Requests++
					if local.ErrorSample == "" {
						local.ErrorSample = err.Error()
					}
					continue
				}
				written, readErr := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if readErr != nil && ctx.Err() != nil {
					break
				}
				latency := time.Since(began)
				local.Requests++
				local.Latency = append(local.Latency, latency)
				if readErr == nil && sc.ok(resp.StatusCode) {
					local.Bytes += written
					local.HeaderBytes += headerBytes(resp)
				}
				if readErr != nil || !sc.ok(resp.StatusCode) {
					local.Errors++
					if local.ErrorSample == "" {
						if readErr != nil {
							local.ErrorSample = readErr.Error()
						} else {
							local.ErrorSample = fmt.Sprintf("status %d", resp.StatusCode)
						}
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
		out.HeaderBytes += r.HeaderBytes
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

// headerBytes is the size of the status line and header block as HTTP/1.1
// sends them. net/http keeps the parsed form only, so this rebuilds the
// length from it.
func headerBytes(resp *http.Response) int64 {
	n := len(resp.Proto) + 1 + len(resp.Status) + 2 + 2
	for key, values := range resp.Header {
		for _, value := range values {
			n += len(key) + 2 + len(value) + 2
		}
	}
	return int64(n)
}

// readPostgresCPU is the CPU time of the Postgres instance: every live
// child of the postmaster, plus what the postmaster has reaped. Backends
// are forked per connection, so no single process carries the total.
func readPostgresCPU(postmaster int) (time.Duration, error) {
	if postmaster <= 0 {
		return 0, nil
	}
	total, _, err := readProcessCPU(postmaster, true)
	if err != nil {
		return 0, fmt.Errorf("read postmaster %d: %w", postmaster, err)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		// A process that exits between ReadDir and the read moves its time
		// into the postmaster's reaped total, so skipping it loses nothing
		// beyond one sample.
		cpu, parent, err := readProcessCPU(pid, false)
		if err == nil && parent == postmaster {
			total += cpu
		}
	}
	return total, nil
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
			fmt.Fprintf(w, "%s\t-\t-\t-\t-\t-\t-\t-\t-\t-\t-\t%s\n", sc.Name, "skipped: "+truncate(sc.SkipReason, 80))
			continue
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%.0f\t%.2f\t%.2f\t%.2f\t%.2f\t%.0f\t%.3f\t%.3f\t%.1f\n",
			sc.Name, sc.Requests, sc.Errors, sc.RequestsPerSecond,
			sc.LatencyMS.P50MS, sc.LatencyMS.P90MS, sc.LatencyMS.P99MS, sc.LatencyMS.MaxMS,
			sc.WireBytesPerRequest,
			sc.CPUMillisecondsPerRequest,
			sc.DBCPUMillisecondsPerRequest,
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
