// Wails bindings for the OS check (OQT-323 여섯 번째): check the chosen servers
// at once with rtaskmgr's built-in check (internal/monitor/oscheck_native.go,
// rows in internal/oscheck - shared with the patchmap server), keep each result
// on this PC per server and time, and show only what needs action. DevOps'
// mk119_service_check.sh is not part of the app; it was only the answer sheet.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"rtaskmgr/internal/monitor"
	"rtaskmgr/internal/oscheck"
)

// OSCheckHostReport is one server's outcome.
type OSCheckHostReport struct {
	HostID    string                    `json:"hostId"`
	HostName  string                    `json:"hostName"`
	Result    monitor.NativeCheckResult `json:"result"`
	Report    *oscheck.Report           `json:"report,omitempty"`
	LocalPath string                    `json:"localPath,omitempty"` // saved HTML (the JSON sits next to it)
	SaveErr   string                    `json:"saveErr,omitempty"`
	// The patchmap upload written next to the HTML from the same report, or why
	// it was not (no machine-id, no site name).
	UploadPath string `json:"uploadPath,omitempty"`
	UploadName string `json:"uploadName,omitempty"`
	UploadErr  string `json:"uploadErr,omitempty"`
}

// OSCheckRunResult is one run over several servers.
type OSCheckRunResult struct {
	At        int64               `json:"at"`
	Hosts     []OSCheckHostReport `json:"hosts"`
	Cluster   []oscheck.Finding   `json:"cluster"` // cross-server mismatches
	Summary   oscheck.Summary     `json:"summary"` // over every host's findings + cluster
	RulesPath string              `json:"rulesPath"`
	RulesErr  string              `json:"rulesErr,omitempty"`
	SaveRoot  string              `json:"saveRoot"`
	Phase     string              `json:"phase"` // before | after (patchmap upload)
}

type osCheckState struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	last   map[string]OSCheckRunResult // by sorted host id list
	html   map[string]savedHTML        // latest saved HTML per host id
	upload map[string]savedHTML        // latest patchmap JSON per host id (reportHost = file name)
}

type savedHTML struct{ path, reportHost string }

var osCheck osCheckState

func osCheckRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".rtaskmgr", "oscheck")
}

// osCheckRules is the built-in rule file merged with ~/.rtaskmgr/oscheck-rules.json
// (rules, standard values, ignore list) when that exists.
func osCheckRules() (oscheck.Rules, string, string) {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".rtaskmgr", "oscheck-rules.json")
	rules := oscheck.DefaultRules()
	b, err := os.ReadFile(p)
	if err != nil {
		return rules, p, ""
	}
	extra, err := oscheck.ParseRules(b)
	if err != nil {
		return rules, p, fmt.Sprintf("규칙 파일을 읽지 못해 기본 규칙만 씁니다: %v", err)
	}
	return rules.Merge(extra), p, ""
}

// OSCheckRun checks every given host at the same time with the built-in check
// (read-only commands; credentials read from each server's own configuration).
// Hosts need not be connected: each run opens its own short connection. Progress
// arrives as "osCheck" events {hostId, stage, line}. One failing server does not
// stop the others. phase (before | after: was the work done yet) is chosen by the
// operator and goes into the patchmap JSON written next to each HTML report.
func (a *App) OSCheckRun(hostIDs []string, lang string, timeoutSec int, phase string) (OSCheckRunResult, error) {
	if phase != oscheck.PhaseBefore && phase != oscheck.PhaseAfter {
		return OSCheckRunResult{}, fmt.Errorf("작업 전인지 후인지 먼저 고르세요")
	}
	osCheck.mu.Lock()
	if osCheck.cancel != nil {
		osCheck.mu.Unlock()
		return OSCheckRunResult{}, fmt.Errorf("이미 점검 중입니다")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	osCheck.cancel = cancel
	osCheck.mu.Unlock()
	defer func() {
		cancel()
		osCheck.mu.Lock()
		osCheck.cancel = nil
		osCheck.mu.Unlock()
	}()

	rules, rulesPath, rulesErr := osCheckRules()
	out := OSCheckRunResult{At: time.Now().UnixMilli(), RulesPath: rulesPath, RulesErr: rulesErr, SaveRoot: osCheckRoot(), Phase: phase}
	runStamp := time.UnixMilli(out.At).Format("20060102T150405")
	out.Hosts = make([]OSCheckHostReport, len(hostIDs))
	var wg sync.WaitGroup
	for i, id := range hostIDs {
		h, ok, err := a.hosts.Get(id)
		if err != nil || !ok {
			out.Hosts[i] = OSCheckHostReport{HostID: id, HostName: id,
				Result: monitor.NativeCheckResult{HostID: id, ErrKind: monitor.OSCheckErrConnect, Err: "등록된 호스트가 아닙니다"}}
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := h.Name
			if name == "" {
				name = h.Addr
			}
			ev := func(stage, line string) {
				wruntime.EventsEmit(a.ctx, "osCheck", map[string]string{"hostId": h.ID, "stage": stage, "line": line})
			}
			res, rep := a.mgr.RunNativeCheck(ctx, h, nil, lang, timeoutSec, ev)
			hr := OSCheckHostReport{HostID: h.ID, HostName: name, Result: res}
			if rep != nil {
				rep.Apply(rules)
				hr.Report = rep
				js, _ := json.MarshalIndent(rep, "", "  ")
				p, err := monitor.SaveOSCheckReport(out.SaveRoot, name, time.UnixMilli(res.StartedAt), rep.Host, oscheck.RenderHTML(rep), js)
				hr.LocalPath = p
				if err != nil {
					hr.SaveErr = err.Error()
				} else {
					osCheck.mu.Lock()
					if osCheck.html == nil {
						osCheck.html = map[string]savedHTML{}
					}
					osCheck.html[h.ID] = savedHTML{path: p, reportHost: rep.Host}
					osCheck.mu.Unlock()
					// The same rep the HTML was just written from, so the two never disagree.
					up, err := osCheckWriteUpload(filepath.Dir(p), rep, oscheck.UploadMeta{
						AppVersion: a.version, Phase: phase, Datacenter: h.ClusterName,
						RunID:       runStamp + "-" + safeRunPart(rep.Host),
						CollectedAt: time.UnixMilli(res.StartedAt),
					})
					if err != nil {
						hr.UploadErr = err.Error()
					} else {
						hr.UploadPath, hr.UploadName = up, filepath.Base(up)
						osCheck.mu.Lock()
						if osCheck.upload == nil {
							osCheck.upload = map[string]savedHTML{}
						}
						osCheck.upload[h.ID] = savedHTML{path: up, reportHost: hr.UploadName}
						osCheck.mu.Unlock()
					}
				}
			}
			out.Hosts[i] = hr
		}(i)
	}
	wg.Wait()

	var reps []*oscheck.Report
	var all []oscheck.Finding
	for _, hr := range out.Hosts {
		if hr.Report != nil {
			reps = append(reps, hr.Report)
			all = append(all, hr.Report.Findings...)
		}
	}
	out.Cluster = oscheck.CompareCluster(reps, rules)
	if out.Cluster == nil {
		out.Cluster = []oscheck.Finding{}
	}
	out.Summary = oscheck.Summarize(append(all, out.Cluster...))

	osCheck.mu.Lock()
	if osCheck.last == nil {
		osCheck.last = map[string]OSCheckRunResult{}
	}
	osCheck.last[osCheckKey(hostIDs)] = out
	osCheck.mu.Unlock()
	return out, nil
}

// OSCheckCancel stops a running check. Each server's process is killed and its
// working directory removed before OSCheckRun returns.
func (a *App) OSCheckCancel() bool {
	osCheck.mu.Lock()
	defer osCheck.mu.Unlock()
	if osCheck.cancel == nil {
		return false
	}
	osCheck.cancel()
	return true
}

// OSCheckLast returns the previous run over the same servers, if any.
func (a *App) OSCheckLast(hostIDs []string) *OSCheckRunResult {
	osCheck.mu.Lock()
	defer osCheck.mu.Unlock()
	if r, ok := osCheck.last[osCheckKey(hostIDs)]; ok {
		return &r
	}
	return nil
}

// OSCheckOpenFolder reveals a saved report (or the root folder) in the file manager.
func (a *App) OSCheckOpenFolder(path string) error {
	if path == "" {
		path = osCheckRoot()
		if err := os.MkdirAll(path, 0o755); err != nil {
			return err
		}
	}
	return revealInFolder(path)
}

func osCheckKey(ids []string) string {
	s := append([]string(nil), ids...)
	sort.Strings(s)
	b, _ := json.Marshal(s)
	return string(b)
}

// osCheckHTMLName is the file name the field script gives its report.
func osCheckHTMLName(reportHost string) string {
	return "os_check_report_" + reportHost + ".html"
}

// OSCheckSaveHTML asks where to save one server's latest HTML report (a copy of
// the one kept in the archive folder). It returns the chosen path, "" when the
// dialog was cancelled.
func (a *App) OSCheckSaveHTML(hostID string) (string, error) {
	osCheck.mu.Lock()
	src, ok := osCheck.html[hostID]
	osCheck.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("이 서버의 점검 결과가 없습니다. 먼저 ‘▶ 점검’을 하세요")
	}
	dst, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title:           "점검 결과 HTML 저장",
		DefaultFilename: osCheckHTMLName(src.reportHost),
		Filters:         []wruntime.FileFilter{{DisplayName: "HTML (*.html)", Pattern: "*.html"}},
	})
	if err != nil || dst == "" {
		return "", err
	}
	return dst, copyFile(src.path, dst)
}

// OSCheckSaveAllHTML asks for a folder and saves every given server's latest
// HTML report into it under the script's file names. It returns the folder,
// "" when the dialog was cancelled.
func (a *App) OSCheckSaveAllHTML(hostIDs []string) (string, error) {
	osCheck.mu.Lock()
	var srcs []savedHTML
	for _, id := range hostIDs {
		if s, ok := osCheck.html[id]; ok {
			srcs = append(srcs, s)
		}
	}
	osCheck.mu.Unlock()
	if len(srcs) == 0 {
		return "", fmt.Errorf("저장할 점검 결과가 없습니다. 먼저 ‘▶ 점검’을 하세요")
	}
	dir, err := wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{Title: "점검 결과 HTML 을 저장할 폴더", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return "", err
	}
	used := map[string]int{}
	for _, s := range srcs {
		name := osCheckHTMLName(s.reportHost)
		if n := used[name]; n > 0 { // two servers reporting the same hostname
			name = strings.TrimSuffix(name, ".html") + "_" + strconv.Itoa(n+1) + ".html"
		}
		used[osCheckHTMLName(s.reportHost)]++
		if err := copyFile(s.path, filepath.Join(dir, name)); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

// osCheckWriteUpload writes one server's patchmap JSON into dir and returns its path.
func osCheckWriteUpload(dir string, rep *oscheck.Report, m oscheck.UploadMeta) (string, error) {
	u, err := oscheck.BuildUpload(rep, m)
	if err != nil {
		return "", err
	}
	if bad := u.Validate(); len(bad) > 0 {
		return "", fmt.Errorf("patchmap JSON 형식 오류: %s", strings.Join(bad, "; "))
	}
	b, err := json.MarshalIndent(u, "", " ")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, oscheck.UploadFileName(u))
	return p, os.WriteFile(p, b, 0o644)
}

func safeRunPart(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// OSCheckSaveUpload asks where to save one server's latest patchmap JSON (a copy
// of the one next to its HTML). It returns the chosen path, "" when cancelled.
func (a *App) OSCheckSaveUpload(hostID string) (string, error) {
	osCheck.mu.Lock()
	src, ok := osCheck.upload[hostID]
	osCheck.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("이 서버의 patchmap JSON 이 없습니다")
	}
	dst, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title:           "patchmap 업로드용 JSON 저장",
		DefaultFilename: src.reportHost,
		Filters:         []wruntime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
	})
	if err != nil || dst == "" {
		return "", err
	}
	return dst, copyFile(src.path, dst)
}

// OSCheckSaveAllUpload asks for a folder and saves every given server's latest
// patchmap JSON into it. It returns the folder, "" when cancelled.
func (a *App) OSCheckSaveAllUpload(hostIDs []string) (string, error) {
	osCheck.mu.Lock()
	var srcs []savedHTML
	for _, id := range hostIDs {
		if s, ok := osCheck.upload[id]; ok {
			srcs = append(srcs, s)
		}
	}
	osCheck.mu.Unlock()
	if len(srcs) == 0 {
		return "", fmt.Errorf("저장할 patchmap JSON 이 없습니다")
	}
	dir, err := wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{Title: "patchmap 업로드용 JSON 을 저장할 폴더", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return "", err
	}
	used := map[string]int{}
	for _, s := range srcs {
		name := s.reportHost
		if n := used[name]; n > 0 {
			name = strings.TrimSuffix(name, ".json") + "_" + strconv.Itoa(n+1) + ".json"
		}
		used[s.reportHost]++
		if err := copyFile(s.path, filepath.Join(dir, name)); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

// OSCheckPreflight logs in to each host and reports whether its account can run
// the check (root, or sudo with the saved password), so the view can say so
// before the check starts. Only "id -u" runs on the servers.
func (a *App) OSCheckPreflight(hostIDs []string) []monitor.OSCheckAccess {
	out := make([]monitor.OSCheckAccess, len(hostIDs))
	var wg sync.WaitGroup
	for i, id := range hostIDs {
		h, ok, err := a.hosts.Get(id)
		if err != nil || !ok {
			out[i] = monitor.OSCheckAccess{HostID: id, Msg: "등록된 호스트가 아닙니다"}
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out[i] = a.mgr.CheckOSCheckAccess(a.ctx, h, nil)
		}(i)
	}
	wg.Wait()
	return out
}
