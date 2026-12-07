package monitor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rtaskmgr/internal/host"
)

func TestOSCheckReportPath(t *testing.T) {
	dir := "/tmp/.rtaskmgr-oscheck.AbC123"
	cases := []struct {
		printed, want string
		ok            bool
	}{
		{"check_report/os_check_2026-11-16/os_check_report_server_1.html", dir + "/check_report/os_check_2026-11-16/os_check_report_server_1.html", true},
		{dir + "/check_report/x.html", dir + "/check_report/x.html", true},
		{"../../etc/passwd.html", "", false},
		{"check_report/../../x.html", "", false},
		{"/usr/local/liz/check_report/x.html", "", false},
		{"check_report/x.txt", "", false},
	}
	for _, c := range cases {
		got, ok := osCheckReportPath(dir, c.printed)
		if ok != c.ok || got != c.want {
			t.Errorf("%q → %q %v, want %q %v", c.printed, got, ok, c.want, c.ok)
		}
	}
}

func TestOSCheckDirGuard(t *testing.T) {
	for _, d := range []string{"/tmp/.rtaskmgr-oscheck.AbC123", "/tmp/.rtaskmgr-oscheck.abcdefghij"} {
		if !osCheckDirRe.MatchString(d) {
			t.Errorf("%s rejected", d)
		}
	}
	for _, d := range []string{"/", "/tmp", "/tmp/.rtaskmgr-oscheck.", "/tmp/.rtaskmgr-oscheck.ab/..", "/usr/local/liz", "/tmp/.rtaskmgr-oscheck.AbC123 /"} {
		if osCheckDirRe.MatchString(d) {
			t.Errorf("%q accepted for rm -rf", d)
		}
	}
	m := &Manager{}
	if ok, msg := m.osCheckCleanup(nil, host.Host{ID: "x"}, nil, "/usr/local/liz", ""); ok || !strings.Contains(msg, "경로") {
		t.Errorf("cleanup of a foreign path: %v %q", ok, msg)
	}
}

func TestPrepareOSCheckScript(t *testing.T) {
	b, info := PrepareOSCheckScript([]byte("#!/bin/bash\r\necho 'HTML report generated at: x'\r\n"))
	if !info.Present || !info.HadCRLF || bytes.Contains(b, []byte("\r")) || len(info.SHA256) != 12 || info.Size != len(b) {
		t.Errorf("%q %+v", b, info)
	}
	if _, info := PrepareOSCheckScript(nil); info.Present {
		t.Error("empty script reported present")
	}
}

func TestSaveOSCheckReport(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 11, 16, 15, 4, 5, 0, time.Local)
	p, err := SaveOSCheckReport(root, "logan.liz.com / server_1", at, "server_1", []byte("<html>"), []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "logan.liz.com_server_1", "20261116-150405", "os_check_report_server_1.html")
	if p != want {
		t.Errorf("path %s, want %s", p, want)
	}
	if b, _ := os.ReadFile(p); string(b) != "<html>" {
		t.Errorf("html %q", b)
	}
	if _, err := os.Stat(strings.TrimSuffix(p, ".html") + ".json"); err != nil {
		t.Error(err)
	}
	if safeName("../..") != "unknown" || safeName("a/b\\c") != "a_b_c" {
		t.Errorf("safeName %q %q", safeName("../.."), safeName("a/b\\c"))
	}
}

func TestOSCheckCRLFToLF(t *testing.T) {
	got, had := toLF([]byte("#!/bin/bash\r\necho a\r\nprintf 'x\r'\n"))
	if !had || string(got) != "#!/bin/bash\necho a\nprintf 'x\r'\n" {
		t.Errorf("%q %v", got, had)
	}
	if got, had := toLF([]byte("a\nb\n")); had || string(got) != "a\nb\n" {
		t.Errorf("LF input changed: %q %v", got, had)
	}
}
