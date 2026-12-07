package oscheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCheckIDRule(t *testing.T) {
	for key, want := range map[string]string{
		"1-1_Hostname":                      "os.hostname",
		"1-2_OS_Version":                    "os.os_version",
		"1-3_Kernel_Version":                "os.kernel_version",
		"2-2_Liz_Device":                    "liz.device",
		"2-12_normal_event_alarm":           "liz.normal_event_alarm",
		"3-1_Keepalived_version":            "keepalived.version",
		"4-1_KAFKA_version":                 "kafka.version",
		"5-1_MariaDB_version":               "mariadb.version",
		"5-16_Galera_status":                "mariadb.galera_status",
		"6-2_ClickHouse_version":            "clickhouse.version",
		"6-14_Clickhouse_DIR_size_check":    "clickhouse.dir_size_check",
		"7-1_Redis_Version":                 "redis.version",
		"8-1_Redis_Sentinel_Version":        "redis_sentinel.version",
		"2-23_API_Cache_Specify_Rule_Check": "liz.api_cache_specify_rule_check",
	} {
		spec, _ := Lookup(key)
		it := Item{Key: spec.Key, ID: spec.ID, Section: sectionOf(spec.ID)}
		if got := CheckID(it); got != want {
			t.Errorf("%s → %s, want %s", key, got, want)
		}
	}
	// Every catalog row gets a distinct id that fits the schema.
	seen := map[string]string{}
	for _, s := range Catalog() {
		id := CheckID(Item{Key: s.Key, ID: s.ID, Section: sectionOf(s.ID)})
		if !uploadIDRe.MatchString(id) {
			t.Errorf("%s → %q does not fit the id pattern", s.Key, id)
		}
		if prev, dup := seen[id]; dup {
			t.Errorf("%s and %s both → %s", prev, s.Key, id)
		}
		seen[id] = s.Key
	}
	for dir, want := range map[string]string{"lizadmin": "liz.module_version.lizadmin", "LizApi2": "liz.module_version.lizapi2",
		"liz-lizlogbackup": "liz.module_version.liz_lizlogbackup", "lizadmin-mobile": "liz.module_version.lizadmin_mobile"} {
		if got := ModuleCheckID(dir); got != want {
			t.Errorf("%s → %s, want %s", dir, got, want)
		}
	}
}

var leakRe = regexp.MustCompile(`(?i)password|passwd|requirepass|jdbc:|://`)

// checkUpload asserts what must hold for any report: schema-valid, statuses and
// module versions equal to what the HTML export of the same report shows, and
// no sensitive value anywhere in the JSON.
func checkUpload(t *testing.T, name string, r *Report, u *Upload) []byte {
	t.Helper()
	if bad := u.Validate(); len(bad) > 0 {
		t.Fatalf("%s: %v", name, bad)
	}
	js, _ := json.MarshalIndent(u, "", " ")
	byID := map[string]UploadCheck{}
	for _, c := range u.Checks {
		byID[c.ID] = c
	}

	// The HTML written from the same report, read back.
	back, err := Parse(RenderHTML(r))
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Modules) != len(r.Modules) {
		t.Fatalf("%s: HTML has %d modules, report %d", name, len(back.Modules), len(r.Modules))
	}
	mods := 0
	for _, m := range back.Modules {
		c, ok := byID[ModuleCheckID(m.Dir)]
		if !ok {
			t.Errorf("%s: module %s missing from JSON", name, m.Dir)
			continue
		}
		mods++
		f := strings.Fields(c.Display)
		if m.Version == "" {
			if c.Status != "fail" {
				t.Errorf("%s: %s has no version in HTML (%q) but JSON says %s", name, m.Dir, m.VersionText, c.Status)
			}
			continue
		}
		if c.Status != "pass" || len(f) != 2 || f[0] != m.Dir || f[1] != m.Version {
			t.Errorf("%s: %s HTML Version %q, JSON %s %q", name, m.Dir, m.Version, c.Status, c.Display)
		}
	}
	rows := 0
	for _, it := range back.Items {
		c, ok := byID[CheckID(it)]
		if !ok {
			t.Errorf("%s: row %s missing from JSON", name, it.Key)
			continue
		}
		rows++
		if want := uploadStatus(it); c.Status != want {
			t.Errorf("%s: %s HTML status %s (skip=%v), JSON %s", name, it.Key, it.Status, it.Skipped, c.Status)
		}
		if (it.Sensitive || it.Masked) && (c.Display != "" || c.Note != "") {
			t.Errorf("%s: sensitive row %s carries %q / %q", name, it.Key, c.Display, c.Note)
		}
		if raw := strings.TrimSpace(it.RawResult()); (it.Sensitive || it.Masked) && len(raw) > 6 && raw != "Checked" && strings.Contains(string(js), raw) {
			t.Errorf("%s: sensitive value of %s is in the JSON", name, it.Key)
		}
	}
	if rows+mods != len(u.Checks) {
		t.Errorf("%s: %d rows + %d modules, JSON has %d checks", name, rows, mods, len(u.Checks))
	}
	if m := leakRe.FindString(string(js)); m != "" {
		t.Errorf("%s: JSON contains %q", name, m)
	}
	t.Logf("%s: %d checks (%d rows, %d modules) summary %+v", name, len(u.Checks), rows, mods, u.Summary)
	if dir := os.Getenv("OSCHECK_UPLOAD_OUT"); dir != "" {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, UploadFileName(u)), js, 0o644)
	}
	return js
}

func TestBuildUploadNative(t *testing.T) {
	for _, tc := range []struct{ typ, lang string }{{"1", "ko"}, {"5", "en"}, {"6", "ja"}} {
		r := nativeReport(tc.typ, tc.lang)
		r.CollectedAt, r.MachineID = "2026-11-16T10:20:30+09:00", "0123456789abcdef0123456789abcdef"
		u, err := BuildUpload(r, UploadMeta{AppVersion: "v1.10.1", Phase: PhaseAfter, Datacenter: "logan 테스트"})
		if err != nil {
			t.Fatal(err)
		}
		checkUpload(t, "native"+tc.typ, r, u)
		if u.ScriptVersion != "rtaskmgr-v1.10.1" || u.Host.Name != "server_1" || u.Host.OS != "Red Hat Enterprise Linux 8.6 (Ootpa)" ||
			u.Host.Kernel == "" || u.ReportLang != tc.lang || u.RunID == "" {
			t.Errorf("header %+v", u)
		}
		if got := UploadFileName(u); got != "logan테스트_server_1_작업후_2026-11-16.json" {
			t.Errorf("file name %s", got)
		}
	}
}

func TestBuildUploadRefusesBlankIdentity(t *testing.T) {
	r := nativeReport("1", "ko")
	r.CollectedAt, r.MachineIDErr = "2026-11-16T10:20:30+09:00", "서버에 /etc/machine-id 파일이 없습니다"
	_, err := BuildUpload(r, UploadMeta{Phase: PhaseBefore, Datacenter: "x"})
	if err == nil || !strings.Contains(err.Error(), "/etc/machine-id 파일이 없습니다") {
		t.Errorf("no machine-id: %v", err)
	}
	r.MachineID = "abc"
	if _, err := BuildUpload(r, UploadMeta{Phase: "", Datacenter: "x"}); err == nil {
		t.Error("no phase must fail")
	}
	if _, err := BuildUpload(r, UploadMeta{Phase: PhaseAfter}); err == nil {
		t.Error("no site must fail")
	}
}

// A real report (logan.liz.com, kept out of git): the JSON is schema-valid,
// carries no secret and agrees with the HTML on every status and module version.
func TestBuildUploadFromRealReports(t *testing.T) {
	n := 0
	for _, f := range []string{"logan_server_1.html", "logan_server_3.html"} {
		b, err := os.ReadFile(filepath.Join("testdata", "private", f))
		if err != nil {
			continue
		}
		n++
		r, err := Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		// The field script prints neither; the built-in check reads both on the server.
		at, _ := time.Parse("2006-01-02 15:04:05 -07:00", r.Date+" "+r.StartTime+" +09:00")
		r.MachineID = "test-" + r.Host
		u, err := BuildUpload(r, UploadMeta{AppVersion: "dev", Phase: PhaseAfter, Datacenter: "logan.liz.com", CollectedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		checkUpload(t, f, r, u)
	}
	if n == 0 {
		t.Skip("비공개 표본 없음")
	}
}
