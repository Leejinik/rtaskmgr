package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShouldAutoApplyCaps(t *testing.T) {
	dir := t.TempDir()
	mk := func() *Updater { return New(Config{CurrentVersion: "v1.0.0", ConfigDir: dir}) }
	info := UpdateInfo{Available: true, CurrentVersion: "v1.0.0", LatestVersion: "v1.0.1", DownloadURL: "http://x/y.exe"}
	for i := 1; i <= maxAutoTries; i++ {
		if !mk().ShouldAutoApply(info) {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if mk().ShouldAutoApply(info) {
		t.Fatalf("attempt %d must be blocked by the cap", maxAutoTries+1)
	}
	// A newer target resets the count.
	info.LatestVersion = "v1.0.2"
	if !mk().ShouldAutoApply(info) {
		t.Fatal("a different target version must be allowed again")
	}
}

func TestShouldAutoApplyDevNever(t *testing.T) {
	u := New(Config{CurrentVersion: "dev", ConfigDir: t.TempDir()})
	if u.ShouldAutoApply(UpdateInfo{Available: true, LatestVersion: "v9.9.9"}) {
		t.Fatal("dev build must never auto-apply")
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "v1.2.3", 0},
		{"v1.2.4", "v1.2.3", 1},
		{"v1.10.0", "v1.9.9", 1},
		{"v1.0.0_100", "v1.0.0_99", 1}, // kafka-client scheme, 3 digits
		{"v1.0.0_31", "v1.0.0_45", -1},
		{"v1.1.0", "v1.0.0_200", 1},
		{"v1.0.1", "v1.0", 1},
		{"v1.0", "v1.0.0", 0},
	}
	for _, c := range cases {
		if got := compareSemver(c.a, c.b); got != c.want {
			t.Errorf("compareSemver(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseInstallArgs(t *testing.T) {
	a, ok := parseInstallArgs([]string{FlagInstall, `C:\x\app.exe`, FlagWaitPID, "42", FlagExpect, "v2", FlagReadyFile, "r", FlagConfigDir, "c"})
	if !ok || a.target != `C:\x\app.exe` || a.waitPID != 42 || a.expect != "v2" || a.readyFile != "r" || a.configDir != "c" {
		t.Fatalf("bad parse: %+v ok=%v", a, ok)
	}
	if _, ok := parseInstallArgs([]string{"file.md", FlagUpdated}); ok {
		t.Fatal("no install flag → ok must be false")
	}
	if a, ok := parseInstallArgs([]string{FlagInstall}); !ok || a.target != "" {
		t.Fatalf("dangling flag must parse with empty target: %+v", a)
	}
}

func TestNonUpdaterArgs(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"app.exe", FlagUpdated, `C:\a b\x.md`, FlagSkipUpdate, FlagConfigDir, "c", "y.txt"}
	got := NonUpdaterArgs()
	if strings.Join(got, "|") != `C:\a b\x.md|y.txt` {
		t.Fatalf("got %q", got)
	}
}

// fakeExe returns n bytes starting with the MZ magic.
func fakeExe(n int, fill byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = fill
	}
	b[0], b[1] = 'M', 'Z'
	return b
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestDownloadVerification(t *testing.T) {
	good := fakeExe(2<<20, 7)
	notExe := make([]byte, 2<<20)
	small := fakeExe(1000, 7)
	mux := http.NewServeMux()
	mux.HandleFunc("/good", func(w http.ResponseWriter, r *http.Request) { w.Write(good) })
	mux.HandleFunc("/notexe", func(w http.ResponseWriter, r *http.Request) { w.Write(notExe) })
	mux.HandleFunc("/small", func(w http.ResponseWriter, r *http.Request) { w.Write(small) })
	mux.HandleFunc("/500", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", 500) })
	mux.HandleFunc("/truncated", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(good)))
		w.Write(good[:len(good)/2])
		// handler returns early → client sees unexpected EOF
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	u := New(Config{Repo: "t", AssetName: "app.exe", CurrentVersion: "v1", ConfigDir: t.TempDir()})
	dst := filepath.Join(t.TempDir(), "app.exe")
	ctx := context.Background()

	if err := u.download(ctx, srv.URL+"/good", dst, int64(len(good)), sum(good)); err != nil {
		t.Fatalf("good download failed: %v", err)
	}
	bad := []struct {
		name, path string
		size       int64
		sha        string
	}{
		{"sha mismatch", "/good", 0, strings.Repeat("0", 64)},
		{"size mismatch", "/good", 123, ""},
		{"not exe", "/notexe", 0, ""},
		{"too small", "/small", 0, ""},
		{"http 500", "/500", 0, ""},
		{"truncated", "/truncated", 0, ""},
	}
	for _, c := range bad {
		d := filepath.Join(t.TempDir(), "app.exe")
		if err := u.download(ctx, srv.URL+c.path, d, c.size, c.sha); err == nil {
			t.Errorf("%s: expected error", c.name)
		}
		if _, err := os.Stat(d); err == nil {
			t.Errorf("%s: file must not exist after failure", c.name)
		}
		if _, err := os.Stat(d + ".part"); err == nil {
			t.Errorf("%s: .part must be cleaned", c.name)
		}
	}
}

func TestCheckAPIAndFallback(t *testing.T) {
	apiOK := true
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if !apiOK {
			http.Error(w, `{"message":"API rate limit exceeded"}`, 403)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v1.2.0","body":"notes","assets":[{"name":"app.exe","browser_download_url":"http://d/app.exe","size":5,"digest":"sha256:ABCDEF"}]}`)
	})
	mux.HandleFunc("/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/o/r/releases/tag/v1.3.0", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	old := testBase
	testBase = srv.URL
	defer func() { testBase = old }()

	u := New(Config{Owner: "o", Repo: "r", AssetName: "app.exe", CurrentVersion: "v1.1.0", ConfigDir: t.TempDir()})
	info, err := u.Check(context.Background())
	if err != nil || !info.Available || info.LatestVersion != "v1.2.0" || info.SHA256 != "abcdef" || info.Size != 5 {
		t.Fatalf("api path: %+v err=%v", info, err)
	}
	apiOK = false
	info, err = u.Check(context.Background())
	if err != nil || !info.Available || info.LatestVersion != "v1.3.0" || info.SHA256 != "" ||
		info.DownloadURL != srv.URL+"/o/r/releases/download/v1.3.0/app.exe" {
		t.Fatalf("fallback path: %+v err=%v", info, err)
	}
	dev := New(Config{Owner: "o", Repo: "r", AssetName: "app.exe", CurrentVersion: "dev"})
	if info, _ := dev.Check(context.Background()); info.Available {
		t.Fatal("dev must never see updates")
	}
}

func TestDownloadStall(t *testing.T) {
	old := stallTimeout
	stallTimeout = 300 * time.Millisecond
	defer func() { stallTimeout = old }()

	good := fakeExe(2<<20, 9)
	release := make(chan struct{})
	defer close(release)
	mux := http.NewServeMux()
	mux.HandleFunc("/noheaders", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("/stopmid", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(good)))
		w.Write(good[:len(good)/2])
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	// Slow but moving: total time well over stallTimeout, gaps under it.
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(good)))
		step := len(good) / 8
		for i := 0; i < len(good); i += step {
			w.Write(good[i:min(i+step, len(good))])
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	u := New(Config{Repo: "t", AssetName: "app.exe", CurrentVersion: "v1", ConfigDir: t.TempDir()})
	ctx := context.Background()

	for _, path := range []string{"/noheaders", "/stopmid"} {
		d := filepath.Join(t.TempDir(), "app.exe")
		start := time.Now()
		err := u.download(ctx, srv.URL+path, d, int64(len(good)), sum(good))
		if err == nil || !strings.Contains(err.Error(), "stalled") {
			t.Errorf("%s: want stalled error, got %v", path, err)
		}
		if el := time.Since(start); el > 3*time.Second {
			t.Errorf("%s: took %s, watchdog did not fire", path, el)
		}
		if _, err := os.Stat(d + ".part"); err == nil {
			t.Errorf("%s: .part must be cleaned", path)
		}
	}
	d := filepath.Join(t.TempDir(), "app.exe")
	if err := u.download(ctx, srv.URL+"/slow", d, int64(len(good)), sum(good)); err != nil {
		t.Errorf("slow but moving download must succeed: %v", err)
	}
}

func TestInstallerAlive(t *testing.T) {
	var none *Installer
	if none.Alive() {
		t.Fatal("nil installer must not be alive")
	}
	running := true
	i := &Installer{alive: func() bool { return running }}
	if !i.Alive() {
		t.Fatal("running installer must be alive")
	}
	running = false
	if i.Alive() {
		t.Fatal("exited installer must not be alive")
	}
	if (&Installer{}).Alive() {
		t.Fatal("installer without a probe must not be alive")
	}
}

func TestStageNames(t *testing.T) {
	def := New(Config{Repo: "rtaskmgr", AssetName: "rtaskmgr.exe"})
	if got := filepath.Base(def.StageDir()); got != "rtaskmgr-update" {
		t.Errorf("default StageDir = %q", got)
	}
	if got := def.stagedFileName(); got != "rtaskmgr.exe" {
		t.Errorf("default staged name = %q", got)
	}
	// With StageName the exe never runs from %TEMP% under the app's own name.
	cus := New(Config{Repo: "rtaskmgr", AssetName: "rtaskmgr.exe", StageName: "rtm-update"})
	if got := filepath.Base(cus.StageDir()); got != "rtm-update" {
		t.Errorf("StageName StageDir = %q", got)
	}
	if got := cus.stagedFileName(); got != "rtm-update.exe" {
		t.Errorf("StageName staged name = %q", got)
	}
}
