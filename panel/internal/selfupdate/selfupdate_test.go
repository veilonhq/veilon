package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/veilonhq/veilon/panel/internal/testutil"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.3.0", "v0.2.2", true}, {"v0.2.10", "v0.2.9", true}, {"v1.0.0", "v0.9.9", true},
		{"v0.2.2", "v0.2.2", false}, {"v0.2.1", "v0.2.2", false}, {"v0.3.0-rc1", "v0.2.2", false},
		{"v0.3.0", "dev", false}, {"garbage", "v0.1.0", false},
		// a pre-release or development build is older than the same release
		{"v0.3.20", "v0.3.20-dev", true}, {"v0.3.21", "v0.3.20-dev", true}, {"v0.3.20", "v0.3.21-dev", false},
		{"v0.3.20", "v0.3.20-rc.1+abc", true}, {"v0.3.20", "v0.3.20+abc", false}, {"v0.3.20-dev", "v0.3.19", false},
		{"v0.3.20-dev", "v0.3.20-dev", false}, {"v0.3.20", "e4cc753", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s,%s)=%v", c.a, c.b, got)
		}
	}
}

func script(version string, ok bool) []byte {
	run := "exec sleep 600"
	if !ok {
		run = "exit 1"
	}
	return []byte(fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = version ]; then echo \"veilon %s (commit x)\"; exit 0; fi\n%s\n", version, run))
}

type fakeSource struct {
	srv      *httptest.Server
	releases []map[string]any
	files    map[string][]byte
	hits     int
	mu       sync.Mutex
	fail     bool
	// limited answers the API with GitHub's rate limit; webHits counts the
	// web fallback's latest-release redirects.
	limited bool
	webHits int
}

func newSource(t *testing.T) *fakeSource {
	f := &fakeSource{files: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/web/releases/latest" {
			f.webHits++
			latest := ""
			for _, rel := range f.releases {
				tag := rel["tag_name"].(string)
				if !rel["prerelease"].(bool) && (latest == "" || Newer(tag, latest)) {
					latest = tag
				}
			}
			if latest == "" {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, f.srv.URL+"/web/releases/tag/"+latest, http.StatusFound)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/web/releases/download/"); ok {
			r.URL.Path = "/dl/" + rest
		}
		if r.URL.Path == "/releases" {
			f.hits++
			if f.limited {
				w.Header().Set("X-RateLimit-Remaining", "0")
				http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
				return
			}
			if f.fail {
				http.Error(w, "down", 503)
				return
			}
			_ = json.NewEncoder(w).Encode(f.releases)
			return
		}
		b, ok := f.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// publish adds a release with a binary for this arch and checksums.txt.
func (f *fakeSource) publish(tag string, bin []byte, badSum, pre bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256(bin)
	h := hex.EncodeToString(sum[:])
	if badSum {
		h = strings.Repeat("0", 64)
	}
	f.files["/dl/"+tag+"/"+AssetName()] = bin
	f.files["/dl/"+tag+"/checksums.txt"] = []byte(h + "  " + AssetName() + "\n")
	f.releases = append(f.releases, map[string]any{
		"tag_name": tag, "name": "Veilon " + tag, "body": "### Changes\n- something for " + tag, "prerelease": pre, "draft": false,
		"html_url": "https://example.invalid/" + tag, "published_at": time.Now().UTC().Format(time.RFC3339),
		"assets": []map[string]any{
			{"name": AssetName(), "browser_download_url": f.srv.URL + "/dl/" + tag + "/" + AssetName()},
			{"name": "checksums.txt", "browser_download_url": f.srv.URL + "/dl/" + tag + "/checksums.txt"},
		},
	})
}

func TestCheckerFiltersAndTolerates(t *testing.T) {
	src := newSource(t)
	src.publish("v0.2.3", script("v0.2.3", true), false, false)
	src.publish("v0.4.0-beta", script("v0.4.0-beta", true), false, true)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	c := &Checker{Current: "v0.2.2", URL: src.srv.URL + "/releases"}
	if err := c.CheckOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	r, _ := c.Latest()
	if r == nil || r.Tag != "v0.3.0" || !strings.Contains(r.Notes, "v0.3.0") {
		t.Fatalf("latest %+v", r)
	}
	// an unreachable source keeps the last answer
	src.fail = true
	if err := c.CheckOnce(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	if r2, _ := c.Latest(); r2 == nil || r2.Tag != "v0.3.0" {
		t.Fatal("last answer lost after a failed check")
	}
	up := &Checker{Current: "v0.3.0", URL: src.srv.URL + "/releases"}
	src.fail = false
	_ = up.CheckOnce(context.Background())
	if r, _ := up.Latest(); r != nil {
		t.Fatalf("up to date should report nothing, got %+v", r)
	}
}

// fakePanel answers /health with the version of the binary that is
// "running": Restart re-reads the installed binary.
type fakePanel struct {
	srv     *httptest.Server
	mu      sync.Mutex
	version string
	bin     string
}

func newPanel(t *testing.T, bin string) *fakePanel {
	p := &fakePanel{bin: bin}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		v := p.version
		p.mu.Unlock()
		if v == "" {
			http.Error(w, "down", 502)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "version": v})
	}))
	t.Cleanup(p.srv.Close)
	p.restart(context.Background())
	return p
}

// restart "starts" the installed binary: a binary whose main command
// exits at once never becomes healthy.
func (p *fakePanel) restart(ctx context.Context) error {
	out, _ := exec.Command(p.bin, "version").Output()
	v := strings.Fields(string(out))
	healthy := exec.Command("/bin/sh", "-c", "grep -q 'exit 1' "+p.bin).Run() != nil
	p.mu.Lock()
	defer p.mu.Unlock()
	p.version = ""
	if len(v) >= 2 && healthy {
		p.version = v[1]
	}
	return nil
}

func setup(t *testing.T) (*Updater, *fakeSource, *fakePanel) {
	t.Helper()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	bin := filepath.Join(binDir, "veilon")
	if err := os.WriteFile(bin, script("v0.2.2", true), 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "data", "veilon.db")
	_ = os.MkdirAll(filepath.Dir(dbPath), 0o755)
	src := newSource(t)
	panel := newPanel(t, bin)
	u := &Updater{DataDir: filepath.Join(dir, "data"), BinPath: bin, BackupDir: filepath.Join(dir, "backups"), DBDriver: "sqlite",
		DBDSN: sqlitePath(t, dbPath), Current: "v0.2.2", Restart: panel.restart, HealthTimeout: 3 * time.Second, APIURL: src.srv.URL + "/releases"}
	return u, src, panel
}

func sqlitePath(t *testing.T, p string) string {
	gdb := testutil.DBAt(t, p)
	gdb.Exec("INSERT INTO settings (key, value) VALUES ('marker', 'kept')")
	return p
}

func installed(t *testing.T, bin string) string {
	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(out))[1]
}

func TestUpdateSucceeds(t *testing.T) {
	u, src, panel := setup(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	err := u.Run(context.Background(), Request{Tag: "v0.3.0", HealthURL: panel.srv.URL + "/health"})
	if err != nil {
		t.Fatal(err)
	}
	st := ReadStatus(u.DataDir)
	if st == nil || st.Phase != PhaseDone || st.Running || st.FinishedAt == nil {
		t.Fatalf("status %+v", st)
	}
	if v := installed(t, u.BinPath); v != "v0.3.0" {
		t.Fatalf("installed %s", v)
	}
	if v := installed(t, filepath.Join(st.BackupDir, "veilon")); v != "v0.2.2" {
		t.Fatalf("backup binary %s", v)
	}
	if fi, err := os.Stat(filepath.Join(st.BackupDir, "veilon.db")); err != nil || fi.Size() == 0 {
		t.Fatalf("database backup missing: %v", err)
	}
	out, _ := exec.Command("/bin/sh", "-c", "grep -c marker "+filepath.Join(st.BackupDir, "veilon.db")).Output()
	if strings.TrimSpace(string(out)) == "0" {
		t.Fatal("database backup lacks the data")
	}
}

func TestUpdateChecksumMismatchChangesNothing(t *testing.T) {
	u, src, panel := setup(t)
	src.publish("v0.3.0", script("v0.3.0", true), true, false)
	err := u.Run(context.Background(), Request{Tag: "v0.3.0", HealthURL: panel.srv.URL + "/health"})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want checksum error, got %v", err)
	}
	if v := installed(t, u.BinPath); v != "v0.2.2" {
		t.Fatalf("binary changed to %s", v)
	}
	if st := ReadStatus(u.DataDir); st.Phase != PhaseFailed || st.Running {
		t.Fatalf("status %+v", st)
	}
	if ents, _ := os.ReadDir(u.BackupDir); len(ents) != 0 {
		t.Fatal("no backup should be made before verification passes")
	}
}

func TestUnhealthyUpdateRollsBack(t *testing.T) {
	u, src, panel := setup(t)
	src.publish("v0.3.0", script("v0.3.0", false), false, false)
	err := u.Run(context.Background(), Request{Tag: "v0.3.0", HealthURL: panel.srv.URL + "/health"})
	if err == nil {
		t.Fatal("expected a rollback error")
	}
	st := ReadStatus(u.DataDir)
	if st.Phase != PhaseRolledBack || st.Running || st.Error == "" {
		t.Fatalf("status %+v", st)
	}
	if v := installed(t, u.BinPath); v != "v0.2.2" {
		t.Fatalf("previous binary not restored: %s", v)
	}
	panel.mu.Lock()
	v := panel.version
	panel.mu.Unlock()
	if v != "v0.2.2" {
		t.Fatalf("panel not running the previous version: %q", v)
	}
}

func TestRequestValidation(t *testing.T) {
	u, src, panel := setup(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	src.publish("v0.3.1", script("v0.3.1", true), false, false)
	// only the newest stable release may be installed, never an older one
	for _, tag := range []string{"v0.2.1", "v0.3.0", "v9.9.9"} {
		if err := u.Run(context.Background(), Request{Tag: tag, HealthURL: panel.srv.URL + "/health"}); err == nil {
			t.Errorf("%s: expected refusal", tag)
		}
	}
	if v := installed(t, u.BinPath); v != "v0.2.2" {
		t.Fatalf("binary changed: %s", v)
	}
	// a second updater cannot run while one holds the lock
	_ = os.MkdirAll(Dir(u.DataDir), 0o755)
	_ = os.WriteFile(filepath.Join(Dir(u.DataDir), "update.lock"), []byte("1"), 0o600)
	if err := u.Run(context.Background(), Request{Tag: "v0.3.1"}); err != ErrBusy {
		t.Fatalf("want ErrBusy, got %v", err)
	}
}

func TestServiceStart(t *testing.T) {
	t.Setenv("VEILON_UPDATER_SPAWN", "1")
	src := newSource(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	dir := t.TempDir()
	c := &Checker{Current: "v0.2.2", URL: src.srv.URL + "/releases"}
	_ = c.CheckOnce(context.Background())
	// Self is a stub that records it was started.
	stub := filepath.Join(dir, "stub")
	_ = os.WriteFile(stub, []byte("#!/bin/sh\necho \"$@\" > "+filepath.Join(dir, "ran")+"\n"), 0o755)
	s := &Service{Checker: c, DataDir: filepath.Join(dir, "data"), Current: "v0.2.2", Self: stub, HealthURL: func() string { return "http://127.0.0.1:1/x/api/v1/health" }}
	if _, err := s.Start("v0.2.9", "admin"); err == nil {
		t.Fatal("unknown tag accepted")
	}
	st, err := s.Start("v0.3.0", "admin")
	if err != nil || st.Phase != PhaseQueued {
		t.Fatalf("start: %+v %v", st, err)
	}
	b, _ := os.ReadFile(RequestPath(s.DataDir))
	if !strings.Contains(string(b), `"tag": "v0.3.0"`) || !strings.Contains(string(b), "health") {
		t.Fatalf("request %s", b)
	}
	if _, err := s.Start("v0.3.0", "admin"); err != ErrBusy {
		t.Fatalf("second start: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if out, _ := os.ReadFile(filepath.Join(dir, "ran")); !strings.Contains(string(out), "self-update --run") {
		t.Fatalf("updater not spawned: %q", out)
	}
}

func TestLockLeftByDeadUpdaterIsCleared(t *testing.T) {
	dir := t.TempDir()
	u := &Updater{DataDir: dir}
	if err := os.MkdirAll(Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(Dir(dir), "update.lock")
	// a pid that cannot exist
	if err := os.WriteFile(p, []byte("2147483646\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := u.lock()
	if err != nil {
		t.Fatalf("stale lock blocked the updater: %v", err)
	}
	// a live holder (this process) keeps the lock
	if _, err := u.lock(); err != ErrBusy {
		t.Fatalf("second lock = %v, want ErrBusy", err)
	}
	unlock()
}

func TestCheckNowRateLimit(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	c := &Checker{Current: "v0.2.2", URL: src.srv.URL + "/releases", now: func() time.Time { return now }}
	cached, _, err := c.CheckNow(context.Background())
	if err != nil || cached || src.hits != 1 {
		t.Fatalf("first check cached=%v err=%v hits=%d", cached, err, src.hits)
	}
	// Inside the gap: no request, the cached answer.
	now = now.Add(10 * time.Second)
	cached, retry, err := c.CheckNow(context.Background())
	if err != nil || !cached || src.hits != 1 || retry != 20*time.Second {
		t.Fatalf("second check cached=%v retry=%v err=%v hits=%d", cached, retry, err, src.hits)
	}
	if r, _ := c.Latest(); r == nil || r.Tag != "v0.3.0" {
		t.Fatalf("latest %+v", r)
	}
	// After the gap a failure is reported and remembered inside the next gap.
	now = now.Add(ManualGap)
	src.mu.Lock()
	src.fail = true
	src.mu.Unlock()
	if cached, _, err = c.CheckNow(context.Background()); err == nil || cached || src.hits != 2 {
		t.Fatalf("failing check cached=%v err=%v hits=%d", cached, err, src.hits)
	}
	if cached, _, err = c.CheckNow(context.Background()); err == nil || !cached || src.hits != 2 {
		t.Fatalf("cached failure cached=%v err=%v hits=%d", cached, err, src.hits)
	}
	if r, _ := c.Latest(); r == nil {
		t.Fatal("last answer lost after a failed check")
	}
}

func TestFetchLatestRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := FetchLatest(context.Background(), srv.Client(), srv.URL, "v0.2.2")
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("want ErrRateLimited, got %v", err)
	}
}

// The automatic loop keeps its schedule after a manual check, skips a
// scheduled request that would duplicate a manual one, and both share the
// cached answer.
func TestAutoLoopSurvivesManualCheck(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	c := &Checker{Current: "v0.2.2", URL: src.srv.URL + "/releases", FirstDelay: 20 * time.Millisecond, Interval: 60 * time.Millisecond, gap: 40 * time.Millisecond}
	hits := func() int { src.mu.Lock(); defer src.mu.Unlock(); return src.hits }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	waitFor := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for hits() < n {
			if time.Now().After(deadline) {
				t.Fatalf("want %d hits, got %d", n, hits())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor(1) // first automatic check
	if c.NextCheck().IsZero() {
		t.Fatal("next automatic check unknown while the loop runs")
	}
	if _, _, err := c.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := hits()
	_, at1 := c.Latest()
	waitFor(before + 2) // the loop keeps checking after the manual check
	if r, at2 := c.Latest(); r == nil || r.Tag != "v0.3.0" || !at2.After(at1) {
		t.Fatalf("shared cache not updated: %+v %v %v", r, at1, at2)
	}
	cancel()
	<-done
	if !c.NextCheck().IsZero() {
		t.Fatal("next check should clear when the loop stops")
	}
}

func TestAutoLoopSkipsRightAfterManual(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	c := &Checker{Current: "v0.2.2", URL: src.srv.URL + "/releases", FirstDelay: 50 * time.Millisecond, Interval: time.Hour, gap: time.Minute}
	if _, _, err := c.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	time.Sleep(150 * time.Millisecond)
	src.mu.Lock()
	h := src.hits
	src.mu.Unlock()
	if h != 1 {
		t.Fatalf("scheduled check duplicated a manual one: %d hits", h)
	}
	if n := c.NextCheck(); n.Before(time.Now().Add(50 * time.Minute)) {
		t.Fatalf("schedule should move on to the next interval, next=%v", n)
	}
	cancel()
	<-done
}

// A development build of a version is offered that release (the server that
// ran v0.3.20-dev was told it was up to date).
func TestCheckerOffersReleaseOverDevBuild(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.19", script("v0.3.19", true), false, false)
	src.publish("v0.3.20", script("v0.3.20", true), false, false)
	c := &Checker{Current: "v0.3.20-dev", URL: src.srv.URL + "/releases"}
	if err := c.CheckOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r, _ := c.Latest(); r == nil || r.Tag != "v0.3.20" {
		t.Fatalf("latest %+v", r)
	}
}

func TestWebBase(t *testing.T) {
	t.Setenv("VEILON_UPDATE_WEB", "")
	cases := map[string]string{
		DefaultAPI: "https://github.com/veilonhq/veilon",
		"https://api.github.com/repos/someone/fork/releases": "https://github.com/someone/fork",
		"https://mirror.example/releases":                    "",
		"https://api.github.com/users/x":                     "",
	}
	for in, want := range cases {
		if got := WebBase(in); got != want {
			t.Errorf("WebBase(%s)=%q want %q", in, got, want)
		}
	}
	t.Setenv("VEILON_UPDATE_WEB", "https://mirror.example/veilon/")
	if got := WebBase(DefaultAPI); got != "https://mirror.example/veilon" {
		t.Fatalf("override: %q", got)
	}
}

// When the API is rate limited, the newest tag comes from the latest
// release redirect and the files from /releases/download/<tag>/.
func TestFetchLatestFallsBackOnRateLimit(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.19", script("v0.3.19", true), false, false)
	src.publish("v0.3.20", script("v0.3.20", true), false, false)
	src.publish("v0.4.0-beta", script("v0.4.0-beta", true), false, true)
	src.limited = true
	t.Setenv("VEILON_UPDATE_WEB", src.srv.URL+"/web")
	r, err := FetchLatest(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.3.19")
	if err != nil {
		t.Fatal(err)
	}
	if r == nil || r.Tag != "v0.3.20" || !r.NotesUnavailable || r.Notes != "" {
		t.Fatalf("release %+v", r)
	}
	if want := src.srv.URL + "/web/releases/download/v0.3.20/checksums.txt"; r.Assets["checksums.txt"] != want {
		t.Fatalf("checksums url %q", r.Assets["checksums.txt"])
	}
	if src.webHits != 1 {
		t.Fatalf("web hits %d", src.webHits)
	}
	// Up to date: nothing newer, and no error.
	if r, err := FetchLatest(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.3.20"); err != nil || r != nil {
		t.Fatalf("up to date: %+v %v", r, err)
	}
	// A dev build of the latest release is still offered it.
	if r, err := FetchLatest(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.3.20-dev"); err != nil || r == nil || r.Tag != "v0.3.20" {
		t.Fatalf("dev build: %+v %v", r, err)
	}
	// The release for one tag (node updates) also falls back.
	tr, err := FetchTag(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.3.19")
	if err != nil || tr == nil || tr.Assets["veilon-linux-amd64"] != src.srv.URL+"/web/releases/download/v0.3.19/veilon-linux-amd64" {
		t.Fatalf("tag fallback %+v %v", tr, err)
	}
}

// GitHub's secondary limit is a 403 without X-RateLimit-Remaining: 0.
func TestSecondaryRateLimitFallsBack(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			http.Error(w, `{"message":"You have exceeded a secondary rate limit."}`, http.StatusForbidden)
			return
		}
		http.Redirect(w, r, "/o/r/releases/tag/v1.2.3", http.StatusFound)
	}))
	defer web.Close()
	t.Setenv("VEILON_UPDATE_WEB", web.URL)
	r, err := FetchLatest(context.Background(), web.Client(), web.URL+"/api", "v1.2.2")
	if err != nil || r == nil || r.Tag != "v1.2.3" {
		t.Fatalf("%+v %v", r, err)
	}
	// Any other 403 is not a rate limit and gets no fallback.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer plain.Close()
	if _, err := FetchLatest(context.Background(), plain.Client(), plain.URL, "v1.2.2"); err == nil || errors.Is(err, ErrRateLimited) {
		t.Fatalf("plain 403: %v", err)
	}
}

// With no web base (a custom VEILON_UPDATE_API that is not GitHub) or a
// failing fallback, the rate limit error stays.
func TestRateLimitWithoutFallback(t *testing.T) {
	src := newSource(t)
	src.limited = true
	t.Setenv("VEILON_UPDATE_WEB", "")
	if _, err := FetchLatest(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.2.2"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("no web base: %v", err)
	}
	t.Setenv("VEILON_UPDATE_WEB", src.srv.URL+"/web") // no releases: latest is 404
	if _, err := FetchLatest(context.Background(), src.srv.Client(), src.srv.URL+"/releases", "v0.2.2"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("failed fallback: %v", err)
	}
}

// The updater installs a release found through the fallback (checksum
// from /releases/download/<tag>/checksums.txt).
func TestUpdateThroughRateLimitFallback(t *testing.T) {
	u, src, panel := setup(t)
	src.publish("v0.3.0", script("v0.3.0", true), false, false)
	src.limited = true
	t.Setenv("VEILON_UPDATE_WEB", src.srv.URL+"/web")
	if err := u.Run(context.Background(), Request{Tag: "v0.3.0", HealthURL: panel.srv.URL + "/health"}); err != nil {
		t.Fatal(err)
	}
	if v := installed(t, u.BinPath); v != "v0.3.0" {
		t.Fatalf("installed %s", v)
	}
	if src.webHits == 0 {
		t.Fatal("fallback not used")
	}
}

// The last good answer survives a restart and a failing check.
func TestCheckerCacheKeepsKnownRelease(t *testing.T) {
	src := newSource(t)
	src.publish("v0.3.20", script("v0.3.20", true), false, false)
	cache := filepath.Join(t.TempDir(), "update", "latest.json")
	c := &Checker{Current: "v0.3.19", URL: src.srv.URL + "/releases", CacheFile: cache}
	if err := c.CheckOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// "Restart": a new checker whose first check fails.
	src.fail = true
	c2 := &Checker{Current: "v0.3.19", URL: src.srv.URL + "/releases", CacheFile: cache}
	if err := c2.CheckOnce(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	r, at := c2.Latest()
	if r == nil || r.Tag != "v0.3.20" || at.IsZero() {
		t.Fatalf("cached answer lost: %+v %v", r, at)
	}
	// After updating to it, the cache made for the old version is ignored.
	c3 := &Checker{Current: "v0.3.20", URL: src.srv.URL + "/releases", CacheFile: cache}
	if r, at := c3.Latest(); r != nil || !at.IsZero() {
		t.Fatalf("stale cache used: %+v %v", r, at)
	}
	// A successful "up to date" answer is cached too.
	src.fail = false
	if err := c3.CheckOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	c4 := &Checker{Current: "v0.3.20", URL: src.srv.URL + "/releases", CacheFile: cache}
	if r, at := c4.Latest(); r != nil || at.IsZero() {
		t.Fatalf("up-to-date answer: %+v %v", r, at)
	}
}
