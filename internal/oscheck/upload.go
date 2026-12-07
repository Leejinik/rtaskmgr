package oscheck

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// patchmap upload: the same Report the HTML export is written from, turned into
// the JSON patchmap takes (C:\workspace\patchmap\schemas\upload-oscheck.schema.json,
// schema 2.1). One server = one file. patchmap uses versions and facts only, so
// anything sensitive (masked rows, connection strings, ACLs, host lists) and any
// large raw output stays out: such rows keep their id and status, nothing else.
//
// Check ids (pattern ^[a-z0-9_]+(\.[a-z0-9_]+)+$):
//
//	row     "<section>.<name>"  section = the section title in lower case
//	        ("os", "liz", "keepalived", "kafka", "mariadb", "clickhouse", "redis",
//	        "redis_sentinel"); name = the canonical key after the number, lower
//	        case, every run of other characters → "_", and the section name
//	        dropped from its front except in the OS section (patchmap's samples
//	        use os.os_version):  1-2_OS_Version → os.os_version,
//	        6-2_ClickHouse_version → clickhouse.version,
//	        8-1_Redis_Sentinel_Version → redis_sentinel.version,
//	        2-2_Liz_Device → liz.device, 5-16_Galera_status → mariadb.galera_status
//	module  "liz.module_version.<directory, lower case, other characters → _>"
//	        with display "<directory> <version tag>" — patchmap reads the tag as
//	        the last word of display.

// UploadSchemaVersion is the patchmap upload format this writes.
const UploadSchemaVersion = "2.1"

// UploadScriptPrefix starts script_version; patchmap tells rtaskmgr's uploads by it.
const UploadScriptPrefix = "rtaskmgr-"

// Phase values.
const (
	PhaseBefore = "before"
	PhaseAfter  = "after"
)

// PhaseLabel is the Korean word used in file names and on screen.
func PhaseLabel(phase string) string {
	switch phase {
	case PhaseBefore:
		return "작업전"
	case PhaseAfter:
		return "작업후"
	}
	return ""
}

// Upload is one server's patchmap JSON.
type Upload struct {
	SchemaVersion string        `json:"schema_version"`
	ScriptVersion string        `json:"script_version"`
	Phase         string        `json:"phase"`
	RunID         string        `json:"run_id"`
	CollectedAt   string        `json:"collected_at"`
	ReportLang    string        `json:"report_lang"`
	Host          UploadHost    `json:"host"`
	Summary       UploadSummary `json:"summary"`
	Checks        []UploadCheck `json:"checks"`
}

// UploadHost identifies the server.
type UploadHost struct {
	Name       string `json:"name"`
	Datacenter string `json:"datacenter"`
	Role       string `json:"role"`
	OS         string `json:"os"`
	Kernel     string `json:"kernel"`
	MachineID  string `json:"machine_id"`
}

// UploadSummary counts the checks by status.
type UploadSummary struct {
	Pass int `json:"pass"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
}

// UploadCheck is one row. Display and Note are left out when they could carry
// anything patchmap must not keep.
type UploadCheck struct {
	ID      string `json:"id"`
	Seq     string `json:"seq,omitempty"`
	Section string `json:"section,omitempty"`
	Status  string `json:"status"`
	Display string `json:"display,omitempty"`
	Note    string `json:"note,omitempty"`
}

// UploadMeta is what the report itself does not know.
type UploadMeta struct {
	AppVersion string // main.Version: "v1.10.1", "dev"
	Phase      string // before | after, chosen by the operator
	Datacenter string // the rtaskmgr cluster (site) name
	RunID      string
	// CollectedAt is used when the report has no server time (a parsed field
	// script report); the built-in check sets Report.CollectedAt.
	CollectedAt time.Time
}

const (
	maxDisplay = 256
	maxNote    = 512
)

var (
	idJunkRe   = regexp.MustCompile(`[^a-z0-9]+`)
	uploadIDRe = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)
	// secretRe: values that look like a credential or a connection target are not
	// written even when the row is not flagged sensitive.
	secretRe = regexp.MustCompile(`(?i)passw|passwd|pwd|secret|token|requirepass|jdbc:|[a-z][a-z0-9+.-]*://|\b[\w.-]+@[\w.-]+`)
)

func slug(s string) string {
	return strings.Trim(idJunkRe.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

// SectionSlug is the id prefix of a section ("redis_sentinel"), "sec<N>" for an
// unknown section.
func SectionSlug(no int) string {
	if t, ok := sectionTitles[no]; ok {
		return slug(t)
	}
	return fmt.Sprintf("sec%d", no)
}

// CheckID is a row's patchmap id (see the rule at the top of this file).
func CheckID(it Item) string {
	sec := SectionSlug(it.Section)
	_, name, ok := strings.Cut(it.Key, "_")
	if !ok {
		name = it.Key
	}
	n := slug(name)
	if it.Section != 1 {
		if rest, ok := strings.CutPrefix(n, sec+"_"); ok && rest != "" {
			n = rest
		}
	}
	if n == "" {
		n = "row_" + slug(it.ID)
	}
	return sec + "." + n
}

// ModuleCheckID is a module's version id: liz.module_version.<dir>.
func ModuleCheckID(dir string) string {
	d := slug(dir)
	if d == "" {
		d = "unknown"
	}
	return "liz.module_version." + d
}

// uploadStatus maps a row's colour to patchmap's status; "Check not required"
// rows are skip whatever colour the script gave them.
func uploadStatus(it Item) string {
	if it.Skipped {
		return "skip"
	}
	switch it.Status {
	case StatusOK:
		return "pass"
	case StatusWarn:
		return "warn"
	}
	return "fail"
}

// safeText returns s when it is one short line with nothing that looks secret.
func safeText(s string, max int, multiline bool) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > max || secretRe.MatchString(s) {
		return "", false
	}
	if !multiline && strings.ContainsAny(s, "\r\n") {
		return "", false
	}
	return s, true
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// BuildUpload turns one server's report into its patchmap JSON. It fails, saying
// why, when a field patchmap requires is missing (no machine-id, no site name, no
// phase): an upload with a blank identity would be filed under the wrong server.
func BuildUpload(r *Report, m UploadMeta) (*Upload, error) {
	var miss []string
	if m.Phase != PhaseBefore && m.Phase != PhaseAfter {
		miss = append(miss, "작업 전/후가 정해지지 않았습니다")
	}
	if strings.TrimSpace(m.Datacenter) == "" {
		miss = append(miss, "현장(클러스터) 이름이 없습니다 — 서버를 클러스터에 넣으세요")
	}
	if strings.TrimSpace(r.Host) == "" {
		miss = append(miss, "호스트 이름을 읽지 못했습니다")
	}
	mid := strings.TrimSpace(r.MachineID)
	if mid == "" {
		why := r.MachineIDErr
		if why == "" {
			why = "점검 결과에 machine-id 가 없습니다"
		}
		miss = append(miss, "machine-id: "+why)
	}
	at := r.CollectedAt
	if at == "" && !m.CollectedAt.IsZero() {
		at = m.CollectedAt.Format(time.RFC3339)
	}
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		miss = append(miss, "점검 시각을 알 수 없습니다")
	}
	if len(miss) > 0 {
		return nil, fmt.Errorf("patchmap JSON 을 만들지 않았습니다: %s", strings.Join(miss, "; "))
	}
	ver := strings.TrimSpace(m.AppVersion)
	if ver == "" {
		ver = "dev"
	}
	runID := m.RunID
	if runID == "" {
		t, _ := time.Parse(time.RFC3339, at)
		runID = t.Format("20060102T150405") + "-" + slug(r.Host)
	}
	u := &Upload{
		SchemaVersion: UploadSchemaVersion,
		ScriptVersion: clip(UploadScriptPrefix+ver, 64),
		Phase:         m.Phase,
		RunID:         clip(runID, 128),
		CollectedAt:   at,
		ReportLang:    clip(r.Lang, 8),
		Host: UploadHost{
			Name:       clip(r.Host, 128),
			Datacenter: clip(m.Datacenter, 128),
			Role:       clip(r.Role, 64),
			MachineID:  clip(mid, 256),
		},
		Checks: []UploadCheck{},
	}
	if it, ok := r.Item("1-2_OS_Version"); ok && !it.Skipped {
		u.Host.OS = clip(firstLine(it.Result, 256), 256)
	}
	if it, ok := r.Item("1-3_Kernel_Version"); ok && !it.Skipped {
		u.Host.Kernel = clip(firstLine(it.Result, 256), 256)
	}

	seen := map[string]int{}
	add := func(c UploadCheck) {
		if n := seen[c.ID]; n > 0 { // two rows mapping onto one id: keep both
			c.ID = fmt.Sprintf("%s_%d", c.ID, n+1)
		}
		seen[c.ID]++
		u.Checks = append(u.Checks, c)
		switch c.Status {
		case "pass":
			u.Summary.Pass++
		case "warn":
			u.Summary.Warn++
		case "fail":
			u.Summary.Fail++
		case "skip":
			u.Summary.Skip++
		}
	}

	items := append([]Item(nil), r.Items...)
	sortItems(items)
	for _, it := range items {
		c := UploadCheck{ID: CheckID(it), Seq: it.ID, Section: SectionSlug(it.Section), Status: uploadStatus(it)}
		if !it.Masked && !it.Sensitive {
			if !it.Skipped {
				c.Display, _ = safeText(it.Result, maxDisplay, false)
			}
			c.Note, _ = safeText(it.Note, maxNote, true)
		}
		add(c)
	}
	for i, md := range r.Modules {
		c := UploadCheck{ID: ModuleCheckID(md.Dir), Seq: fmt.Sprintf("M-%d", i+1), Section: "liz", Status: "pass"}
		dir := strings.TrimSpace(md.Dir)
		tag := strings.TrimSpace(md.Version)
		switch {
		case tag != "" && !strings.ContainsAny(tag, " \t\r\n"):
			c.Display = dir + " " + tag
		case strings.TrimSpace(md.VersionText) == "" || strings.EqualFold(strings.TrimSpace(md.VersionText), "Version file not found"):
			c.Status, c.Display = "fail", dir+" version 파일 없음 (Version file not found)"
		default:
			c.Status = "fail"
			c.Display = dir + " version 파일에 버전 태그가 없습니다"
			if t, ok := safeText(md.VersionText, 80, false); ok {
				c.Display += ": " + t
			}
		}
		c.Display = clip(c.Display, 1024)
		add(c)
	}
	return u, nil
}

func sortItems(items []Item) {
	// Same order as the HTML export: by section, then sort -V on the key.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && (items[j].Section < items[j-1].Section ||
			items[j].Section == items[j-1].Section && versionLess(items[j].Key, items[j-1].Key)); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// Validate checks u against the parts of the upload schema a writer can get
// wrong: required fields, id pattern, status values, lengths, summary counts.
func (u *Upload) Validate() []string {
	var bad []string
	req := func(name, v string, min, max int) {
		n := utf8.RuneCountInString(v)
		if n < min || max > 0 && n > max {
			bad = append(bad, fmt.Sprintf("%s 길이 %d (허용 %d~%d)", name, n, min, max))
		}
	}
	if !regexp.MustCompile(`^\d+\.\d+$`).MatchString(u.SchemaVersion) {
		bad = append(bad, "schema_version 형식")
	}
	if !strings.HasPrefix(u.ScriptVersion, UploadScriptPrefix) {
		bad = append(bad, "script_version 이 rtaskmgr- 로 시작하지 않음")
	}
	req("script_version", u.ScriptVersion, 1, 64)
	if u.Phase != PhaseBefore && u.Phase != PhaseAfter {
		bad = append(bad, "phase 값 "+u.Phase)
	}
	req("run_id", u.RunID, 1, 128)
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`).MatchString(u.CollectedAt) {
		bad = append(bad, "collected_at 형식 "+u.CollectedAt)
	}
	req("report_lang", u.ReportLang, 0, 8)
	req("host.name", u.Host.Name, 1, 128)
	req("host.datacenter", u.Host.Datacenter, 1, 128)
	req("host.role", u.Host.Role, 0, 64)
	req("host.os", u.Host.OS, 0, 256)
	req("host.kernel", u.Host.Kernel, 0, 256)
	req("host.machine_id", u.Host.MachineID, 1, 256)
	if len(u.Checks) > 2000 {
		bad = append(bad, "checks 가 2000개 초과")
	}
	var s UploadSummary
	ids := map[string]bool{}
	for _, c := range u.Checks {
		if !uploadIDRe.MatchString(c.ID) || len(c.ID) > 128 {
			bad = append(bad, "id 형식 "+c.ID)
		}
		if ids[c.ID] {
			bad = append(bad, "id 중복 "+c.ID)
		}
		ids[c.ID] = true
		req(c.ID+".display", c.Display, 0, 1024)
		switch c.Status {
		case "pass":
			s.Pass++
		case "warn":
			s.Warn++
		case "fail":
			s.Fail++
		case "skip":
			s.Skip++
		default:
			bad = append(bad, c.ID+" status "+c.Status)
		}
	}
	if s != u.Summary {
		bad = append(bad, fmt.Sprintf("summary %+v 가 checks 집계 %+v 와 다름", u.Summary, s))
	}
	return bad
}

var fileJunkRe = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

// UploadFileName is <현장>_<호스트>_<작업전|작업후>_<YYYY-MM-DD>.json, the date
// being the server's own date at collection.
func UploadFileName(u *Upload) string {
	part := func(s string) string {
		s = strings.Trim(fileJunkRe.ReplaceAllString(s, ""), "._")
		if s == "" {
			return "unknown"
		}
		return clip(s, 60)
	}
	day := u.CollectedAt
	if len(day) >= 10 {
		day = day[:10]
	}
	return fmt.Sprintf("%s_%s_%s_%s.json", part(u.Host.Datacenter), part(u.Host.Name), PhaseLabel(u.Phase), day)
}
