package oscheck

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FormatVersion names the JSON layout. Bump it when a field changes meaning.
const FormatVersion = "mk119-os-check/1"

// Status is the colour class the script gave a row.
type Status string

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
)

// Item is one summary row.
type Item struct {
	Key     string `json:"key"`              // canonical key
	RawKey  string `json:"rawKey,omitempty"` // as printed, when it differs from Key
	ID      string `json:"id"`               // "1-2"
	Section int    `json:"section"`
	Status  Status `json:"status"`
	Result  string `json:"result"` // plain text; masked when sensitive
	Note    string `json:"note"`
	Kind    Kind   `json:"kind"`
	// Skipped is "Check not required": the role does not run this check.
	Skipped   bool `json:"skipped,omitempty"`
	Volatile  bool `json:"volatile,omitempty"`
	PerHost   bool `json:"perHost,omitempty"`
	Masked    bool `json:"masked,omitempty"`
	Sensitive bool `json:"sensitive,omitempty"`
	// Corrected says why this row deliberately differs from what
	// mk119_service_check.sh prints (built-in check only); CorrectedFields names
	// what differs: status, result, note, key or presence.
	Corrected       string   `json:"corrected,omitempty"`
	CorrectedFields []string `json:"correctedFields,omitempty"`
	// Reason is one line on why a failed row failed (built-in check only).
	Reason string `json:"reason,omitempty"`

	raw string // unmasked Result; empty after a JSON round trip
}

// RawResult is the unmasked text when the report was parsed in this process, the
// masked one otherwise.
func (it Item) RawResult() string {
	if it.raw != "" || it.Result == "" {
		return it.raw
	}
	return it.Result
}

// Module is one entry of the "Liz Module Logs" detail block.
type Module struct {
	Name    string `json:"name"`    // "LizAdmin"
	Dir     string `json:"dir"`     // "lizadmin"
	Version string `json:"version"` // "v10.1.48", "" when the version file is missing
	// VersionText is the line as printed ("LizAdmin v10.1.48", "Version file not found").
	VersionText string `json:"versionText"`
	Service     string `json:"service"` // first word of `systemctl is-active`
	Port        string `json:"port,omitempty"`
}

// Version is one entry of group A.
type Version struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	From  string `json:"from"` // item key, or "module:<Name>"
}

// Section is one "<Title> Maintenance Result" table.
type Section struct {
	No    int    `json:"no"`
	Title string `json:"title"`
	Rows  int    `json:"rows"`
}

// Report is a parsed mk119_service_check.sh report.
type Report struct {
	Format    string    `json:"format"`
	Date      string    `json:"date"`      // header date, "2026-11-16"
	StartTime string    `json:"startTime"` // "15:07:46"
	Host      string    `json:"host"`      // hostname in the header
	Role      string    `json:"role"`      // "Primary Server with Log Database #1"
	Lang      string    `json:"lang"`      // ko / en / ja, guessed from the notes
	// CollectedAt is the server's clock at collection, RFC 3339 with its offset;
	// MachineID is /etc/machine-id, MachineIDErr why it could not be read (both
	// built-in check only - the field script prints neither). They identify the
	// server in the patchmap upload.
	CollectedAt  string    `json:"collectedAt,omitempty"`
	MachineID    string    `json:"machineId,omitempty"`
	MachineIDErr string    `json:"machineIdErr,omitempty"`
	Sections     []Section `json:"sections"`
	Items     []Item    `json:"items"`
	Modules   []Module  `json:"modules"`
	Versions  []Version `json:"versions"`
	// Groups lists item keys (and "module:<Name>") per group: A versions, B
	// abnormal now, C operating scale, D configuration.
	Groups   map[string][]string `json:"groups"`
	Findings []Finding           `json:"findings"`
	Summary  Summary             `json:"summary"`
	// Warnings are "형식 다름" notes: the report does not look like the script's
	// output in some way, so part of it may have been missed.
	Warnings []string `json:"warnings"`
	// Details is each section's detail area (built-in check only, unmasked):
	// written into the HTML export, never into the JSON.
	Details map[int][]DetailEntry `json:"-"`
}

// Item returns the row with the canonical key, if present.
func (r *Report) Item(key string) (Item, bool) {
	for _, it := range r.Items {
		if it.Key == key {
			return it, true
		}
	}
	return Item{}, false
}

var (
	headerRe  = regexp.MustCompile(`<h1>OS Check Report - (\d{4}-\d{2}-\d{2}) - (.*) - \((.*)\)</h1>`)
	startRe   = regexp.MustCompile(`<h1>Start Time : ([0-9:]+)</h1>`)
	sectionRe = regexp.MustCompile(`(?m)^ *<h2>(.+?) Maintenance Result</h2>\n *<table[^>]*>\n *<thead>.*</thead>\n *<tbody>\n`)
	rowRe     = regexp.MustCompile(`^ *<tr>\n *<td>(.*?)</td>\n *<td class="([^"]*)">((?s:.*?))</td>\n *<td>((?s:.*?))</td>\n *</tr>\n`)
	tbodyEnd  = regexp.MustCompile(`(?m)^ *</tbody>`)
	moduleRe  = regexp.MustCompile(`(?m)^ *<h4>([^<()]+?) \(([^()<]+)\)</h4>\n *<pre><strong>Directory:`)
	modVerRe  = regexp.MustCompile(`<pre><strong>Version:</strong> ((?s:.*?))</pre>`)
	modSvcRe  = regexp.MustCompile(`<pre><strong>Service Status:</strong> ((?s:.*?))</pre>`)
	modPortRe = regexp.MustCompile(`<strong>Port Status \(port=([^)]*)\):`)
	verWordRe = regexp.MustCompile(`\bv?\d+(\.\d+)+\S*`)
	brRe      = regexp.MustCompile(`(?i)<br\s*/?>\n?`)
	liEndRe   = regexp.MustCompile(`(?i)</li>`)
	tagRe     = regexp.MustCompile(`(?i)</?(?:li|ul|ol|pre|strong|b|i|em|span|div|p|code|font)(?:\s[^<>]*)?>`)
	hangulRe  = regexp.MustCompile(`[\x{AC00}-\x{D7A3}]`)
	kanaRe    = regexp.MustCompile(`[\x{3040}-\x{30FF}]`)
)

// Parse reads a report. It fails only when the input is clearly not a report
// (no header and no summary table); everything else becomes a warning.
func Parse(data []byte) (*Report, error) {
	t := strings.ReplaceAll(string(data), "\r\n", "\n")
	r := &Report{Format: FormatVersion, Groups: map[string][]string{}, Warnings: []string{},
		Items: []Item{}, Modules: []Module{}, Sections: []Section{}, Versions: []Version{}}
	warn := func(f string, a ...any) { r.Warnings = append(r.Warnings, fmt.Sprintf(f, a...)) }

	if m := headerRe.FindStringSubmatch(t); m != nil {
		r.Date, r.Host, r.Role = m[1], html.UnescapeString(m[2]), html.UnescapeString(m[3])
	} else {
		warn("머리글(OS Check Report - 날짜 - 호스트 - (역할))을 찾지 못했습니다")
	}
	if m := startRe.FindStringSubmatch(t); m != nil {
		r.StartTime = m[1]
	}

	locs := sectionRe.FindAllStringSubmatchIndex(t, -1)
	if len(locs) == 0 && r.Host == "" {
		return nil, fmt.Errorf("점검 보고서 형식이 아닙니다 (머리글·결과 표 없음)")
	}
	if len(locs) == 0 {
		warn("결과 표(<h2>… Maintenance Result</h2>)가 하나도 없습니다")
	}
	seen := map[string]bool{}
	notes := ""
	for _, loc := range locs {
		title := t[loc[2]:loc[3]]
		body := t[loc[1]:]
		end := tbodyEnd.FindStringIndex(body)
		if end == nil {
			warn("%s 표의 끝(</tbody>)이 없습니다", title)
			continue
		}
		body = body[:end[0]]
		no := sectionNo(title)
		if no == 0 {
			warn("모르는 절 제목: %q", title)
		}
		sec := Section{No: no, Title: title}
		for len(strings.TrimSpace(body)) > 0 {
			m := rowRe.FindStringSubmatch(body)
			if m == nil {
				warn("%s 표에 해석할 수 없는 행이 있습니다: %q", title, firstLine(body, 80))
				break
			}
			body = body[len(m[0]):]
			it := makeItem(m[1], m[2], m[3], m[4], warn)
			if it.Section != 0 && no != 0 && it.Section != no {
				warn("%s 행이 %s 절에 있습니다", it.RawKeyOrKey(), title)
			}
			if seen[it.Key] {
				warn("같은 항목이 두 번 나옵니다: %s", it.Key)
			}
			seen[it.Key] = true
			notes += it.Note
			r.Items = append(r.Items, it)
			sec.Rows++
		}
		r.Sections = append(r.Sections, sec)
	}

	present := map[int]bool{}
	for _, s := range r.Sections {
		present[s.No] = true
	}
	for _, s := range catalog {
		if seen[s.Key] || s.Optional {
			continue
		}
		if sec := sectionOf(s.ID); present[sec] {
			warn("빠진 항목: %s", s.Key)
		}
	}

	r.Modules = parseModules(t)
	if r.Lang = guessLang(notes); r.Lang == "" {
		r.Lang = "ko"
	}
	r.buildGroups()
	r.Apply(DefaultRules())
	return r, nil
}

// Apply recomputes findings, group B and the summary with the given rules.
func (r *Report) Apply(rules Rules) {
	r.Findings = Analyze(r, rules)
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	seen := map[string]bool{}
	r.Groups["B"] = []string{}
	for _, f := range r.Findings {
		if !seen[f.Key] {
			seen[f.Key] = true
			r.Groups["B"] = append(r.Groups["B"], f.Key)
		}
	}
	r.Summary = Summarize(r.Findings)
}

// RawKeyOrKey is the key as printed.
func (it Item) RawKeyOrKey() string {
	if it.RawKey != "" {
		return it.RawKey
	}
	return it.Key
}

func makeItem(rawKey, class, result, note string, warn func(string, ...any)) Item {
	var st Status
	switch class {
	case "status-ok":
		st = StatusOK
	case "status-warn":
		st = StatusWarn
	case "status-fail":
		st = StatusFail
	default:
		warn("%s: 모르는 상태 표시 %q", rawKey, class)
		st = Status(strings.TrimPrefix(class, "status-"))
	}
	return fillItem(strings.TrimSpace(html.UnescapeString(rawKey)), st, Text(result), Text(note), warn)
}

// fillItem completes a row from its key, status and plain-text value and note.
func fillItem(rawKey string, st Status, result, note string, warn func(string, ...any)) Item {
	it := Item{Key: rawKey, Kind: KindUnknown, Status: st}
	spec, exact := Lookup(rawKey)
	switch {
	case spec == nil:
		warn("모르는 항목: %s", rawKey)
		it.ID, _, _ = strings.Cut(rawKey, "_")
	case !exact:
		warn("항목 이름이 다릅니다: %s (알려진 이름 %s)", rawKey, spec.Key)
		fallthrough
	default:
		it.Key, it.ID, it.Kind = spec.Key, spec.ID, spec.Kind
		it.Volatile, it.PerHost, it.Sensitive = spec.Volatile, spec.PerHost, spec.Sensitive
		if rawKey != spec.Key {
			it.RawKey = rawKey
		}
	}
	it.Section = sectionOf(it.ID)
	it.raw = result
	it.Note = note
	it.Skipped = isSkipped(it.raw)
	it.Result = it.raw
	if masked := maskValue(it.raw, it.Sensitive, it.Kind == KindVersion); masked != it.raw {
		it.Result, it.Masked = masked, true
	}
	return it
}

func isSkipped(v string) bool {
	return v == "Check not required" || strings.Contains(v, "점검 불필요")
}

// Text turns a cell's markup into plain text: <br> and </li> become line breaks,
// formatting tags are dropped, entities are decoded and trailing blanks trimmed.
// Anything else that looks like a tag is command output and is kept as is.
func Text(s string) string {
	s = brRe.ReplaceAllString(s, "\n")
	s = liEndRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func sectionNo(title string) int {
	for n, t := range sectionTitles {
		if strings.EqualFold(t, title) {
			return n
		}
	}
	return 0
}

func sectionOf(id string) int {
	a, _, _ := strings.Cut(id, "-")
	n, _ := strconv.Atoi(a)
	return n
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		s = s[:n]
	}
	return s
}

func parseModules(t string) []Module {
	// The module blocks sit between the "Liz Module Logs" heading and the next
	// detail block; restricting to that span keeps log text elsewhere out.
	start := strings.Index(t, `<div id="liz-logs"`)
	if start < 0 {
		return []Module{}
	}
	span := t[start:]
	if end := strings.Index(span, `<div id="liz-check-list"`); end > 0 {
		span = span[:end]
	}
	locs := moduleRe.FindAllStringSubmatchIndex(span, -1)
	out := []Module{}
	for i, loc := range locs {
		blockEnd := len(span)
		if i+1 < len(locs) {
			blockEnd = locs[i+1][0]
		}
		block := span[loc[0]:blockEnd]
		md := Module{Name: strings.TrimSpace(span[loc[2]:loc[3]]), Dir: strings.TrimSpace(span[loc[4]:loc[5]])}
		if m := modVerRe.FindStringSubmatch(block); m != nil {
			md.VersionText = Text(m[1])
			if v := verWordRe.FindString(md.VersionText); v != "" {
				md.Version = v
			}
		}
		if m := modSvcRe.FindStringSubmatch(block); m != nil {
			md.Service = firstLine(Text(m[1]), 40)
		}
		if m := modPortRe.FindStringSubmatch(block); m != nil {
			md.Port = strings.TrimSpace(m[1])
		}
		out = append(out, md)
	}
	return out
}

func guessLang(notes string) string {
	switch {
	case kanaRe.MatchString(notes):
		return "ja"
	case hangulRe.MatchString(notes):
		return "ko"
	case notes != "":
		return "en"
	}
	return ""
}

var versionNames = map[string]string{
	"1-2_OS_Version":             "OS",
	"1-3_Kernel_Version":         "Kernel",
	"3-1_Keepalived_version":     "Keepalived",
	"4-1_KAFKA_version":          "Kafka",
	"5-1_MariaDB_version":        "MariaDB",
	"6-2_ClickHouse_version":     "ClickHouse",
	"6-3_ClickHouse_engine":      "ClickHouse engine",
	"7-1_Redis_Version":          "Redis",
	"8-1_Redis_Sentinel_Version": "Redis Sentinel",
}

func (r *Report) buildGroups() {
	add := func(g, k string) { r.Groups[g] = append(r.Groups[g], k) }
	for _, g := range []string{"A", "B", "C", "D"} {
		r.Groups[g] = []string{}
	}
	for _, it := range r.Items {
		switch it.Kind {
		case KindVersion:
			add("A", it.Key)
			if !it.Skipped {
				name := versionNames[it.Key]
				if name == "" {
					name = it.Key
				}
				r.Versions = append(r.Versions, Version{Name: name, Value: it.Result, From: it.Key})
			}
		case KindScale:
			add("C", it.Key)
		case KindConfig:
			add("D", it.Key)
		}
	}
	mods := append([]Module(nil), r.Modules...)
	sort.SliceStable(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
	for _, m := range mods {
		add("A", "module:"+m.Name)
		r.Versions = append(r.Versions, Version{Name: m.Name, Value: m.Version, From: "module:" + m.Name})
	}
}
