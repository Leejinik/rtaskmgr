// Running DevOps' field check script, mk119_service_check.sh, on a server and
// bringing its HTML report back. Since 2026-11-16 the app checks by itself
// (oscheck_native.go) and the script is only the answer sheet while rows are
// ported: it is never embedded (it carries plaintext DB passwords and the
// repository is public) — the QA harness passes it in. One run per server:
//
//	connect (OneShot: same jump routes and sudo as everything else)
//	→ root or sudo?           no  → "privilege"
//	→ /usr/local/liz there?   no  → "no_liz"
//	→ mktemp -d /tmp/.rtaskmgr-oscheck.XXXXXX, upload with CRLF → LF, chmod 0700
//	→ cd there; sudo bash mk119_service_check.sh <lang>   (progress = its stdout)
//	→ "HTML report generated at: <path>" → read that file back
//	→ rm -rf the directory, and check it is gone
//
// Why a fresh empty directory and not /usr/local/liz where DevOps keep it: the
// script writes check_report/ under the current directory and its last line is
// `chown -R liz:liz ./*` as root. In /usr/local/liz that re-owns every module,
// MariaDB and ClickHouse file below it. In an empty directory it only touches the
// script's own output, which is deleted afterwards.
package monitor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"rtaskmgr/internal/host"
)

const (
	osCheckScriptName = "mk119_service_check.sh"
	osCheckDirPrefix  = "/tmp/.rtaskmgr-oscheck."
	osCheckMaxReport  = 64 << 20
)

var (
	osCheckDirRe    = regexp.MustCompile(`^/tmp/\.rtaskmgr-oscheck\.[A-Za-z0-9]{6,}$`)
	osCheckReportRe = regexp.MustCompile(`HTML report generated at: (\S+)`)
	osCheckPIDRe    = regexp.MustCompile(`^OSCHECK-PID\|(\d+)$`)
	osCheckLangs    = map[string]bool{"ko": true, "en": true, "ja": true}
)

// OSCheckScript describes a script given to RunOSCheck.
type OSCheckScript struct {
	Present bool   `json:"present"`
	Name    string `json:"name"`
	SHA256  string `json:"sha256"` // first 12 hex digits of the LF-normalised script
	Size    int    `json:"size"`
	HadCRLF bool   `json:"hadCrlf"`
}

// PrepareOSCheckScript turns CRLF into LF (a copy saved on Windows otherwise
// fails on the server with "$'\r': command not found") and describes the result.
func PrepareOSCheckScript(b []byte) ([]byte, OSCheckScript) {
	info := OSCheckScript{Name: osCheckScriptName}
	if len(b) == 0 {
		return nil, info
	}
	b, info.HadCRLF = toLF(b)
	sum := sha256.Sum256(b)
	info.Present, info.SHA256, info.Size = true, hex.EncodeToString(sum[:])[:12], len(b)
	return b, info
}

// toLF turns CRLF line ends into LF and reports whether there were any.
func toLF(b []byte) ([]byte, bool) {
	if !bytes.Contains(b, []byte("\r\n")) {
		return b, false
	}
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), true
}

// OSCheckOptions is what the operator chose.
type OSCheckOptions struct {
	Lang       string `json:"lang"`       // ko | en | ja
	TimeoutSec int    `json:"timeoutSec"` // whole run per server, default 600
	Script     []byte `json:"-"`          // the field script; never embedded in the app
}

// Failure kinds, so the view can tell "this server has no Liz" from "wrong password".
const (
	OSCheckErrConnect   = "connect"   // could not log in
	OSCheckErrPrivilege = "privilege" // neither root nor sudo
	OSCheckErrNoLiz     = "no_liz"    // /usr/local/liz is missing
	OSCheckErrUpload    = "upload"
	OSCheckErrTimeout   = "timeout"
	OSCheckErrCancelled = "cancelled"
	OSCheckErrScript    = "script" // ran but printed no report path
	OSCheckErrFetch     = "fetch"
	OSCheckErrNoScript  = "no_script" // this build has no embedded script
)

// OSCheckResult is one server's run.
type OSCheckResult struct {
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	OK         bool   `json:"ok"`
	ErrKind    string `json:"errKind,omitempty"`
	Err        string `json:"err,omitempty"`
	Via        string `json:"via,omitempty"`
	Elevation  string `json:"elevation,omitempty"` // root | sudo
	LizType    string `json:"lizType,omitempty"`   // last line of liztype.conf
	RemoteDir  string `json:"remoteDir,omitempty"`
	RemotePath string `json:"remotePath,omitempty"`
	ExitCode   int    `json:"exitCode"`
	StartedAt  int64  `json:"startedAt"` // unix ms
	DurationMs int64  `json:"durationMs"`
	ScriptSHA  string `json:"scriptSha"`
	Lang       string `json:"lang"`
	// Cleaned is true once the remote directory is confirmed gone.
	Cleaned    bool   `json:"cleaned"`
	CleanupErr string `json:"cleanupErr,omitempty"`
	StdoutTail string `json:"stdoutTail,omitempty"`
	StderrTail string `json:"stderrTail,omitempty"`

	stage string // last stage reached, for the cancel/timeout message
}

// OSCheckEvent is one progress line.
type OSCheckEvent func(stage, line string)

// RunOSCheck runs the check on h and returns the report HTML. ctx cancels the run
// (the server-side process group is killed and the directory removed on a fresh
// connection); the timeout comes from o.
func (m *Manager) RunOSCheck(ctx context.Context, h host.Host, resolve HostResolver, o OSCheckOptions, ev OSCheckEvent) (res OSCheckResult, report []byte) {
	if ev == nil {
		ev = func(string, string) {}
	}
	if o.TimeoutSec <= 0 {
		o.TimeoutSec = 600
	}
	report0 := ev
	ev = func(stage, line string) {
		if stage != "error" && stage != "cleanup" {
			res.stage = stage
		}
		report0(stage, line)
	}
	res = OSCheckResult{HostID: h.ID, HostName: h.Name, StartedAt: time.Now().UnixMilli(), Lang: o.Lang}
	defer func() { res.DurationMs = time.Now().UnixMilli() - res.StartedAt }()
	fail := func(kind string, err error) (OSCheckResult, []byte) {
		switch kind { // the transport's own wording says "시간 초과" for both
		case OSCheckErrCancelled:
			err = fmt.Errorf("사용자가 중단했습니다 (%s 단계)", res.stage)
		case OSCheckErrTimeout:
			err = fmt.Errorf("시간 초과: %d초 안에 끝나지 않았습니다 (%s 단계)", o.TimeoutSec, res.stage)
		}
		res.ErrKind, res.Err = kind, err.Error()
		ev("error", res.Err)
		return res, nil
	}
	if !osCheckLangs[o.Lang] {
		o.Lang = "ko"
		res.Lang = o.Lang
	}
	timeout := time.Duration(o.TimeoutSec) * time.Second
	script, info := PrepareOSCheckScript(o.Script)
	if !info.Present {
		return fail(OSCheckErrNoScript, fmt.Errorf("점검 스크립트가 주어지지 않았습니다"))
	}
	res.ScriptSHA = info.SHA256

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	why := func(err error) string { // timeout vs operator cancel vs plain error
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			return OSCheckErrTimeout
		case ctx.Err() != nil:
			return OSCheckErrCancelled
		}
		return ""
	}

	ev("connect", "접속 중")
	cctx, ccancel := context.WithTimeout(ctx, 45*time.Second)
	sh, err := m.OpenOneShot(cctx, h, resolve)
	ccancel()
	if err != nil {
		if k := why(err); k != "" {
			return fail(k, err)
		}
		return fail(OSCheckErrConnect, fmt.Errorf("접속 실패: %v", err))
	}
	defer sh.Close()
	res.Via = sh.Via
	switch {
	case sh.Root:
		res.Elevation = "root"
	case sh.Sudo:
		res.Elevation = "sudo"
	default:
		return fail(OSCheckErrPrivilege, fmt.Errorf("root 권한이 필요합니다: %s 계정이 root 가 아니고 sudo 도 안 됩니다 (sudo 설정 필요)", h.User))
	}

	out, err := sh.Run(ctx, `if [ -d /usr/local/liz ]; then echo "LIZ|OK"; tail -n 1 /usr/local/liz/liztype.conf 2>/dev/null | sed 's/^/TYPE|/'; else echo "LIZ|NONE"; fi`)
	if k := why(err); k != "" {
		return fail(k, err)
	}
	if !strings.Contains(out, "LIZ|OK") {
		if err != nil {
			return fail(OSCheckErrConnect, fmt.Errorf("사전 확인 실패: %v", err))
		}
		return fail(OSCheckErrNoLiz, fmt.Errorf("/usr/local/liz 가 없습니다 (MK119 서버가 아님)"))
	}
	for _, l := range strings.Split(out, "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(l), "TYPE|"); ok {
			res.LizType = t
		}
	}

	// Stage as the login user: the directory is theirs (0700), root can still enter.
	ev("upload", "스크립트 올리는 중")
	out, err = sh.runPlain(ctx, `umask 077; D=$(mktemp -d `+osCheckDirPrefix+`XXXXXX) && echo "DIR|$D"`, nil)
	dir := ""
	for _, l := range strings.Split(out, "\n") {
		if d, ok := strings.CutPrefix(strings.TrimSpace(l), "DIR|"); ok && osCheckDirRe.MatchString(d) {
			dir = d
		}
	}
	if dir == "" {
		if k := why(err); k != "" {
			return fail(k, err)
		}
		return fail(OSCheckErrUpload, fmt.Errorf("임시 폴더를 만들 수 없습니다: %s", tailLines(out, 2)))
	}
	res.RemoteDir = dir
	// From here on, whatever happens, the directory goes. After a cancel or a
	// timeout the connection is already closed and the script may still be
	// running: killPID is its process group, stopped from a fresh connection.
	killPID := ""
	defer func() {
		ev("cleanup", "서버 정리 중")
		live := sh
		if ctx.Err() != nil {
			live = nil
		}
		res.Cleaned, res.CleanupErr = m.osCheckCleanup(live, h, resolve, dir, killPID)
		if res.Cleaned {
			ev("cleanup", "서버 정리 완료 ("+dir+" 삭제 확인)")
		} else {
			ev("error", res.CleanupErr)
		}
	}()

	sum := sha256.Sum256(script)
	remote := dir + "/" + osCheckScriptName
	up := fmt.Sprintf("base64 -d > %s && chmod 0700 %s && sha256sum %s", shellQuote(remote), shellQuote(remote), shellQuote(remote))
	out, err = sh.runPlain(ctx, up, strings.NewReader(base64.StdEncoding.EncodeToString(script)))
	if !strings.HasPrefix(strings.TrimSpace(out), hex.EncodeToString(sum[:])) {
		if k := why(err); k != "" {
			return fail(k, err)
		}
		return fail(OSCheckErrUpload, fmt.Errorf("스크립트를 올리지 못했습니다: %s", tailLines(out, 2)))
	}

	// setsid gives the run its own process group so a cancel can stop all of it;
	// -w keeps this session open until the script ends.
	ev("run", "점검 실행 중 ("+o.Lang+")")
	run := fmt.Sprintf(`cd %s || exit 97
exec setsid -w bash -c 'echo "OSCHECK-PID|$$"; exec bash ./%s "$1"' oscheck %s`, shellQuote(dir), osCheckScriptName, shellQuote(o.Lang))
	pid := ""
	stdout, stderr, exit, err := sh.stream(ctx, run, true, func(line string) {
		if m := osCheckPIDRe.FindStringSubmatch(line); m != nil {
			pid = m[1]
			return
		}
		ev("run", line)
	})
	res.ExitCode = exit
	res.StdoutTail, res.StderrTail = tailLines(stdout, 3), tailLines(stderr, 3)
	if k := why(err); k != "" {
		killPID = pid
		return fail(k, fmt.Errorf("점검 중단: %v", err))
	}
	g := osCheckReportRe.FindAllStringSubmatch(stdout, -1)
	if len(g) == 0 {
		return fail(OSCheckErrScript, fmt.Errorf("보고서 경로(HTML report generated at:)가 출력되지 않았습니다 (종료 코드 %d): %s", exit, tailLines(stdout+"\n"+stderr, 2)))
	}
	rel := g[len(g)-1][1]
	abs, ok := osCheckReportPath(dir, rel)
	if !ok {
		return fail(OSCheckErrScript, fmt.Errorf("보고서 경로가 작업 폴더 밖입니다: %s", rel))
	}
	res.RemotePath = abs

	ev("fetch", "결과 회수 중")
	q := shellQuote(abs)
	out, err = sh.Run(ctx, fmt.Sprintf(`[ -f %s ] || { echo "ERR|없음"; exit 1; }; s=$(stat -c %%s %s); [ "$s" -le %d ] || { echo "ERR|너무 큼 $s"; exit 1; }; echo "SIZE|$s"; base64 -w0 %s; echo`, q, q, osCheckMaxReport, q))
	if k := why(err); k != "" {
		return fail(k, err)
	}
	lines := strings.SplitN(strings.TrimLeft(out, "\n"), "\n", 3)
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "SIZE|") {
		return fail(OSCheckErrFetch, fmt.Errorf("결과를 읽지 못했습니다: %s", tailLines(out, 1)))
	}
	html, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if derr != nil || fmt.Sprint(len(html)) != strings.TrimPrefix(lines[0], "SIZE|") {
		return fail(OSCheckErrFetch, fmt.Errorf("결과가 깨졌습니다 (%v)", derr))
	}
	res.OK = true
	ev("done", fmt.Sprintf("회수 완료 (%d bytes)", len(html)))
	return res, html
}

// osCheckReportPath resolves the path the script printed (relative to its working
// directory) and refuses anything that leaves that directory.
func osCheckReportPath(dir, printed string) (string, bool) {
	p := printed
	if !strings.HasPrefix(p, "/") {
		p = dir + "/" + p
	}
	p = path.Clean(p)
	if !strings.HasPrefix(p, dir+"/") || !strings.HasSuffix(p, ".html") {
		return "", false
	}
	return p, true
}

// osCheckCleanup stops a still-running check (pid = its process group) and
// removes the staged directory, then checks it is gone. sh nil, or a dead sh,
// opens a fresh connection.
func (m *Manager) osCheckCleanup(sh *OneShot, h host.Host, resolve HostResolver, dir, pid string) (bool, string) {
	if !osCheckDirRe.MatchString(dir) {
		return false, "정리 대상 경로가 이상합니다: " + dir
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var b strings.Builder
	if pid != "" {
		fmt.Fprintf(&b, "kill -TERM -- -%s 2>/dev/null; sleep 2; kill -KILL -- -%s 2>/dev/null\n", pid, pid)
	}
	q := shellQuote(dir)
	fmt.Fprintf(&b, "rm -rf -- %s; if [ -e %s ]; then echo LEFT; else echo GONE; fi", q, q)
	try := func(s *OneShot) (string, error) { return s.Run(ctx, b.String()) }
	var out string
	err := fmt.Errorf("연결 없음")
	if sh != nil {
		out, err = try(sh)
	}
	if err != nil || !strings.Contains(out, "GONE") && !strings.Contains(out, "LEFT") {
		fresh, ferr := m.OpenOneShot(ctx, h, resolve)
		if ferr != nil {
			return false, "정리하러 다시 접속하지 못했습니다: " + ferr.Error() + " (남은 폴더 " + dir + ")"
		}
		defer fresh.Close()
		out, err = try(fresh)
	}
	if strings.Contains(out, "GONE") {
		return true, ""
	}
	return false, fmt.Sprintf("서버에 %s 가 남았습니다: %v %s", dir, err, tailLines(out, 1))
}

// SaveOSCheckReport keeps the report on this PC as <root>/<server>/<YYYYMMDD-HHMMSS>/:
// the script's HTML exactly as received next to the parsed JSON (returns the HTML
// path), or - html nil, the built-in check - the JSON alone (returns its path).
func SaveOSCheckReport(root, server string, at time.Time, reportHost string, html, js []byte) (string, error) {
	dir := filepath.Join(root, safeName(server), at.Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := "os_check_report_" + safeName(reportHost)
	jp := filepath.Join(dir, base+".json")
	if html == nil { // built-in check: the JSON is the original
		return jp, os.WriteFile(jp, js, 0o644)
	}
	hp := filepath.Join(dir, base+".html")
	if err := os.WriteFile(hp, html, 0o644); err != nil {
		return "", err
	}
	if js != nil {
		if err := os.WriteFile(jp, js, 0o644); err != nil {
			return hp, err
		}
	}
	return hp, nil
}

var unsafeNameRe = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)

func safeName(s string) string {
	s = strings.Trim(unsafeNameRe.ReplaceAllString(s, "_"), "._")
	if s == "" {
		return "unknown"
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}
