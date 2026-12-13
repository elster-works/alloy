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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
	"time"
)

type seedData struct {
	ClipIDs     []string `json:"clip_ids"`
	ViewClipIDs []string `json:"view_clip_ids"`
	Usernames   []string `json:"usernames"`
	GameSlugs   []string `json:"game_slugs"`
	Tags        []string `json:"tags"`
	SearchTerms []string `json:"search_terms"`
}

type sessionsData struct {
	Tokens []string `json:"tokens"`
	Users  []string `json:"users"`
}

type varyKind int

const (
	varyNone varyKind = iota
	varyClip
	varyUsername
	varySlug
	varyTag
	varySearch
)

type verifyKind int

const (
	verifyNone verifyKind = iota
	verifyItems
	verifyArray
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
	Vary           varyKind
	Verify         verifyKind
}

func scenarios() []scenario {
	rangeHeader := map[string]string{"Range": "bytes=0-65535"}
	return []scenario{
		{Name: "health", Method: "GET", Path: "/health"},
		{Name: "feed_recent", Method: "GET", Path: "/api/v1/feed?sort=recent&limit=24", Verify: verifyItems},
		{Name: "feed_top", Method: "GET", Path: "/api/v1/feed?sort=top&limit=24", Verify: verifyItems},
		{Name: "clip_detail", Method: "GET", Path: "/api/v1/clips/{clip}", Vary: varyClip, Verify: verifyObject},
		{Name: "clip_detail_auth", Method: "GET", Path: "/api/v1/clips/{clip}", Auth: true, Vary: varyClip, Verify: verifyObject},
		{Name: "session", Method: "GET", Path: "/api/v1/auth/session", Auth: true, Verify: verifyObject},
		{Name: "search", Method: "GET", Path: "/api/v1/search?q={q}", Vary: varySearch, Verify: verifySearch},
		{Name: "games_list", Method: "GET", Path: "/api/v1/games?limit=24", Verify: verifyItems},
		{Name: "game_detail", Method: "GET", Path: "/api/v1/games/{slug}", Vary: varySlug, Verify: verifyObject},
		{Name: "profile", Method: "GET", Path: "/api/v1/users/{username}", Vary: varyUsername, Verify: verifyObject},
		{Name: "profile_clips", Method: "GET", Path: "/api/v1/users/{username}/clips?limit=24", Vary: varyUsername, Verify: verifyItems},
		{Name: "tag_clips", Method: "GET", Path: "/api/v1/tags/{tag}/clips", Vary: varyTag, Verify: verifyItems},
		{Name: "thumbnail", Method: "GET", Path: "/api/v1/clips/{clip}/media/thumbnail", Vary: varyClip},
		{Name: "thumbnail_webp", Method: "GET", Path: "/api/v1/clips/{clip}/media/thumbnail?w=320", Vary: varyClip},
		{Name: "rendition_range", Method: "GET", Path: "/api/v1/clips/{clip}/media/renditions/720p", Headers: rangeHeader, Vary: varyClip},
		{Name: "rendition_full", Method: "GET", Path: "/api/v1/clips/{clip}/media/renditions/720p", Vary: varyClip},
		// Authenticated on purpose: anonymous views are rate limited to 60 per
		// address per 10 minutes, which would make the scenario measure 429s.
		{Name: "view", Method: "POST", Path: "/api/v1/clips/{clip}/views", Auth: true, RotateSessions: true, Vary: varyClip},
	}
}

type settings struct {
	DurationMS  int64  `json:"duration_ms"`
	WarmupMS    int64  `json:"warmup_ms"`
	Concurrency int    `json:"concurrency"`
	Only        string `json:"only,omitempty"`
}

type latencyStats struct {
	P50MS float64 `json:"p50_ms"`
	P90MS float64 `json:"p90_ms"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
}

type scenarioResult struct {
	Name                      string       `json:"name"`
	Method                    string       `json:"method"`
	Path                      string       `json:"path"`
	Requests                  int64        `json:"requests"`
	Errors                    int64        `json:"errors"`
	RequestsPerSecond         float64      `json:"requests_per_second"`
	LatencyMS                 latencyStats `json:"latency_ms"`
	ResponseBytes             int64        `json:"response_bytes"`
	ResponseBytesPerSecond    float64      `json:"response_bytes_per_second"`
	CPUSeconds                float64      `json:"cpu_seconds"`
	CPUMillisecondsPerRequest float64      `json:"cpu_milliseconds_per_request"`
	PeakRSSBytes              int64        `json:"peak_rss_bytes"`
	ErrorSample               string       `json:"error_sample,omitempty"`
	Verified                  bool         `json:"verified"`
	Skipped                   bool         `json:"skipped"`
	SkipReason                string       `json:"skip_reason,omitempty"`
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

	all := scenarios()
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
			DurationMS:  duration.Milliseconds(),
			WarmupMS:    warmup.Milliseconds(),
			Concurrency: *concurrency,
			Only:        *only,
		},
		Memory: memorySummary{IdleRSSBytes: idleRSS, IdleHWMBytes: idleHWM},
	}

	failures := 0
	for _, sc := range selected {
		path := sc.path(data, 0)
		verifyErr := verifyScenario(client, *baseURL, sc, data, sessions.Tokens)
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
			_ = drive(warmCtx, client, *baseURL, sc, data, *concurrency, sessions.Tokens)
			cancel()
		}

		cpuStart, err := readCPU(*pid)
		if err != nil {
			return err
		}
		stopSampling := samplePeakRSS(*pid)
		ctx, cancel := context.WithTimeout(context.Background(), *duration)
		dr := drive(ctx, client, *baseURL, sc, data, *concurrency, sessions.Tokens)
		cancel()
		peak := stopSampling()
		cpuEnd, err := readCPU(*pid)
		if err != nil {
			return err
		}
		cpu := cpuEnd - cpuStart
		if cpu < 0 {
			cpu = 0
		}

		res := scenarioResult{
			Name:                      sc.Name,
			Method:                    sc.Method,
			Path:                      path,
			Requests:                  dr.Requests,
			Errors:                    dr.Errors,
			RequestsPerSecond:         perSecond(dr.Requests, dr.Elapsed),
			LatencyMS:                 percentileStats(dr.Latency),
			ResponseBytes:             dr.Bytes,
			ResponseBytesPerSecond:    perSecond(dr.Bytes, dr.Elapsed),
			CPUSeconds:                cpu.Seconds(),
			CPUMillisecondsPerRequest: millisecondsPerRequest(cpu, dr.Requests),
			PeakRSSBytes:              peak,
			ErrorSample:               dr.ErrorSample,
			Verified:                  true,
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
	known := map[string]bool{}
	var selected []scenario
	for _, sc := range all {
		known[sc.Name] = true
		if wanted[sc.Name] {
			selected = append(selected, sc)
		}
	}
	for name := range wanted {
		if !known[name] {
			return nil, fmt.Errorf("unknown scenario %q", name)
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("--only selected no scenarios")
	}
	return selected, nil
}

func (sc scenario) path(data seedData, n int) string {
	path := sc.Path
	switch sc.Vary {
	case varyClip:
		path = strings.ReplaceAll(path, "{clip}", data.ClipIDs[n%len(data.ClipIDs)])
	case varyUsername:
		path = strings.ReplaceAll(path, "{username}", data.Usernames[n%len(data.Usernames)])
	case varySlug:
		path = strings.ReplaceAll(path, "{slug}", data.GameSlugs[n%len(data.GameSlugs)])
	case varyTag:
		path = strings.ReplaceAll(path, "{tag}", data.Tags[n%len(data.Tags)])
	case varySearch:
		path = strings.ReplaceAll(path, "{q}", url.QueryEscape(data.SearchTerms[n%len(data.SearchTerms)]))
	}
	return path
}

func (sc scenario) token(tokens []string, n int) string {
	token := tokens[0]
	if sc.RotateSessions && len(tokens) > 1 {
		token = tokens[n%len(tokens)]
	}
	return token
}

func newRequest(ctx context.Context, method, rawURL string, sc scenario, tokens []string, n int) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "alloy-bench/1")
	if sc.Auth {
		req.Header.Set("Cookie", "alloy_session="+sc.token(tokens, n))
	}
	for key, value := range sc.Headers {
		req.Header.Set(key, value)
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	return req, nil
}

func verifyScenario(client *http.Client, baseURL string, sc scenario, data seedData, tokens []string) error {
	path := sc.path(data, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := newRequest(ctx, sc.Method, baseURL+path, sc, tokens, 0)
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
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("status %d: %s", resp.StatusCode, truncate(string(body), 2000))
	}
	if err := checkVerify(body, sc.Verify); err != nil {
		return err
	}
	return nil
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
		if items, ok := value.([]any); ok {
			if len(items) == 0 {
				return fmt.Errorf("expected non-empty items array (%s)", truncate(string(body), 500))
			}
			return nil
		}
		obj, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("expected array or object with items, got %T", value)
		}
		items, ok := obj["items"].([]any)
		if !ok || len(items) == 0 {
			return fmt.Errorf("expected non-empty items array (%s)", truncate(string(body), 500))
		}
	case verifyArray:
		items, ok := value.([]any)
		if !ok || len(items) == 0 {
			return fmt.Errorf("expected non-empty JSON array (%s)", truncate(string(body), 500))
		}
	case verifySearch:
		obj, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("expected search object, got %T", value)
		}
		nonEmpty := false
		for _, key := range []string{"clips", "games", "users"} {
			if items, ok := obj[key].([]any); ok && len(items) > 0 {
				nonEmpty = true
			}
		}
		if !nonEmpty {
			return fmt.Errorf("search returned no clips, games or users (%s)", truncate(string(body), 500))
		}
	case verifyObject:
		obj, ok := value.(map[string]any)
		if !ok || len(obj) == 0 {
			return fmt.Errorf("expected non-empty JSON object (%s)", truncate(string(body), 500))
		}
	}
	return nil
}

func drive(ctx context.Context, client *http.Client, baseURL string, sc scenario, data seedData, concurrency int, tokens []string) driveResult {
	var seq atomic.Int64
	start := time.Now()
	var wg sync.WaitGroup
	results := make([]driveResult, concurrency)
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			var local driveResult
			for {
				if ctx.Err() != nil {
					break
				}
				n := int(seq.Add(1) - 1)
				path := sc.path(data, n)
				req, err := newRequest(ctx, sc.Method, baseURL+path, sc, tokens, n)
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
				local.Bytes += written
				local.Latency = append(local.Latency, latency)
				if readErr != nil || resp.StatusCode < 200 || resp.StatusCode > 299 {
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
			if local.Requests > 0 {
				results[slot] = local
			}
		}(worker)
	}
	wg.Wait()
	elapsed := time.Since(start)

	var out driveResult
	out.Elapsed = elapsed
	for _, r := range results {
		out.Requests += r.Requests
		out.Errors += r.Errors
		out.Bytes += r.Bytes
		out.Latency = append(out.Latency, r.Latency...)
		if out.ErrorSample == "" {
			out.ErrorSample = r.ErrorSample
		}
	}
	if out.Elapsed <= 0 {
		out.Elapsed = elapsed
	}
	return out
}

func percentileStats(latencies []time.Duration) latencyStats {
	if len(latencies) == 0 {
		return latencyStats{}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	at := func(q float64) float64 {
		index := int(math.Ceil(q*float64(len(latencies)))) - 1
		if index < 0 {
			index = 0
		}
		if index >= len(latencies) {
			index = len(latencies) - 1
		}
		return float64(latencies[index].Microseconds()) / 1000
	}
	return latencyStats{
		P50MS: at(0.50),
		P90MS: at(0.90),
		P99MS: at(0.99),
		MaxMS: float64(latencies[len(latencies)-1].Microseconds()) / 1000,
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
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "VmRSS:":
			rss, err = parseKB(fields[1])
			if err != nil {
				return 0, 0, err
			}
		case "VmHWM:":
			hwm, err = parseKB(fields[1])
			if err != nil {
				return 0, 0, err
			}
		}
	}
	return rss, hwm, nil
}

func parseKB(value string) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, err
	}
	return n * 1024, nil
}

func readCPU(pid int) (time.Duration, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	text := string(raw)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0, errors.New("malformed /proc stat")
	}
	fields := strings.Fields(text[end+1:])
	// After the comm field: state is field 3, utime is field 14 and stime 15.
	if len(fields) < 13 {
		return 0, errors.New("short /proc stat")
	}
	user, err := strconv.ParseUint(fields[11], 10, 64)
	if err != nil {
		return 0, err
	}
	system, err := strconv.ParseUint(fields[12], 10, 64)
	if err != nil {
		return 0, err
	}
	// Linux reports these in USER_HZ, which is 100 on every architecture
	// Alloy targets.
	return time.Duration(user+system) * time.Second / 100, nil
}

func samplePeakRSS(pid int) func() int64 {
	var peak atomic.Int64
	if rss, _, err := readStatus(pid); err == nil {
		peak.Store(rss)
	}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if rss, _, err := readStatus(pid); err == nil && rss > peak.Load() {
					peak.Store(rss)
				}
			}
		}
	}()
	return func() int64 {
		close(done)
		if rss, _, err := readStatus(pid); err == nil && rss > peak.Load() {
			peak.Store(rss)
		}
		return peak.Load()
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
	fmt.Fprintln(w, "scenario\trequests\terrors\trps\tp50 ms\tp90 ms\tp99 ms\tmax ms\tMiB/s\tcpu ms/req\tpeak RSS MiB")
	for _, sc := range results.Scenarios {
		if sc.Skipped {
			fmt.Fprintf(w, "%s\t-\t-\t-\t-\t-\t-\t-\t-\t-\t%s\n", sc.Name, "skipped: "+truncate(sc.SkipReason, 80))
			continue
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%.0f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.3f\t%.1f\n",
			sc.Name, sc.Requests, sc.Errors, sc.RequestsPerSecond,
			sc.LatencyMS.P50MS, sc.LatencyMS.P90MS, sc.LatencyMS.P99MS, sc.LatencyMS.MaxMS,
			float64(sc.ResponseBytesPerSecond)/(1024*1024),
			sc.CPUMillisecondsPerRequest,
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
