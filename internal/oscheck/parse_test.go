package oscheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParse(t *testing.T, path string) *Report {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// private loads a real report kept out of git (testdata/private is ignored: real
// reports carry hosts and addresses and the repository is public).
func private(t *testing.T, name string) *Report {
	t.Helper()
	p := filepath.Join("testdata", "private", name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s 없음 (비공개 표본, 저장소에 넣지 않음)", p)
	}
	return mustParse(t, p)
}

func item(t *testing.T, r *Report, key string) Item {
	t.Helper()
	it, ok := r.Item(key)
	if !ok {
		t.Fatalf("%s 없음", key)
	}
	return it
}

func hasWarning(r *Report, sub string) bool {
	for _, w := range r.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

func finding(r *Report, key, rule string) (Finding, bool) {
	for _, f := range r.Findings {
		if f.Key == key && (rule == "" || f.Rule == rule) {
			return f, true
		}
	}
	return Finding{}, false
}

func TestMiniHeaderSectionsAndRows(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	if r.Date != "2026-11-16" || r.Host != "demo_1" || r.Role != "Primary Server with Log Database #1" || r.StartTime != "10:20:30" {
		t.Fatalf("header: %+v", r)
	}
	if r.Lang != "ko" {
		t.Errorf("lang %q", r.Lang)
	}
	if len(r.Sections) != 3 || r.Sections[0].Rows != 7 || r.Sections[1].Rows != 1 || r.Sections[2].Title != "ClickHouse" {
		t.Fatalf("sections %+v", r.Sections)
	}
	// log text with </tbody> inside the details must not end or extend a table
	if len(r.Items) != 10 {
		t.Fatalf("items %d", len(r.Items))
	}
	if it := item(t, r, "1-99_new_check"); it.Kind != KindUnknown || it.Result != "x < y" {
		t.Errorf("unknown row %+v", it)
	}
	if !hasWarning(r, "모르는 항목: 1-99_new_check") {
		t.Errorf("no unknown-row warning: %v", r.Warnings)
	}
	if !hasWarning(r, "빠진 항목: 1-1_Hostname") || hasWarning(r, "빠진 항목: 4-1") {
		t.Errorf("missing-row warnings must cover only the sections present: %v", r.Warnings)
	}
	if it := item(t, r, "1-13_NIC_status"); it.Result != "NIC: eth1 status is abnormal (down)." {
		t.Errorf("li text %q", it.Result)
	}
}

func TestMiniAliasKeyIsCanonical(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	it := item(t, r, "6-6_ClickHouse_cluster_size")
	if it.RawKey != "6-6_ClikckHouse_cluster_size" || !it.Skipped {
		t.Errorf("alias %+v", it)
	}
	if hasWarning(r, "6-6") {
		t.Errorf("a known alias is not a format warning: %v", r.Warnings)
	}
}

func TestMiniMasking(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	if it := item(t, r, "1-8_resolv"); it.Result != "nameserver <IP>" || !it.Masked || it.RawResult() != "nameserver 10.0.0.53" {
		t.Errorf("resolv %+v raw=%q", it, it.RawResult())
	}
	if it := item(t, r, "1-14_IPV6_status"); it.Result != "[가림]" {
		t.Errorf("ipv6 %q", it.Result)
	}
	if it := item(t, r, "6-2_ClickHouse_version"); !strings.Contains(it.Result, "21.9.2.17") || it.Masked {
		t.Errorf("a four-part version is not an address: %q", it.Result)
	}
	b, _ := json.Marshal(r)
	for _, leak := range []string{"10.0.0.53", "fe80::1", "secret", "10.0.0.1"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("JSON leaks %q", leak)
		}
	}
}

func TestMiniModules(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	if len(r.Modules) != 2 {
		t.Fatalf("modules %+v", r.Modules)
	}
	a, b := r.Modules[0], r.Modules[1]
	if a.Name != "LizAdmin" || a.Dir != "lizadmin" || a.Version != "v10.2.7" || a.Service != "active" || a.Port != "443" {
		t.Errorf("LizAdmin %+v", a)
	}
	if b.Version != "" || b.VersionText != "Version file not found" || b.Service != "inactive" {
		t.Errorf("LizLogBackup %+v", b)
	}
}

func TestMiniFindings(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	for _, c := range []struct{ key, rule string }{
		{"1-20_message_log", "script-fail"},
		{"1-12_disk_info", "disk-80"},
		{"1-13_NIC_status", "nic-abnormal"},
		{"2-4_alarm_policy_enable_action_check", "script-warn"},
		{"module:LizLogBackup", "module-down"},
	} {
		if _, ok := finding(r, c.key, c.rule); !ok {
			t.Errorf("no %s finding for %s: %+v", c.rule, c.key, r.Findings)
		}
	}
	if _, ok := finding(r, "6-6_ClickHouse_cluster_size", ""); ok {
		t.Errorf("Check not required is not a finding")
	}
	if r.Summary != (Summary{Critical: 2, Warning: 3}) {
		t.Errorf("summary %+v", r.Summary)
	}
	if got := strings.Join(r.Groups["B"], ","); !strings.Contains(got, "1-20_message_log") {
		t.Errorf("group B %v", got)
	}
}

func TestRulesIgnoreAndStandard(t *testing.T) {
	r := mustParse(t, "testdata/mini.html")
	extra, err := ParseRules([]byte(`{
		"standard": {"1-2_OS_Version": "Red Hat Enterprise Linux 8.10 (Ootpa)"},
		"ignore": [{"key": "module:*", "reason": "backup runs from cron"}, {"key": "1-13_*", "host": "demo_*"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	r.Apply(DefaultRules().Merge(extra))
	if _, ok := finding(r, "module:LizLogBackup", ""); ok {
		t.Error("ignored module still reported")
	}
	if _, ok := finding(r, "1-13_NIC_status", ""); ok {
		t.Error("ignored host pattern still reported")
	}
	if f, ok := finding(r, "1-2_OS_Version", "standard"); !ok || f.Severity != Warning {
		t.Errorf("standard diff %+v", r.Findings)
	}
	if _, err := ParseRules([]byte(`{"rules":[{"name":"x","key":"[","severity":"warning"}]}`)); err == nil {
		t.Error("bad key pattern accepted")
	}
}

func TestTextConversion(t *testing.T) {
	cases := map[string]string{
		"/ - 10%<br>\n/home - 46%<br>\n":   "/ - 10%\n/home - 46%",
		"<li>a</li><li>b</li>":             "a\nb",
		"real\t0m0.015s<br>\nuser\t0m0s":   "real\t0m0.015s\nuser\t0m0s",
		"role:slave\r\n":                   "role:slave",
		"&lt;none&gt; &amp; <unknown tag>": "<none> & <unknown tag>",
	}
	for in, want := range cases {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNotAReport(t *testing.T) {
	if _, err := Parse([]byte("<html><body>hello</body></html>")); err == nil {
		t.Error("plain page accepted")
	}
}

func TestCRLFReport(t *testing.T) {
	b, _ := os.ReadFile("testdata/mini.html")
	r, err := Parse([]byte(strings.ReplaceAll(string(b), "\n", "\r\n")))
	if err != nil || len(r.Items) != 10 {
		t.Fatalf("CRLF copy: %v items=%d", err, len(r.Items))
	}
}

func TestCompareSameAndVolatile(t *testing.T) {
	a := mustParse(t, "testdata/mini.html")
	b, _ := os.ReadFile("testdata/mini.html")
	s := strings.Replace(string(b), "Start Time : 10:20:30", "Start Time : 10:25:00", 1)
	s = strings.Replace(s, "/data - 91%", "/data - 92%", 1)
	c, _ := Parse([]byte(s))
	d := Compare(a, c)
	if d.Mismatch != 0 || d.Volatile < 2 {
		t.Errorf("volatile-only change: %+v", d)
	}
	s = strings.Replace(s, "LizAdmin v10.2.7", "LizAdmin v10.2.8", 1)
	e, _ := Parse([]byte(s))
	if d := Compare(a, e); d.Mismatch != 1 {
		t.Errorf("module version change must mismatch: %+v", d)
	}
}

func TestCompareCluster(t *testing.T) {
	b, _ := os.ReadFile("testdata/mini.html")
	a, _ := Parse(b)
	s := strings.Replace(string(b), "demo_1", "demo_2", 1)
	s = strings.Replace(s, "LizAdmin v10.2.7", "LizAdmin v10.2.8", 1)
	s = strings.Replace(s, "nameserver 10.0.0.53", "nameserver 10.0.0.54", 1)
	c, _ := Parse([]byte(s))
	fs := CompareCluster([]*Report{a, c}, DefaultRules())
	got := map[string]bool{}
	for _, f := range fs {
		got[f.Key] = true
		if strings.Contains(f.Message, "10.0.0.5") {
			t.Errorf("mismatch message leaks an address: %s", f.Message)
		}
	}
	if !got["module:LizAdmin"] || !got["1-8_resolv"] || got["1-12_disk_info"] {
		t.Errorf("cluster findings %+v", fs)
	}
}

// ---- real reports (skipped when the private copies are absent) ----

func TestSampleElecttmor(t *testing.T) {
	r := private(t, "os_check_report_electtmor_1.html")
	if r.Host != "electtmor_1" || r.Role != "Primary Server with Log Database #1" || r.Date != "2026-01-07" {
		t.Fatalf("header %q %q %q", r.Host, r.Role, r.Date)
	}
	if len(r.Sections) != 8 || len(r.Items) != 96 {
		t.Fatalf("sections %d items %d", len(r.Sections), len(r.Items))
	}
	if len(r.Warnings) != 0 {
		t.Errorf("format warnings on the reference sample: %v", r.Warnings)
	}
	st := map[Status]int{}
	for _, it := range r.Items {
		st[it.Status]++
		if it.Kind == KindUnknown {
			t.Errorf("unknown kind %s", it.Key)
		}
	}
	if st[StatusOK] != 91 || st[StatusWarn] != 4 || st[StatusFail] != 1 {
		t.Errorf("status counts %v", st)
	}
	if len(r.Modules) != 9 {
		t.Errorf("modules %d", len(r.Modules))
	}
	ver := map[string]string{}
	for _, v := range r.Versions {
		ver[v.Name] = v.Value
	}
	want := map[string]string{
		"OS":         "Red Hat Enterprise Linux 8.6 (Ootpa)",
		"ClickHouse": "ClickHouse server version 21.9.2.17 (official build).",
		"Kafka":      "2.7.0",
		"MariaDB":    "10.5.18-MariaDB",
		"LizAdmin":   "v10.1.48",
		"LizApi":     "v10.1.49",
	}
	for k, v := range want {
		if ver[k] != v {
			t.Errorf("version %s = %q, want %q", k, ver[k], v)
		}
	}
	if _, ok := finding(r, "1-20_message_log", "script-fail"); !ok {
		t.Error("1-20 FAIL not found")
	}
	if _, ok := finding(r, "1-13_NIC_status", "nic-abnormal"); !ok {
		t.Error("NIC down hidden behind status-ok not found")
	}
	if _, ok := finding(r, "5-16_Galera_status", ""); ok {
		t.Error("Galera rows are Check not required on this role")
	}
	if len(r.Groups["A"]) == 0 || len(r.Groups["C"]) == 0 || len(r.Groups["D"]) == 0 {
		t.Errorf("groups %v", r.Groups)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "onion") || strings.Contains(string(b), "fe80:") {
		t.Error("JSON carries a password or an IPv6 address")
	}
}

func TestSampleLoganRoles(t *testing.T) {
	r1 := private(t, "logan_server_1.html")
	r3 := private(t, "logan_server_3.html")
	if len(r1.Warnings) != 0 || len(r3.Warnings) != 0 {
		t.Errorf("format warnings: %v / %v", r1.Warnings, r3.Warnings)
	}
	if r3.Role != "Coordinator Server" {
		t.Fatalf("role %q", r3.Role)
	}
	// the coordinator skips Liz/MariaDB/ClickHouse rows; none of them is a finding
	for _, f := range r3.Findings {
		if strings.HasPrefix(f.Key, "6-") || strings.HasPrefix(f.Key, "2-") {
			t.Errorf("skipped row reported: %+v", f)
		}
	}
	if it := item(t, r3, "6-6_ClickHouse_cluster_size"); it.RawKey == "" {
		t.Error("coordinator prints the misspelt 6-6 key")
	}
	d := Compare(r1, r1)
	if d.Mismatch != 0 {
		t.Errorf("self compare %+v", d)
	}
}
