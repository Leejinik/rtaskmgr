package oscheck

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Severity of a finding.
type Severity string

const (
	Critical Severity = "critical"
	Warning  Severity = "warning"
	Mismatch Severity = "mismatch" // servers of one cluster disagree
)

// Finding is one thing that needs action.
type Finding struct {
	Severity Severity `json:"severity"`
	Key      string   `json:"key"`            // item key or "module:<Name>"
	Host     string   `json:"host,omitempty"` // empty for cluster-wide findings
	Rule     string   `json:"rule"`           // which rule fired
	Message  string   `json:"message"`
	Value    string   `json:"value,omitempty"` // first line of the (masked) value
	Reason   string   `json:"reason,omitempty"` // why the check failed, when known
}

// Summary is the "크리티컬 N / 경고 N / 불일치 N" line.
type Summary struct {
	Critical int `json:"critical"`
	Warning  int `json:"warning"`
	Mismatch int `json:"mismatch"`
}

func (s Summary) String() string {
	return fmt.Sprintf("크리티컬 %d / 경고 %d / 불일치 %d", s.Critical, s.Warning, s.Mismatch)
}

// Rule raises a finding for rows whose value matches. Key is a path.Match pattern
// on the canonical key ("1-12_*"). With Pattern the value must match the regular
// expression; with Min every number captured by NumberRe (first group) is compared
// and the rule fires when one is >= Min.
type Rule struct {
	Name     string   `json:"name"`
	Key      string   `json:"key"`
	Pattern  string   `json:"pattern,omitempty"`
	NumberRe string   `json:"numberRe,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
}

// Ignore suppresses findings. Empty fields match anything; Key and Host are
// path.Match patterns.
type Ignore struct {
	Key    string `json:"key"`
	Host   string `json:"host,omitempty"`
	Rule   string `json:"rule,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Rules is the rule file. Standard holds expected values per key ("표준 설정");
// a row whose value differs raises a warning naming both values.
type Rules struct {
	Rules    []Rule            `json:"rules"`
	Standard map[string]string `json:"standard,omitempty"`
	Ignore   []Ignore          `json:"ignore,omitempty"`
}

//go:embed default_rules.json
var defaultRulesJSON []byte

// DefaultRules returns the built-in rule file.
func DefaultRules() Rules {
	r, err := ParseRules(defaultRulesJSON)
	if err != nil {
		panic("oscheck: default_rules.json: " + err.Error())
	}
	return r
}

// ParseRules reads a rule file and checks every pattern compiles.
func ParseRules(b []byte) (Rules, error) {
	var r Rules
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	for _, x := range r.Rules {
		if _, err := path.Match(x.Key, ""); err != nil {
			return r, fmt.Errorf("rule %s: key %q: %v", x.Name, x.Key, err)
		}
		for _, p := range []string{x.Pattern, x.NumberRe} {
			if p != "" {
				if _, err := regexp.Compile(p); err != nil {
					return r, fmt.Errorf("rule %s: %v", x.Name, err)
				}
			}
		}
	}
	return r, nil
}

// Merge appends other's rules, standard values and ignores to r.
func (r Rules) Merge(other Rules) Rules {
	out := Rules{Standard: map[string]string{}}
	out.Rules = append(append(out.Rules, r.Rules...), other.Rules...)
	out.Ignore = append(append(out.Ignore, r.Ignore...), other.Ignore...)
	for k, v := range r.Standard {
		out.Standard[k] = v
	}
	for k, v := range other.Standard {
		out.Standard[k] = v
	}
	return out
}

func (r Rules) ignored(f Finding) bool {
	for _, ig := range r.Ignore {
		if ig.Key != "" {
			if ok, _ := path.Match(ig.Key, f.Key); !ok {
				continue
			}
		}
		if ig.Host != "" {
			if ok, _ := path.Match(ig.Host, f.Host); !ok {
				continue
			}
		}
		if ig.Rule != "" && ig.Rule != f.Rule {
			continue
		}
		return true
	}
	return false
}

// Analyze lists what needs action on one server (group B): rows the script
// marked failed or warning, middleware and modules that are not running, the
// value rules, and differences from the standard values.
func Analyze(r *Report, rules Rules) []Finding {
	var out []Finding
	reason := map[string]string{}
	for _, it := range r.Items {
		reason[it.Key] = it.Reason
	}
	add := func(f Finding) {
		f.Host = r.Host
		f.Reason = reason[f.Key]
		if !rules.ignored(f) {
			out = append(out, f)
		}
	}
	for _, it := range r.Items {
		val := firstLine(it.Result, 120)
		if it.Skipped {
			continue
		}
		switch it.Status {
		case StatusFail:
			add(Finding{Severity: Critical, Key: it.Key, Rule: "script-fail", Value: val,
				Message: "점검 스크립트가 실패(빨강)로 표시"})
		case StatusWarn:
			msg := "점검 스크립트가 주의로 표시"
			switch {
			case strings.Contains(it.raw, "초과"):
				msg = "임계치 초과"
			case it.raw == "NONE" || it.raw == "N/A" || strings.EqualFold(it.raw, "unknown"):
				msg = "값 없음(" + it.raw + ")"
			}
			add(Finding{Severity: Warning, Key: it.Key, Rule: "script-warn", Value: val, Message: msg})
		}
		if statusRows[it.Key] && it.Status != StatusFail && !strings.HasPrefix(it.raw, "active") {
			add(Finding{Severity: Critical, Key: it.Key, Rule: "service-down", Value: val,
				Message: "서비스가 실행 중이 아님"})
		}
		if std, ok := rules.Standard[it.Key]; ok && strings.TrimSpace(it.raw) != std {
			add(Finding{Severity: Warning, Key: it.Key, Rule: "standard", Value: val,
				Message: fmt.Sprintf("표준 값과 다름 (표준 %q)", std)})
		}
		for _, rl := range rules.Rules {
			if ok, _ := path.Match(rl.Key, it.Key); !ok {
				continue
			}
			if hit, detail := rl.fires(it.raw); hit {
				msg := rl.Message
				if detail != "" {
					msg += " (" + detail + ")"
				}
				add(Finding{Severity: rl.Severity, Key: it.Key, Rule: rl.Name, Value: val, Message: msg})
			}
		}
	}
	for _, m := range r.Modules {
		if m.Service != "active" {
			add(Finding{Severity: Critical, Key: "module:" + m.Name, Rule: "module-down", Value: m.Service,
				Message: "모듈 서비스가 실행 중이 아님"})
		}
	}
	return out
}

func (rl Rule) fires(v string) (bool, string) {
	if rl.Pattern != "" {
		if m := regexp.MustCompile(rl.Pattern).FindString(v); m != "" {
			if rl.Min == nil {
				return true, ""
			}
		} else {
			return false, ""
		}
	}
	if rl.Min != nil && rl.NumberRe != "" {
		var hits []string
		for _, m := range regexp.MustCompile(rl.NumberRe).FindAllStringSubmatch(v, -1) {
			src := m[0]
			if len(m) > 1 {
				src = m[1]
			}
			if n, err := strconv.ParseFloat(src, 64); err == nil && n >= *rl.Min {
				hits = append(hits, strings.TrimSpace(m[0]))
			}
		}
		return len(hits) > 0, strings.Join(hits, ", ")
	}
	return rl.Pattern != "", ""
}

// Summarize counts findings by severity.
func Summarize(fs []Finding) Summary {
	var s Summary
	for _, f := range fs {
		switch f.Severity {
		case Critical:
			s.Critical++
		case Warning:
			s.Warning++
		case Mismatch:
			s.Mismatch++
		}
	}
	return s
}

// clusterSingletons are rows whose value is one cluster-wide fact every server
// reports; they must agree even though their kind is "state".
var clusterAgree = map[string]bool{
	"4-3_KAFKA_Brokers":       true,
	"4-5_KAFKA_Leader":        true,
	"4-6_KAFKA_Follower":      true,
	"8-3_Redis_Sentinel_Role": true,
}

// CompareCluster looks across the reports of one cluster: versions and settings
// that differ between servers running the same check, cluster-wide facts the
// servers disagree on, and roles that must exist exactly once (Redis master).
// Rows a role skips, per-host rows and volatile rows are left out. Values in the
// message are masked for sensitive rows.
func CompareCluster(reports []*Report, rules Rules) []Finding {
	var out []Finding
	add := func(f Finding) {
		if !rules.ignored(f) {
			out = append(out, f)
		}
	}
	type seen struct{ host, raw, shown string }
	values := map[string][]seen{}
	var keys []string
	for _, r := range reports {
		for _, it := range r.Items {
			if it.Skipped || it.Volatile || (it.PerHost && !clusterAgree[it.Key]) {
				continue
			}
			if it.Kind != KindVersion && it.Kind != KindConfig && !clusterAgree[it.Key] && it.Key != "5-3_MariaDB_Role" {
				continue
			}
			if _, ok := values[it.Key]; !ok {
				keys = append(keys, it.Key)
			}
			values[it.Key] = append(values[it.Key], seen{r.Host, it.RawResult(), firstLine(it.Result, 60)})
		}
		for _, m := range r.Modules {
			k := "module:" + m.Name
			if _, ok := values[k]; !ok {
				keys = append(keys, k)
			}
			values[k] = append(values[k], seen{r.Host, m.VersionText, m.VersionText})
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		vs := values[k]
		if len(vs) < 2 {
			continue
		}
		groups := map[string][]string{}
		shown := map[string]string{}
		for _, v := range vs {
			groups[v.raw] = append(groups[v.raw], v.host)
			shown[v.raw] = v.shown
		}
		if len(groups) < 2 {
			continue
		}
		var parts []string
		for raw, hosts := range groups {
			parts = append(parts, fmt.Sprintf("%s=%q", strings.Join(hosts, ","), shown[raw]))
		}
		sort.Strings(parts)
		add(Finding{Severity: Mismatch, Key: k, Rule: "cluster-differs",
			Message: "서버마다 값이 다름: " + strings.Join(parts, " / ")})
	}

	// Exactly one Redis master among the servers that report a role.
	var masters, withRole []string
	for _, r := range reports {
		if it, ok := r.Item("7-3_Redis_Role"); ok && !it.Skipped {
			withRole = append(withRole, r.Host)
			if strings.Contains(it.raw, "role:master") {
				masters = append(masters, r.Host)
			}
		}
	}
	if len(withRole) >= 2 && len(masters) != 1 {
		add(Finding{Severity: Critical, Key: "7-3_Redis_Role", Rule: "single-master",
			Message: fmt.Sprintf("Redis 마스터가 %d대 (하나여야 함): %s", len(masters), strings.Join(masters, ", "))})
	}
	return out
}

var (
	ipv4Re = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6Re = regexp.MustCompile(`(?i)\b[0-9a-f]{1,4}(?::[0-9a-f]{0,4}){2,7}(?:/\d{1,3})?`)
	pwRe   = regexp.MustCompile(`(?i)((?:^|\s)-p|--password[= ]|password[=:]\s*|(?:^|\s)-a\s+)\S+`)
)

// maskValue hides what must not leave the server in a report: the whole value of
// a sensitive row (unless it is only "Checked"-style text) and, everywhere,
// addresses and password arguments. Version rows keep dotted numbers: a
// four-part version (ClickHouse 21.9.2.17) looks exactly like an address.
func maskValue(v string, sensitive, version bool) string {
	if sensitive && v != "" && v != "Checked" && !isSkipped(v) && v != "None" {
		return "[가림]"
	}
	v = pwRe.ReplaceAllString(v, "${1}***")
	if version {
		return v
	}
	v = ipv4Re.ReplaceAllString(v, "<IP>")
	v = ipv6Re.ReplaceAllStringFunc(v, func(s string) string {
		if strings.Count(s, ":") >= 2 && strings.ContainsAny(s, "abcdefABCDEF0123456789") && !strings.Contains(s, "::::") {
			if _, err := strconv.Atoi(strings.ReplaceAll(s, ":", "")); err == nil && len(s) <= 8 {
				return s // a clock like 15:07:46
			}
			return "<IP6>"
		}
		return s
	})
	return v
}
