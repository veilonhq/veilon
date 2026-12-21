// Package selfupdate keeps the panel up to date: a background checker
// looks for newer stable releases, and a privileged updater (run by a
// separate systemd unit, or detached in development) downloads the release,
// verifies its checksum, backs up the binary and the database, swaps the
// binary atomically, restarts the service and rolls back when the new
// version does not come up healthy.
package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultAPI lists the panel's releases.
const DefaultAPI = "https://api.github.com/repos/veilonhq/veilon/releases?per_page=20"

// APIURL is the release list the checker and the updater read (overridable
// with VEILON_UPDATE_API, for tests against a local release source).
func APIURL() string {
	if u := os.Getenv("VEILON_UPDATE_API"); u != "" {
		return u
	}
	return DefaultAPI
}

// Release is a published stable release newer than the running version.
type Release struct {
	Tag         string    `json:"tag"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
	// Assets maps asset names to download URLs.
	Assets map[string]string `json:"assets,omitempty"`
	// NotesUnavailable is set when the release was found through the web
	// fallback (the API was rate limited): there are no notes then.
	NotesUnavailable bool `json:"notes_unavailable,omitempty"`
}

// WebBase is the release web page base ("https://github.com/<owner>/<repo>")
// used when the API is rate limited: /releases/latest redirects to the newest
// stable tag and /releases/download/<tag>/<asset> serves the files, neither
// counting against the API quota. VEILON_UPDATE_WEB overrides it; otherwise
// it is derived from an api.github.com release list URL (so it follows
// VEILON_UPDATE_API). Any other release source has no fallback ("").
func WebBase(apiURL string) string {
	if w := os.Getenv("VEILON_UPDATE_WEB"); w != "" {
		return strings.TrimRight(w, "/")
	}
	u, err := url.Parse(apiURL)
	if err != nil || !strings.EqualFold(u.Host, "api.github.com") {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "repos" || parts[1] == "" || parts[2] == "" {
		return ""
	}
	return "https://github.com/" + parts[1] + "/" + parts[2]
}

// releaseAssets are the files every release carries.
var releaseAssets = []string{"veilon-linux-amd64", "veilon-linux-arm64", "checksums.txt"}

// webRelease describes tag from the web base without the API (no notes).
func webRelease(web, tag string) *Release {
	r := &Release{Tag: tag, Name: tag, URL: web + "/releases/tag/" + url.PathEscape(tag), Assets: map[string]string{}, NotesUnavailable: true}
	for _, a := range releaseAssets {
		r.Assets[a] = web + "/releases/download/" + url.PathEscape(tag) + "/" + a
	}
	return r
}

// LatestTagFromWeb reads the newest stable tag from the Location of the
// web base's /releases/latest redirect (no API quota used).
func LatestTagFromWeb(ctx context.Context, client *http.Client, web string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, web+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "veilon-update")
	cl := &http.Client{Timeout: 30 * time.Second}
	if client != nil {
		c := *client
		cl = &c
	}
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cl.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/tag/")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || i < 0 {
		return "", fmt.Errorf("no latest release at %s (%s)", web, resp.Status)
	}
	tag, err := url.PathUnescape(strings.Trim(loc[i+len("/tag/"):], "/"))
	if err != nil || tag == "" {
		return "", fmt.Errorf("bad latest release redirect %q", loc)
	}
	return tag, nil
}

// rateLimited reports whether resp is GitHub's primary or secondary rate
// limit (429, or 403 with no quota left, a Retry-After or a rate limit
// message).
func rateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
		return true
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.Contains(strings.ToLower(string(b)), "rate limit")
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

var semverRx = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// anyVersionRx also takes a pre-release or build suffix ("v1.2.3-dev",
// "v1.2.3-rc1+abc").
var anyVersionRx = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// parseAny parses a stable or pre-release version; pre is the suffix after
// "-" ("" for a stable version).
func parseAny(v string) (out [3]int, pre string, ok bool) {
	m := anyVersionRx.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return out, "", false
	}
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, m[4], true
}

// ParseVersion parses a stable "vX.Y.Z" tag; pre-releases and other strings
// ("dev", "v1.2.3-rc1", a commit) are not stable versions.
func ParseVersion(v string) ([3]int, bool) {
	m := semverRx.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, true
}

// Newer reports whether a is a newer version than b. a must be a stable
// release; b may also be a pre-release or development build of the form
// vX.Y.Z-suffix, which counts as older than vX.Y.Z (so a "v0.3.20-dev"
// build is offered v0.3.20). Anything else ("dev", a commit) is never
// older than a release.
func Newer(a, b string) bool {
	va, ok1 := ParseVersion(a)
	vb, preB, ok2 := parseAny(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return preB != ""
}

// MaxNotes caps the changelog shown in the panel.
const MaxNotes = 4000

// FetchLatest returns the newest stable release newer than current, or nil.
// When the API answers with its rate limit, the newest tag is taken from
// the web base's /releases/latest redirect instead (see WebBase); that
// answer has no notes.
func FetchLatest(ctx context.Context, client *http.Client, url, current string) (*Release, error) {
	rel, err := fetchLatestAPI(ctx, client, url, current)
	if err == nil || !errors.Is(err, ErrRateLimited) {
		return rel, err
	}
	web := WebBase(url)
	if web == "" {
		return nil, err
	}
	tag, werr := LatestTagFromWeb(ctx, client, web)
	if werr != nil {
		return nil, fmt.Errorf("%w; web fallback: %v", err, werr)
	}
	if _, ok := ParseVersion(tag); !ok || !Newer(tag, current) {
		return nil, nil
	}
	slog.Info("release API rate limited; used the latest release redirect", "tag", tag)
	return webRelease(web, tag), nil
}

func fetchLatestAPI(ctx context.Context, client *http.Client, url, current string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "veilon/"+current)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if rateLimited(resp) {
			return nil, fmt.Errorf("%w (%s)", ErrRateLimited, resp.Status)
		}
		return nil, fmt.Errorf("release list: %s", resp.Status)
	}
	var list []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	var cands []ghRelease
	for _, r := range list {
		if r.Draft || r.Prerelease {
			continue
		}
		if _, ok := ParseVersion(r.TagName); !ok {
			continue
		}
		if Newer(r.TagName, current) {
			cands = append(cands, r)
		}
	}
	if len(cands) == 0 {
		return nil, nil
	}
	sort.Slice(cands, func(i, j int) bool { return Newer(cands[i].TagName, cands[j].TagName) })
	r := cands[0]
	notes := strings.TrimSpace(r.Body)
	if len(notes) > MaxNotes {
		notes = notes[:MaxNotes] + "…"
	}
	out := &Release{Tag: r.TagName, Name: r.Name, Notes: notes, URL: r.HTMLURL, PublishedAt: r.PublishedAt, Assets: map[string]string{}}
	for _, a := range r.Assets {
		out.Assets[a.Name] = a.URL
	}
	return out, nil
}

// ErrRateLimited means the release source refused the request because of
// its rate limit (GitHub allows 60 unauthenticated requests per hour).
var ErrRateLimited = errors.New("the release source rate limit was reached")

// ManualGap is the shortest time between two release-source requests
// started by an admin; a check inside it answers from the last result.
const ManualGap = 30 * time.Second

// Checker polls the release list in the background. It never fails loudly:
// an unreachable release source keeps the last answer and is retried later.
type Checker struct {
	Current  string
	URL      string
	Client   *http.Client
	Interval time.Duration
	// FirstDelay is the wait before the first check after start.
	FirstDelay time.Duration
	// CacheFile, when set, keeps the last successful answer across
	// restarts, so a release source that is down or rate limited after a
	// restart does not hide a newer release that was already found.
	CacheFile string
	cacheOnce sync.Once

	mu        sync.Mutex
	latest    *Release
	checkedAt time.Time
	failures  int

	// manual serializes admin-started checks; lastTry/lastErr remember the
	// last one for the rate limit.
	manual  sync.Mutex
	lastTry time.Time
	lastErr error
	now     func() time.Time
	// gap overrides ManualGap (tests).
	gap time.Duration

	// fetch serializes requests: a manual check and the automatic loop
	// never query the release source at the same time.
	fetch sync.Mutex
	// nextAt is when the automatic loop checks next (zero when off).
	nextAt time.Time
}

func (c *Checker) manualGap() time.Duration {
	if c.gap > 0 {
		return c.gap
	}
	return ManualGap
}

// NextCheck returns when the automatic loop checks next (zero when the
// loop is off, e.g. in a development build).
func (c *Checker) NextCheck() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nextAt
}

// recentManual reports whether an admin-started check ran within the gap
// (the automatic loop then skips its own request: no double checks).
func (c *Checker) recentManual(now time.Time) bool {
	if !c.manual.TryLock() {
		return true // a manual check is running right now
	}
	defer c.manual.Unlock()
	return !c.lastTry.IsZero() && now.Sub(c.lastTry) < c.manualGap()
}

func (c *Checker) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// CheckNow is an admin-started check: it queries the release source right
// away unless another manual check ran less than ManualGap ago, in which
// case it returns that check's outcome (cached=true) without a request.
// Concurrent calls wait for the one in flight and share its result.
func (c *Checker) CheckNow(ctx context.Context) (cached bool, retryAfter time.Duration, err error) {
	c.manual.Lock()
	defer c.manual.Unlock()
	now := c.clock()
	if !c.lastTry.IsZero() {
		if since := now.Sub(c.lastTry); since >= 0 && since < c.manualGap() {
			return true, c.manualGap() - since, c.lastErr
		}
	}
	err = c.CheckOnce(ctx)
	c.lastTry, c.lastErr = c.clock(), err
	return false, 0, err
}

// Latest returns the newest stable release newer than the running version
// (nil when up to date or not known yet).
func (c *Checker) Latest() (*Release, time.Time) {
	c.loadCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest, c.checkedAt
}

// CheckOnce queries the release source once. The automatic loop and
// manual checks both go through it and share the cached answer.
func (c *Checker) CheckOnce(ctx context.Context) error {
	c.fetch.Lock()
	defer c.fetch.Unlock()
	cl := c.Client
	if cl == nil {
		cl = &http.Client{Timeout: 30 * time.Second}
	}
	url := c.URL
	if url == "" {
		url = APIURL()
	}
	c.loadCache()
	r, err := FetchLatest(ctx, cl, url, c.Current)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.failures++
		if c.failures == 1 {
			slog.Info("update check failed; will retry later", "err", err)
		}
		return err
	}
	if c.failures > 0 {
		slog.Info("update check works again")
	}
	c.failures = 0
	c.latest, c.checkedAt = r, time.Now().UTC()
	c.saveCache()
	if r != nil {
		slog.Info("a newer Veilon release is available", "current", c.Current, "latest", r.Tag)
	}
	return nil
}

type checkCache struct {
	Current   string    `json:"current"`
	CheckedAt time.Time `json:"checked_at"`
	Latest    *Release  `json:"latest"`
}

// loadCache restores the last successful answer once (only when it was
// made for this same running version and still names a newer release).
func (c *Checker) loadCache() {
	if c.CacheFile == "" {
		return
	}
	c.cacheOnce.Do(func() {
		b, err := os.ReadFile(c.CacheFile)
		if err != nil {
			return
		}
		var cc checkCache
		if json.Unmarshal(b, &cc) != nil || cc.Current != c.Current || cc.CheckedAt.IsZero() {
			return
		}
		if cc.Latest != nil && !Newer(cc.Latest.Tag, c.Current) {
			return
		}
		c.mu.Lock()
		if c.checkedAt.IsZero() {
			c.latest, c.checkedAt = cc.Latest, cc.CheckedAt
		}
		c.mu.Unlock()
	})
}

// saveCache writes the current answer; c.mu is held.
func (c *Checker) saveCache() {
	if c.CacheFile == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.CacheFile), 0o755); err != nil {
		return
	}
	if err := writeJSONAtomic(c.CacheFile, checkCache{Current: c.Current, CheckedAt: c.checkedAt, Latest: c.latest}, 0o644); err != nil {
		slog.Debug("update check cache not saved", "err", err)
	}
}

// Run checks after FirstDelay and then every Interval (default 6h). After
// failures it backs off (30 min, doubling, capped at the interval). Manual
// checks (CheckNow) do not move this schedule; when one ran moments before
// a scheduled check, the scheduled check reuses its answer instead of
// querying the release source again.
func (c *Checker) Run(ctx context.Context) {
	if _, ok := ParseVersion(c.Current); !ok {
		slog.Info("update checks off: not a release build", "version", c.Current)
		return
	}
	every := c.Interval
	if every <= 0 {
		every = 6 * time.Hour
	}
	defer c.setNext(time.Time{})
	wait := c.FirstDelay
	for {
		c.setNext(c.clock().Add(wait))
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = every
		if c.recentManual(c.clock()) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		err := c.CheckOnce(cctx)
		cancel()
		if err != nil {
			c.mu.Lock()
			n := c.failures
			c.mu.Unlock()
			wait = 30 * time.Minute << min(n-1, 4)
			if wait > every {
				wait = every
			}
		}
	}
}

func (c *Checker) setNext(t time.Time) {
	c.mu.Lock()
	c.nextAt = t
	c.mu.Unlock()
}

// --- request / status files shared by the panel and the updater ---------

// Phases of an update, in order.
const (
	PhaseQueued     = "queued"
	PhaseDownload   = "download"
	PhaseVerify     = "verify"
	PhaseBackup     = "backup"
	PhaseInstall    = "install"
	PhaseRestart    = "restart"
	PhaseHealth     = "health"
	PhaseDone       = "done"
	PhaseRolledBack = "rolled_back"
	PhaseFailed     = "failed"
)

// Request is written by the panel and read by the updater.
type Request struct {
	Tag         string    `json:"tag"`
	From        string    `json:"from"`
	HealthURL   string    `json:"health_url"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
}

// Status is written by the updater and read by the panel (also after the
// restart, so the UI can show the outcome).
type Status struct {
	Tag        string     `json:"tag"`
	From       string     `json:"from"`
	Phase      string     `json:"phase"`
	Running    bool       `json:"running"`
	Message    string     `json:"message,omitempty"`
	Error      string     `json:"error,omitempty"`
	BackupDir  string     `json:"backup_dir,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Dir is where the request and status files live (inside the data dir, so
// the unprivileged panel can write the request).
func Dir(dataDir string) string { return filepath.Join(dataDir, "update") }

// RequestPath and StatusPath are the two files of an update.
func RequestPath(dataDir string) string { return filepath.Join(Dir(dataDir), "request.json") }
func StatusPath(dataDir string) string  { return filepath.Join(Dir(dataDir), "status.json") }

func writeJSONAtomic(path string, v any, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadStatus returns the last update status (nil when none ran).
func ReadStatus(dataDir string) *Status {
	b, err := os.ReadFile(StatusPath(dataDir))
	if err != nil {
		return nil
	}
	var s Status
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	return &s
}

// ErrBusy means an update is already running.
var ErrBusy = errors.New("an update is already running")

// staleAfter: a "running" status older than this is a crashed updater.
const staleAfter = 15 * time.Minute

// Active reports whether st is an update still in progress.
func Active(st *Status, now time.Time) bool {
	return st != nil && st.Running && now.Sub(st.UpdatedAt) < staleAfter
}

// FetchTag returns the published stable release with exactly this tag from
// the release list at url (nil when the list has no such release). Nodes
// are updated to the main server's own version with it. When the API is
// rate limited, the files are taken from the web base's
// /releases/download/<tag>/ (the checksum download then proves the release
// exists).
func FetchTag(ctx context.Context, client *http.Client, url, tag string) (*Release, error) {
	rel, err := fetchTagAPI(ctx, client, url, tag)
	if err == nil || !errors.Is(err, ErrRateLimited) {
		return rel, err
	}
	web := WebBase(url)
	if web == "" {
		return nil, err
	}
	if _, ok := ParseVersion(tag); !ok {
		return nil, nil
	}
	slog.Info("release API rate limited; using the release download URLs", "tag", tag)
	return webRelease(web, tag), nil
}

func fetchTagAPI(ctx context.Context, client *http.Client, url, tag string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "veilon/"+tag)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if rateLimited(resp) {
			return nil, fmt.Errorf("%w (%s)", ErrRateLimited, resp.Status)
		}
		return nil, fmt.Errorf("release list: %s", resp.Status)
	}
	var list []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	for _, r := range list {
		if r.Draft || r.Prerelease || r.TagName != tag {
			continue
		}
		out := &Release{Tag: r.TagName, Name: r.Name, URL: r.HTMLURL, PublishedAt: r.PublishedAt, Assets: map[string]string{}}
		for _, a := range r.Assets {
			out.Assets[a.Name] = a.URL
		}
		return out, nil
	}
	return nil, nil
}

// Download fetches url into w (at most 512 MiB), for the node updater.
func Download(ctx context.Context, cl *http.Client, url string, w io.Writer) error {
	return get(ctx, cl, url, w)
}
