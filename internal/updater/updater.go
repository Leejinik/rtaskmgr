// Package updater handles self-update for the Windows build.
//
// Flow ("the new exe replaces the old exe"):
//  1. Check() asks GitHub for the latest release, compares the tag with the
//     build-time Version, and returns an UpdateInfo (with the asset's size and
//     SHA-256 when the API provides them).
//  2. Stage() downloads the new exe to %TEMP%\<repo>-update\<pid>\ and verifies size
//     and SHA-256. Nothing next to the installed exe is touched.
//  3. Launch() starts the STAGED exe in install mode
//     (--install-update <target> --wait-pid <pid> --expect <tag> --ready-file <f>)
//     and waits until it confirms it is alive. The caller then quits.
//  4. In the staged exe, RunInstallerIfRequested() (first line of main) waits
//     for the old process to exit, checks that its own Version equals the
//     expected tag, copies itself onto the target path (atomic rename) and
//     starts the target. On any failure it restarts the OLD exe with
//     --skip-update so the user is never left without an app.
//
// Why this shape: the running exe never renames or rewrites its own image
// (the 2026-07 rename-aside approach got the exe quarantined), and there is no
// cmd.exe / batch helper (the 2026-06/07 console storms). The install code that
// runs is always the NEW build's, so a fix to the installer takes effect on the
// very update that ships it.
//
// This file is byte-identical across every app that embeds the updater. All
// per-app differences are injected via Config at construction time.
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	pendingNotesFile = "pending-release-notes.json"
	attemptFile      = "update-attempt.json"
	logFile          = "update.log"

	// maxAutoTries caps how many times the silent startup path will try the
	// SAME target version. A release that can never install (wrong version
	// baked in, AV blocks the copy, ...) stops after this many app starts.
	maxAutoTries = 3

	readyTimeout = 15 * time.Second // old app waits this long for the staged exe to say "alive"

	downloadCap = 30 * time.Minute // hard ceiling for one download, however slow
)

// stallTimeout aborts a download that receives no bytes for this long (no
// headers, or a body that stops mid-way). A slow but moving download keeps
// going; a dead one frees the "installing" state quickly. var for tests.
var stallTimeout = 30 * time.Second

// testBase, when set at link time (-ldflags "-X <module>/internal/updater.testBase=http://127.0.0.1:18765"),
// replaces both https://api.github.com and https://github.com. Release builds
// never set it, so a shipped binary cannot be pointed elsewhere.
var testBase = ""

// testStepDelay, when set at link time (e.g. -X ...updater.testStepDelay=3s),
// pauses at each update step and writes "test-step: <name>" to update.log, so a
// test can kill a process at a known point. Release builds never set it.
var testStepDelay = ""

func testPause(logf func(string, ...any), step string) {
	if testStepDelay == "" {
		return
	}
	d, err := time.ParseDuration(testStepDelay)
	if err != nil || d <= 0 {
		return
	}
	logf("test-step: %s (pausing %s)", step, d)
	time.Sleep(d)
}

func apiBase() string {
	if testBase != "" {
		return testBase
	}
	return "https://api.github.com"
}

func webBase() string {
	if testBase != "" {
		return testBase
	}
	return "https://github.com"
}

// UpdateInfo is the result of a Check(). Available=false means "no update";
// the other fields may still be populated (e.g. CurrentVersion for display).
type UpdateInfo struct {
	Available      bool   `json:"available"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	ReleaseNotes   string `json:"releaseNotes"`
	DownloadURL    string `json:"downloadUrl"`
	PublishedAt    string `json:"publishedAt"`
	Size           int64  `json:"size"`   // asset size from the API; 0 = unknown
	SHA256         string `json:"sha256"` // lowercase hex from the API digest; "" = unknown
}

// PendingNotes is the on-disk record of "show these release notes the next
// time the user runs version X".
type PendingNotes struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
}

// AttemptRecord is the on-disk loop guard for the silent startup path.
type AttemptRecord struct {
	TargetVersion string    `json:"targetVersion"`
	FromVersion   string    `json:"fromVersion"`
	AttemptedAt   time.Time `json:"attemptedAt"`
	Count         int       `json:"count"`
}

// AutoUpdateResult is returned by the startup path (App.AutoUpdate).
type AutoUpdateResult struct {
	Applying bool       `json:"applying"` // installer launched; app will quit shortly
	Blocked  bool       `json:"blocked"`  // available but not auto-applied → manual badge
	Reason   string     `json:"reason"`   // why it was blocked (for the badge tooltip / log)
	Info     UpdateInfo `json:"info"`
}

// Config carries every per-app difference.
type Config struct {
	Owner, Repo, AssetName, CurrentVersion, ConfigDir string
	// StageName, when set, names the %TEMP% staging folder (<StageName>) and
	// the downloaded exe (<StageName>.exe) instead of <Repo>-update and the
	// asset name. Use it when the app's own exe name, started from %TEMP%,
	// draws antivirus behaviour detection (rtaskmgr.exe looks like taskmgr.exe:
	// Bitdefender ATC quarantined the whole update on 2026-12-21).
	StageName string
}

type Updater struct {
	owner          string
	repo           string
	assetName      string
	stageName      string
	currentVersion string
	configDir      string
	httpClient     *http.Client
}

// New builds an Updater from an app-specific Config.
func New(c Config) *Updater {
	return &Updater{
		owner:          c.Owner,
		repo:           c.Repo,
		assetName:      c.AssetName,
		stageName:      c.StageName,
		currentVersion: c.CurrentVersion,
		configDir:      c.ConfigDir,
		httpClient:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (u *Updater) CurrentVersion() string { return u.currentVersion }

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt string    `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}
type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"` // "sha256:<hex>"
}

// Check asks GitHub for the latest release and decides whether an update is
// available. Dev builds (Version == "" or "dev") never advertise updates.
//
// It tries the REST API first (release notes, exact asset URL, size, digest);
// that endpoint is rate-limited to 60 req/hour per IP when unauthenticated, so
// on any API failure it falls back to the github.com /releases/latest redirect.
func (u *Updater) Check(ctx context.Context) (UpdateInfo, error) {
	info := UpdateInfo{CurrentVersion: u.currentVersion}
	if u.currentVersion == "" || u.currentVersion == "dev" {
		return info, nil
	}

	rel, apiErr := u.fetchLatestViaAPI(ctx)
	if apiErr == nil && rel.TagName != "" && !rel.Draft {
		info.LatestVersion = rel.TagName
		info.ReleaseNotes = rel.Body
		info.PublishedAt = rel.PublishedAt
		for _, a := range rel.Assets {
			if a.Name == u.assetName {
				info.DownloadURL = a.BrowserDownloadURL
				info.Size = a.Size
				if h, ok := strings.CutPrefix(strings.ToLower(a.Digest), "sha256:"); ok {
					info.SHA256 = h
				}
				break
			}
		}
		info.Available = compareSemver(rel.TagName, u.currentVersion) > 0 && info.DownloadURL != ""
		return info, nil
	}
	if apiErr == nil && rel.TagName == "" {
		return info, nil
	}

	tag, err := u.fetchLatestTagViaRedirect(ctx)
	if err != nil {
		if apiErr != nil {
			return info, apiErr
		}
		return info, err
	}
	if tag == "" {
		return info, nil
	}
	info.LatestVersion = tag
	info.DownloadURL = fmt.Sprintf("%s/%s/%s/releases/download/%s/%s", webBase(), u.owner, u.repo, tag, u.assetName)
	info.Available = compareSemver(tag, u.currentVersion) > 0
	return info, nil
}

func (u *Updater) fetchLatestViaAPI(ctx context.Context) (ghRelease, error) {
	var rel ghRelease
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", apiBase(), u.owner, u.repo)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := githubToken(); tok != "" && testBase == "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := u.httpClient.Do(req)
	if err != nil {
		return rel, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return rel, nil
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return rel, fmt.Errorf("github api %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return rel, err
	}
	return rel, nil
}

func (u *Updater) fetchLatestTagViaRedirect(ctx context.Context) (string, error) {
	url := fmt.Sprintf("%s/%s/%s/releases/latest", webBase(), u.owner, u.repo)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	cli := &http.Client{
		Timeout: u.httpClient.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound {
			return "", nil
		}
		return "", fmt.Errorf("github redirect: unexpected status %d", resp.StatusCode)
	}
	idx := strings.LastIndex(loc, "/tag/")
	if idx == -1 {
		return "", nil
	}
	return loc[idx+len("/tag/"):], nil
}

func githubToken() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// compareSemver returns 1 if a > b, -1 if a < b, 0 if equal. Strips a leading
// 'v' and compares dot-separated parts numerically; a part like "0_31" (the
// kafka-client v1.0.0_<commits> scheme) is split on '_' and compared
// numerically too, so _100 > _99.
func compareSemver(a, b string) int {
	split := func(s string) []string {
		s = strings.TrimPrefix(s, "v")
		return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '_' })
	}
	pa, pb := split(a), split(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var xa, xb string
		if i < len(pa) {
			xa = pa[i]
		}
		if i < len(pb) {
			xb = pb[i]
		}
		na, ea := strconv.Atoi(xa)
		nb, eb := strconv.Atoi(xb)
		if xa == "" {
			na, ea = 0, nil
		}
		if xb == "" {
			nb, eb = 0, nil
		}
		if ea == nil && eb == nil {
			if na != nb {
				if na > nb {
					return 1
				}
				return -1
			}
			continue
		}
		if xa != xb {
			if xa > xb {
				return 1
			}
			return -1
		}
	}
	return 0
}

// StageDir is where the new exe is downloaded: %TEMP%\<repo>-update, or
// %TEMP%\<StageName> when Config.StageName is set.
func (u *Updater) StageDir() string {
	if u.stageName != "" {
		return filepath.Join(os.TempDir(), u.stageName)
	}
	return filepath.Join(os.TempDir(), u.repo+"-update")
}

// stagedFileName is the downloaded exe's name inside StageDir.
func (u *Updater) stagedFileName() string {
	if u.stageName != "" {
		return u.stageName + filepath.Ext(u.assetName)
	}
	return filepath.Base(u.assetName)
}

// Stage downloads the release asset into StageDir and verifies it. It returns
// the path of the verified exe. Nothing next to the installed exe is touched.
func (u *Updater) Stage(ctx context.Context, info UpdateInfo) (string, error) {
	if !info.Available || info.DownloadURL == "" {
		return "", errors.New("no update available")
	}
	// One sub-folder per process: two instances updating at once must not
	// write the same file.
	dir := filepath.Join(u.StageDir(), strconv.Itoa(os.Getpid()))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, u.stagedFileName())
	if err := u.download(ctx, info.DownloadURL, dst, info.Size, info.SHA256); err != nil {
		return "", err
	}
	testPause(u.Logf, "staged")
	return dst, nil
}

// download writes url to dst via dst.part, verifying length and SHA-256.
func (u *Updater) download(ctx context.Context, url, dst string, wantSize int64, wantSHA string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Watchdog: cancel when no progress for stallTimeout. Armed before the
	// request so a server that never sends headers is caught too.
	var stalled atomic.Bool
	watchdog := time.AfterFunc(stallTimeout, func() { stalled.Store(true); cancel() })
	defer watchdog.Stop()
	stallErr := func(err error) error {
		if stalled.Load() {
			return fmt.Errorf("download stalled: no data for %s", stallTimeout)
		}
		return err
	}

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	cli := &http.Client{Timeout: downloadCap}
	resp, err := cli.Do(req)
	if err != nil {
		return stallErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download status %d", resp.StatusCode)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	body := &progressReader{r: resp.Body, onData: func() { watchdog.Reset(stallTimeout) }}
	n, err := io.Copy(io.MultiWriter(f, h), body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return stallErr(err)
	}
	fail := func(format string, a ...any) error {
		_ = os.Remove(tmp)
		return fmt.Errorf(format, a...)
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		return fail("download truncated: got %d of %d bytes", n, resp.ContentLength)
	}
	if wantSize > 0 && n != wantSize {
		return fail("size mismatch: got %d, release says %d", n, wantSize)
	}
	if n < 1<<20 {
		return fail("download too small (%d bytes) to be the app", n)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if wantSHA != "" && got != wantSHA {
		return fail("sha256 mismatch: got %s, release says %s", got, wantSHA)
	}
	if !looksLikeExe(tmp) {
		return fail("downloaded file is not an executable")
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// progressReader calls onData whenever bytes arrive (feeds the stall watchdog).
type progressReader struct {
	r      io.Reader
	onData func()
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.onData()
	}
	return n, err
}

// looksLikeExe checks the platform magic (MZ on Windows, ELF elsewhere).
func looksLikeExe(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4)
	if _, err := io.ReadFull(f, b); err != nil {
		return false
	}
	return (b[0] == 'M' && b[1] == 'Z') || (b[0] == 0x7f && b[1] == 'E' && b[2] == 'L' && b[3] == 'F')
}

func (u *Updater) pendingPath() string { return filepath.Join(u.configDir, pendingNotesFile) }

func (u *Updater) SavePendingNotes(p PendingNotes) error {
	if u.configDir == "" {
		return errors.New("no config dir")
	}
	if err := os.MkdirAll(u.configDir, 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(u.pendingPath(), b, 0644)
}

// LoadPendingNotes returns (notes, true, nil) iff a notes file exists for the
// CURRENT binary version.
func (u *Updater) LoadPendingNotes() (PendingNotes, bool, error) {
	b, err := os.ReadFile(u.pendingPath())
	if errors.Is(err, os.ErrNotExist) {
		return PendingNotes{}, false, nil
	}
	if err != nil {
		return PendingNotes{}, false, err
	}
	var p PendingNotes
	if err := json.Unmarshal(b, &p); err != nil {
		return PendingNotes{}, false, err
	}
	if p.Version != u.currentVersion {
		return PendingNotes{}, false, nil
	}
	return p, true, nil
}

func (u *Updater) ClearPendingNotes() error {
	err := os.Remove(u.pendingPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// --- Loop guard for the silent startup path -----------------------------

func (u *Updater) attemptPath() string { return filepath.Join(u.configDir, attemptFile) }

func (u *Updater) loadAttempt() AttemptRecord {
	var r AttemptRecord
	b, err := os.ReadFile(u.attemptPath())
	if err != nil {
		return AttemptRecord{}
	}
	if json.Unmarshal(b, &r) != nil {
		return AttemptRecord{}
	}
	return r
}

func (u *Updater) saveAttempt(r AttemptRecord) {
	if u.configDir == "" {
		return
	}
	_ = os.MkdirAll(u.configDir, 0755)
	if b, err := json.MarshalIndent(r, "", "  "); err == nil {
		_ = os.WriteFile(u.attemptPath(), b, 0644)
	}
}

// ShouldAutoApply gates the SILENT startup path. It records the attempt when
// it green-lights, so a crash mid-install still counts toward the cap.
func (u *Updater) ShouldAutoApply(info UpdateInfo) bool {
	if !info.Available {
		return false
	}
	if u.currentVersion == "" || u.currentVersion == "dev" {
		return false
	}
	r := u.loadAttempt()
	if r.TargetVersion != "" && compareSemver(u.currentVersion, r.TargetVersion) >= 0 {
		r = AttemptRecord{}
	}
	sameTarget := r.TargetVersion == info.LatestVersion
	if sameTarget && r.Count >= maxAutoTries {
		return false
	}
	next := AttemptRecord{TargetVersion: info.LatestVersion, FromVersion: u.currentVersion, AttemptedAt: time.Now().UTC(), Count: 1}
	if sameTarget {
		next.Count = r.Count + 1
	}
	u.saveAttempt(next)
	return true
}

// CleanupLeftovers removes stray files a previous update may have left: the
// half-copied <exe>.new and old-scheme leftovers next to the binary, and the
// staging folder in %TEMP%. The staged exe may still be exiting when the new
// app starts, so the folder removal is retried for a few seconds in the
// background.
func (u *Updater) CleanupLeftovers(exePath string) {
	for _, suf := range []string{".old", ".new", ".new.part", "~"} {
		_ = os.Remove(exePath + suf)
	}
	dir := u.StageDir()
	if _, err := os.Stat(dir); err != nil {
		return
	}
	go func() {
		for i := 0; i < 10; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(time.Second)
		}
	}()
}

// Logf appends one line to <configDir>/update.log (kept under ~256 KB).
func (u *Updater) Logf(format string, a ...any) { appendLog(u.configDir, format, a...) }

func appendLog(configDir, format string, a ...any) {
	if configDir == "" {
		return
	}
	_ = os.MkdirAll(configDir, 0755)
	p := filepath.Join(configDir, logFile)
	if st, err := os.Stat(p); err == nil && st.Size() > 256<<10 {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s [pid %d] %s\n", time.Now().Format("2006-01-02 15:04:05"), os.Getpid(), fmt.Sprintf(format, a...))
}
