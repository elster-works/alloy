package server_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

var (
	longOnce sync.Once
	longPath string
	longErr  error
)

// longVideo is an input whose 720p encode takes seconds on one thread, so
// a transcode is reliably in flight when the test shuts the app down.
func longVideo(t *testing.T) []byte {
	t.Helper()
	dir := inputs(t)
	longOnce.Do(func() {
		longPath = filepath.Join(dir, "long.mp4")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=20",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=20",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", longPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			longErr = fmt.Errorf("%v\n%s", err, out)
		}
	})
	if longErr != nil {
		t.Fatalf("generate long input: %v", longErr)
	}
	data, err := os.ReadFile(longPath)
	testutil.NoError(t, err)
	return data
}

// childProcesses lists the live and zombie children of this process, as
// "pid comm state".
func childProcesses(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatalf("read /proc: %v", err)
	}
	self := os.Getpid()
	var out []string
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...; comm may contain spaces.
		s := string(stat)
		end := strings.LastIndexByte(s, ')')
		if end < 0 {
			continue
		}
		fields := strings.Fields(s[end+1:])
		if len(fields) < 2 {
			continue
		}
		if ppid, _ := strconv.Atoi(fields[1]); ppid == self {
			comm := s[strings.IndexByte(s, '(')+1 : end]
			out = append(out, fmt.Sprintf("%d %s %s", pid, comm, fields[0]))
		}
	}
	return out
}

// appGoroutines returns the stacks of goroutines running server code, other
// than the test's own.
func appGoroutines() []string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var out []string
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "github.com/elster-works/funkbild/server/internal/") &&
			!strings.Contains(g, "internal/server_test.") {
			out = append(out, g)
		}
	}
	return out
}

// TestCloseWithWorkInFlight shuts the app down while a transcode runs, a
// part upload is streaming and an event stream is open: Close must return
// promptly, stop ffmpeg, and leave no goroutine of the app behind.
func TestCloseWithWorkInFlight(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("child process accounting reads /proc")
	}
	long := longVideo(t)
	x := newE2E(t, slowLadder)
	if kids := childProcesses(t); len(kids) != 0 {
		t.Fatalf("child processes before the test: %v", kids)
	}
	admin := x.setupAdmin(t, "root")
	events := admin.c.OpenStream(t, "/api/v1/me/clip-queue/events")

	// A transcode in flight.
	transcoding := uploadClip(t, admin.c, long, "video/mp4", map[string]any{"title": "long"})
	testutil.Eventually(t, transcodeTimeout, "ffmpeg to run", func() (bool, string) {
		kids := childProcesses(t)
		for _, k := range kids {
			if strings.Contains(k, "ffmpeg") {
				return true, ""
			}
		}
		clip := getClip(t, admin.c, transcoding.ID)
		if clip.Status == "ready" && !clip.EncodeActive {
			t.Fatalf("the encode finished before the test could catch it in flight; make the input longer")
		}
		return false, fmt.Sprint(kids, " ", clip.state())
	})

	// A part upload in flight: the body arrives slowly through a pipe.
	var created struct {
		ClipID string `json:"clipId"`
	}
	spectest.Check(t, admin.c.Do("POST", "/api/v1/clips", map[string]any{
		"contentType": "video/mp4", "sizeBytes": 4 << 20, "title": "streaming",
	}).Expect(t, 201), "createClip").JSON(t, &created)
	pr, pw := io.Pipe()
	uploadDone := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest("PUT", admin.c.BaseURL+"/api/v1/clips/"+created.ClipID+"/upload/parts/1", pr)
		for name, values := range admin.c.Header {
			req.Header[name] = values
		}
		req.ContentLength = 4 << 20
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := admin.c.HTTP.Do(req)
		if err != nil {
			// The test aborts the body, so the client usually gives up
			// before the server answers.
			uploadDone <- "client error: " + err.Error()
			return
		}
		io.Copy(io.Discard, res.Body) //nolint:errcheck
		res.Body.Close()
		uploadDone <- res.Status
	}()
	if _, err := pw.Write(bytes.Repeat([]byte{0x42}, 256<<10)); err != nil {
		t.Fatalf("start streaming the part: %v", err)
	}
	testutil.Eventually(t, 10*time.Second, "the part to reach storage", func() (bool, string) {
		files := x.clipFiles(t, created.ClipID)
		return len(files) > 0, fmt.Sprint(files)
	})

	// The detector below must see the app while it runs, or its silence
	// after Close would prove nothing.
	if running := appGoroutines(); len(running) == 0 {
		t.Fatalf("no app goroutines found while the app runs")
	}

	closed := make(chan struct{})
	start := time.Now()
	go func() {
		x.close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(30 * time.Second):
		buf := make([]byte, 1<<20)
		t.Fatalf("Close did not return within 30s\n%s", buf[:runtime.Stack(buf, true)])
	}
	t.Logf("Close returned after %s", time.Since(start).Round(time.Millisecond))
	if kids := childProcesses(t); len(kids) != 0 {
		t.Errorf("child processes after Close: %v", kids)
	}

	events.ExpectEnd(t, 10*time.Second)

	// The upload handler finishes once its client gives up.
	pw.CloseWithError(io.ErrUnexpectedEOF)
	select {
	case outcome := <-uploadDone:
		t.Logf("the interrupted part upload ended: %s", outcome)
	case <-time.After(10 * time.Second):
		t.Errorf("the part upload never finished")
	}

	testutil.Eventually(t, 10*time.Second, "app goroutines to exit", func() (bool, string) {
		leaked := appGoroutines()
		return len(leaked) == 0, fmt.Sprintf("%d goroutines:\n%s", len(leaked), strings.Join(leaked, "\n\n"))
	})
}

// slowLadder makes the long input's renditions take seconds.
var slowLadder = map[string]string{
	"FUNKBILD_TRANSCODE_TIERS":   `[{"height":720,"maxFps":30,"maxrateKbps":2500,"og":true},{"height":480,"maxFps":30,"maxrateKbps":1500}]`,
	"FUNKBILD_TRANSCODE_THREADS": "1",
}

// TestDeleteDuringTranscode deletes a clip while its renditions encode:
// edits that need an idle clip are refused meanwhile, the delete stops
// ffmpeg before it answers, and no file of the clip survives.
func TestDeleteDuringTranscode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("child process accounting reads /proc")
	}
	long := longVideo(t)
	x := newE2E(t, slowLadder)
	admin := x.setupAdmin(t, "root")

	clip := uploadClip(t, admin.c, long, "video/mp4", map[string]any{"title": "long"})
	// Ready (source and poster committed) while the renditions still encode.
	testutil.Eventually(t, transcodeTimeout, "the clip to be ready with renditions encoding", func() (bool, string) {
		clip = getClip(t, admin.c, clip.ID)
		if clip.Status == "ready" && !clip.EncodeActive {
			t.Fatalf("the encode finished before the test could catch it in flight; make the input longer")
		}
		return clip.Status == "ready" && clip.EncodeActive, clip.state()
	})
	spectest.Check(t, admin.c.Do("POST", "/api/v1/clips/"+clip.ID+"/trim",
		map[string]any{"startMs": 1000, "endMs": 5000}), "trimClip").ExpectError(t, 409, "clip_busy")
	spectest.Check(t, admin.c.Do("POST", "/api/v1/clips/"+clip.ID+"/re-encode", nil), "reEncodeClip").ExpectError(t, 409, "clip_busy")
	// Playback works while the ladder encodes.
	fetch(t, x.browser(), "/api/v1/clips/"+clip.ID+"/media/source", "getClipSource", 206, "Range", "bytes=0-1023")

	testutil.Eventually(t, 30*time.Second, "an ffmpeg child", func() (bool, string) {
		kids := childProcesses(t)
		return len(kids) > 0, fmt.Sprint(kids)
	})
	spectest.Check(t, admin.c.Do("DELETE", "/api/v1/clips/"+clip.ID, nil).Expect(t, 204), "deleteClip")
	if kids := childProcesses(t); len(kids) != 0 {
		t.Errorf("ffmpeg still running after the delete answered: %v", kids)
	}
	spectest.Check(t, admin.c.Get("/api/v1/clips/"+clip.ID).Expect(t, 404), "getClip")
	testutil.Eventually(t, 30*time.Second, "the clip's files to be deleted", func() (bool, string) {
		files := x.clipFiles(t, clip.ID)
		return len(files) == 0, fmt.Sprint(files)
	})
	if n := x.count(t, `select count(*) from clip_rendition where clip_id = $1`, clip.ID); n != 0 {
		t.Errorf("%d renditions survived", n)
	}
	// Nothing the stopped run did lands afterwards.
	x.close()
	if files := x.clipFiles(t, clip.ID); len(files) != 0 {
		t.Errorf("files reappeared after the delete: %v", files)
	}
}
