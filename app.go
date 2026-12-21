package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"rtaskmgr/internal/host"
	"rtaskmgr/internal/monitor"
	"rtaskmgr/internal/pwledger"
	"rtaskmgr/internal/record"
	"rtaskmgr/internal/statsreg"
	"rtaskmgr/internal/store"
	"rtaskmgr/internal/updater"
)

type App struct {
	stats statsreg.Service
	ctx   context.Context
	hosts *host.Store
	mgr   *monitor.Manager
	rec   *record.Recorder
	led   *pwledger.Store
	rpmFS fs.FS

	// pcapLocal remembers where downloaded captures landed on this PC; capDL
	// tracks in-flight transfers so they can be cancelled. logDL is the same for
	// log-collection archives, kept separate so cancelling one does not abort the
	// other.
	pcapLocal *store.PcapLocal
	capDL     capDownloads
	logDL     capDownloads
	// logRun is held for the whole of one CollectLogs call. logDL alone cannot guard
	// against a second collection: a host is only in it while cancellable, so a run
	// whose hosts were all still copying used to look idle.
	logRun sync.Mutex

	// version is set from main() after NewApp(); the updater is built in
	// startup() once the config dir is known. Empty version → "dev" → updater off.
	version    string
	updater    *updater.Updater
	installing atomic.Bool // single-flight guard for installUpdate

	logMu     sync.Mutex
	logFrames map[string][]monitor.Frame // currently opened log: hostId -> frames in order

	// capacityLast keeps the latest capacity check per host so the view still shows it
	// after the operator switches modes and comes back.
	capacityMu   sync.Mutex
	capacityLast map[string]CapacityHostReport
}

// LogHostInfo summarizes one host's track within an opened log.
type LogHostInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Frames int    `json:"frames"`
	StartT int64  `json:"startT"`
	EndT   int64  `json:"endT"`
}

// LogMeta describes an opened .ndjson capture for the playback UI.
type LogMeta struct {
	Path  string        `json:"path"`
	Hosts []LogHostInfo `json:"hosts"`
	// Stride > 1 means a large server-side recording was downsampled on the host
	// before transfer (kept every Nth frame). The UI surfaces this so the reduced
	// time resolution is obvious. 0/1 = full resolution.
	Stride int `json:"stride"`
}

func NewApp(rpmFS fs.FS) *App {
	return &App{rpmFS: rpmFS}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.stats.Progress = func(m string) { wruntime.EventsEmit(ctx, "statsProgress", m) }

	hs, err := host.New()
	if err != nil {
		fmt.Println("host store init failed:", err)
	}
	a.hosts = hs

	rec, err := record.New()
	if err != nil {
		fmt.Println("recorder init failed:", err)
	}
	a.rec = rec

	led, err := pwledger.New()
	if err != nil {
		fmt.Println("pwledger init failed:", err)
	}
	a.led = led

	pl, err := store.NewPcapLocal()
	if err != nil {
		fmt.Println("pcap ledger init failed:", err)
	}
	a.pcapLocal = pl

	a.mgr = monitor.NewManager(a.onFrame, a.onStatus, a.onNethogs, a.onCapture, a.rpmFS)
	// Lets the monitor follow a host's JumpHostID chain when the target is only
	// reachable through another server.
	a.mgr.SetHostResolver(func(id string) (host.Host, bool) {
		if a.hosts == nil {
			return host.Host{}, false
		}
		h, ok, err := a.hosts.Get(id)
		if err != nil {
			return host.Host{}, false
		}
		return h, ok
	})

	// Auto-updater: default a "dev" version, build from the app-specific config
	// dir, and sweep any leftover swap files from a previous update.
	if a.version == "" {
		a.version = "dev"
	}
	home, _ := os.UserHomeDir()
	cfgDir := filepath.Join(home, ".rtaskmgr")
	a.updater = updater.New(updater.Config{
		Owner:          "Leejinik",
		Repo:           "rtaskmgr",
		AssetName:      releaseAssetName(),
		CurrentVersion: a.version,
		ConfigDir:      cfgDir,
		// Keep "taskmgr" out of every exe the update runs or writes (see
		// releaseAssetName); the staging folder follows suit.
		StageName: "rtm-update",
	})
	if exe, err := os.Executable(); err == nil {
		a.updater.CleanupLeftovers(exe)
	}
}

// releaseAssetName is the GitHub Release asset this build should look for. It
// must match the filenames produced by .github/workflows/release.yml character
// for character: when the GitHub API is rate-limited the updater falls back to
// assembling the download URL from this name (see internal/updater/updater.go).
func releaseAssetName() string {
	switch runtime.GOOS {
	case "linux":
		// e.g. rtaskmgr-linux-amd64. GOARCH keeps this honest if an arm64 job is
		// ever added to the workflow.
		return "rtaskmgr-linux-" + runtime.GOARCH
	case "darwin":
		// One universal .app (Intel + Apple Silicon), zipped by the macOS job.
		return "rtaskmgr-macos-universal.zip"
	default:
		// Not rtaskmgr.exe: Bitdefender ATC treats an exe whose name contains
		// "taskmgr" (it mimics Windows' taskmgr.exe) being replaced by an update
		// as malware and quarantines the whole update. Measured 2026-12-21 on the
		// tester PC: rtaskmgr.exe and xtaskmgr.exe quarantined, the same build
		// named rtool.exe updated fine.
		return "rtm.exe"
	}
}

// onFrame is invoked by the monitor for every 1s frame: persist it and push it
// to the UI.
func (a *App) onFrame(f monitor.Frame) {
	if a.rec != nil {
		a.rec.Feed(f)
	}
	wruntime.EventsEmit(a.ctx, "frame", f)
}

func (a *App) onStatus(hostID, state, detail string) {
	// Safety: if the host we're recording (immediate, client-side) drops, stop
	// the recording so nothing keeps writing to a half-dead stream.
	if (state == "stopped" || state == "error") && a.rec != nil &&
		a.rec.IsRecording() && a.rec.RecordingHost() == hostID {
		path := a.rec.StopFile()
		a.emitRecording(false, "", path, true)
	}
	wruntime.EventsEmit(a.ctx, "status", map[string]string{
		"hostId": hostID, "state": state, "detail": detail,
	})
}

func (a *App) emitRecording(active bool, hostID, path string, auto bool) {
	wruntime.EventsEmit(a.ctx, "recording", map[string]interface{}{
		"active": active, "hostId": hostID, "path": path, "auto": auto,
	})
}

// onNethogs forwards per-host network-collection state to the UI so the
// install/rollback button can reflect it.
func (a *App) onNethogs(hostID string, active, installedByUs bool, msg string) {
	wruntime.EventsEmit(a.ctx, "nethogs", map[string]interface{}{
		"hostId": hostID, "active": active, "installedByUs": installedByUs, "msg": msg,
	})
}

// ---- Host CRUD ----

func (a *App) ListHosts() ([]host.Host, error) {
	if a.hosts == nil {
		return nil, fmt.Errorf("host store unavailable")
	}
	return a.hosts.List()
}

func (a *App) SaveHost(h host.Host) (host.Host, error) {
	if a.hosts == nil {
		return h, fmt.Errorf("host store unavailable")
	}
	return a.hosts.Save(h)
}

func (a *App) DeleteHost(id string) error {
	if a.hosts == nil {
		return fmt.Errorf("host store unavailable")
	}
	a.mgr.Stop(id)
	return a.hosts.Delete(id)
}

// ---- Monitoring ----

// Connect dials the host, probes it, uploads the sampler and starts streaming.
// Frames thereafter arrive via the "frame" event. Returns probed capabilities.
func (a *App) Connect(id string, intervalSec int) (monitor.Capabilities, error) {
	h, ok, err := a.hosts.Get(id)
	if err != nil {
		return monitor.Capabilities{}, err
	}
	if !ok {
		return monitor.Capabilities{}, fmt.Errorf("host %s not found", id)
	}
	caps, err := a.mgr.Start(a.ctx, h, intervalSec)
	if err == nil {
		go a.refreshPwStatus(id)
	}
	return caps, err
}

func (a *App) Disconnect(id string) {
	a.mgr.Stop(id)
}

// ---- Cluster (multi-host) ----

// SaveHosts upserts a batch of hosts in one call and returns the stored records.
// Used when registering a cluster: the caller assigns a shared ClusterID/Name to
// each host before saving.
func (a *App) SaveHosts(hosts []host.Host) ([]host.Host, error) {
	if a.hosts == nil {
		return nil, fmt.Errorf("host store unavailable")
	}
	out := make([]host.Host, 0, len(hosts))
	for _, h := range hosts {
		saved, err := a.hosts.Save(h)
		if err != nil {
			return out, err
		}
		out = append(out, saved)
	}
	return out, nil
}

// ClusterConnectResult reports the outcome of connecting one host in a batch.
type ClusterConnectResult struct {
	HostID string               `json:"hostId"`
	Caps   monitor.Capabilities `json:"caps"`
	Err    string               `json:"err"`
}

// ---- Managed-account password management (liz / root) ----

// pwRecorder journals rotation progress into the ledger and mirrors each step to
// the UI via the "pwrotate" event. One instance is created per rotation call.
type pwRecorder struct {
	app      *App
	hostID   string
	hostName string
	addr     string
}

func (r *pwRecorder) Begin(account, op, step, password string) string {
	var id string
	if r.app.led != nil {
		id, _ = r.app.led.Append(pwledger.Entry{
			HostID: r.hostID, HostName: r.hostName, Addr: r.addr,
			Account: account, Op: op, Step: step, Password: password, Status: "pending",
		})
	}
	wruntime.EventsEmit(r.app.ctx, "pwrotate", map[string]interface{}{
		"id": id, "hostId": r.hostID, "account": account,
		"op": op, "step": step, "status": "pending",
	})
	return id
}

func (r *pwRecorder) Done(id, status, errMsg string) {
	if r.app.led != nil {
		_ = r.app.led.SetStatus(id, status, errMsg)
	}
	wruntime.EventsEmit(r.app.ctx, "pwrotate", map[string]interface{}{
		"id": id, "hostId": r.hostID, "status": status, "err": errMsg,
	})
}

// refreshPwStatus reads liz/root expiry over the live session, caches it on the
// host record (so the sidebar/hover show it without reconnecting) and emits a
// "pwstatus" event. Safe to call in a goroutine; failures are reported, not fatal.
func (a *App) refreshPwStatus(id string) {
	st, err := a.mgr.PasswordStatus(id)
	if err != nil {
		wruntime.EventsEmit(a.ctx, "pwstatus", map[string]interface{}{
			"hostId": id, "err": err.Error(),
		})
		return
	}
	if a.hosts != nil {
		_ = a.hosts.UpdateExpiry(id, st.LizExpDays, st.RootExpDays, time.Now().UTC())
	}
	wruntime.EventsEmit(a.ctx, "pwstatus", map[string]interface{}{
		"hostId": id, "hasLiz": st.HasLiz, "hasRoot": st.HasRoot,
		"lizExpDays": st.LizExpDays, "rootExpDays": st.RootExpDays, "todayDays": st.TodayDays,
	})
}

// PasswordStatus reads liz/root expiry on demand (requires a live session).
func (a *App) PasswordStatus(id string) (monitor.PwStatus, error) {
	return a.mgr.PasswordStatus(id)
}

// RenewPasswords refreshes the expiry date on liz+root without changing the
// effective password (current -> temp -> current). Requires a live session.
func (a *App) RenewPasswords(id string) error {
	h, ok, err := a.hosts.Get(id)
	if err != nil || !ok {
		return fmt.Errorf("host %s not found", id)
	}
	cfg := pwledger.Config{TempPassword: pwledger.DefaultTempPassword}
	if a.led != nil {
		if c, e := a.led.Config(); e == nil {
			cfg = c
		}
	}
	rec := &pwRecorder{app: a, hostID: id, hostName: h.Name, addr: h.Addr}
	err = a.mgr.RenewPasswords(id, cfg.TempPassword, rec)
	// Sync the stored login credential to whatever the login account actually
	// ended on — even on a mid-way failure — so reconnects keep working.
	a.reconcileLoginPassword(id, h.User)
	a.refreshPwStatus(id)
	return err
}

// reconcileLoginPassword sets the host's stored password to the most recent
// successfully-applied password for the login account, read from the ledger.
// This keeps hosts.json in sync with reality after any rotation, including one
// that failed partway (e.g. the renew restore step never landed).
func (a *App) reconcileLoginPassword(id, user string) {
	if a.hosts == nil || a.led == nil || (user != "liz" && user != "root") {
		return
	}
	entries, err := a.led.Entries(id) // newest first
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Account == user && e.Status == "ok" {
			_ = a.hosts.UpdatePassword(id, e.Password)
			return
		}
	}
}

// ChangePasswords sets a new password on BOTH liz and root (current -> new) and,
// on success, persists it as the host's login password so reconnects work.
func (a *App) ChangePasswords(id, newPassword string) error {
	h, ok, err := a.hosts.Get(id)
	if err != nil || !ok {
		return fmt.Errorf("host %s not found", id)
	}
	rec := &pwRecorder{app: a, hostID: id, hostName: h.Name, addr: h.Addr}
	err = a.mgr.ChangePasswords(id, newPassword, rec)
	// Sync the stored login credential to what actually landed (the new password
	// on success, or the last account state reached on a mid-way failure).
	a.reconcileLoginPassword(id, h.User)
	a.refreshPwStatus(id)
	return err
}

// PwLedger returns the rotation history, newest first. Empty hostID = all hosts.
func (a *App) PwLedger(hostID string) ([]pwledger.Entry, error) {
	if a.led == nil {
		return nil, fmt.Errorf("ledger unavailable")
	}
	return a.led.Entries(hostID)
}

// PwConfig returns the password-manager config (temp password, warn-days).
func (a *App) PwConfig() (pwledger.Config, error) {
	if a.led == nil {
		return pwledger.Config{TempPassword: pwledger.DefaultTempPassword, ExpiryWarnDays: pwledger.DefaultWarnDays}, nil
	}
	return a.led.Config()
}

// SetPwConfig updates the password-manager config.
func (a *App) SetPwConfig(c pwledger.Config) error {
	if a.led == nil {
		return fmt.Errorf("ledger unavailable")
	}
	return a.led.SetConfig(c)
}

// ConnectMany dials, probes and starts streaming for several hosts concurrently
// (9 sequential SSH dials would be slow). Each host reuses the same per-host
// session machinery as Connect; frames/status arrive via the usual events.
func (a *App) ConnectMany(ids []string, intervalSec int) []ClusterConnectResult {
	results := make([]ClusterConnectResult, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			r := ClusterConnectResult{HostID: id}
			h, ok, err := a.hosts.Get(id)
			if err != nil {
				r.Err = err.Error()
			} else if !ok {
				r.Err = fmt.Sprintf("host %s not found", id)
			} else if caps, err := a.mgr.Start(a.ctx, h, intervalSec); err != nil {
				r.Err = err.Error()
			} else {
				r.Caps = caps
				go a.refreshPwStatus(id)
			}
			results[i] = r
		}(i, id)
	}
	wg.Wait()
	return results
}

// DisconnectMany stops streaming for several hosts at once.
func (a *App) DisconnectMany(ids []string) {
	for _, id := range ids {
		a.mgr.Stop(id)
	}
}

// SetInterval changes the live refresh interval (seconds, 1–60) for a connected
// host, restarting just the sampler stream.
func (a *App) SetInterval(id string, intervalSec int) error {
	return a.mgr.SetInterval(id, intervalSec)
}

// NethogsInstall (manual button): install nethogs offline from the embedded
// bundle if needed, then start the per-process network stream. The "nethogs"
// event reports progress/state to the UI.
func (a *App) NethogsInstall(id string) error {
	return a.mgr.InstallNethogs(id)
}

// NethogsRollback (manual button): stop the network stream and, if this app
// installed nethogs, undo the dnf transaction to restore prior dependencies.
func (a *App) NethogsRollback(id string) error {
	return a.mgr.RollbackNethogs(id)
}

// KillProcess ends a process on the connected host. force=true sends SIGKILL
// instead of the default graceful SIGTERM. The confirmation prompt lives in the
// UI — by the time this is called the operator has already approved.
func (a *App) KillProcess(hostID string, pid int, force bool) error {
	return a.mgr.KillProcess(hostID, pid, force)
}

// ServiceAction runs systemctl stop/restart for a process's systemd .service
// unit. action is "stop" or "restart". The confirmation prompt lives in the UI.
func (a *App) ServiceAction(hostID, unit, action string) error {
	return a.mgr.ServiceAction(hostID, unit, action)
}

// ProcessHistory returns the in-memory 1s timeline for one process (detail view).
func (a *App) ProcessHistory(hostID string, pid int) []record.Point {
	if a.rec == nil {
		return nil
	}
	return a.rec.History(hostID, pid)
}

// desktopDir returns the current OS user's Desktop, falling back to the home
// directory. Works the same on Windows (C:\Users\<u>\Desktop) and macOS
// (/Users/<u>/Desktop).
func desktopDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	d := filepath.Join(home, "Desktop")
	if fi, err := os.Stat(d); err == nil && fi.IsDir() {
		return d
	}
	return home
}

func defaultLogName() string {
	return "rtaskmgr-log-" + time.Now().Format("20060102-150405") + ".ndjson"
}

// ---- Immediate recording (client-side, explicit) ----

func (a *App) IsRecording() bool { return a.rec != nil && a.rec.IsRecording() }

// StartRecording opens a native Save As (Desktop default) and begins writing the
// given host's frames there. Recording is explicit — nothing records until this
// is called. Returns the chosen path, or "" if cancelled.
func (a *App) StartRecording(hostID string) (string, error) {
	if a.rec == nil {
		return "", fmt.Errorf("recorder unavailable")
	}
	if hostID == "" {
		return "", fmt.Errorf("기록할 호스트를 먼저 선택하세요")
	}
	path, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title:            "실시간 기록 저장 위치",
		DefaultDirectory: desktopDir(),
		DefaultFilename:  defaultLogName(),
		Filters:          []wruntime.FileFilter{{DisplayName: "rtaskmgr 로그 (*.ndjson)", Pattern: "*.ndjson"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if err := a.rec.StartFile(hostID, path); err != nil {
		return "", err
	}
	a.emitRecording(true, hostID, path, false)
	return path, nil
}

// StopRecording finalizes the active immediate recording.
func (a *App) StopRecording() string {
	if a.rec == nil {
		return ""
	}
	path := a.rec.StopFile()
	a.emitRecording(false, "", path, false)
	return path
}

// ---- Scheduled recording (server-side, detached) ----

// EstimateScheduled returns candidate recording filesystems (with free space)
// and a measured projection of daily disk use for this host.
func (a *App) EstimateScheduled(hostID string) (monitor.RecEstimate, error) {
	return a.mgr.EstimateScheduled(hostID)
}

func (a *App) StartScheduled(hostID string, durationSec, intervalSec int, targetDir string) (monitor.RecMeta, error) {
	name := hostID
	if a.hosts != nil {
		if h, ok, _ := a.hosts.Get(hostID); ok && h.Name != "" {
			name = h.Name
		}
	}
	return a.mgr.StartScheduled(hostID, durationSec, intervalSec, name, targetDir)
}

func (a *App) ListScheduled(hostID string) ([]monitor.RecMeta, error) {
	return a.mgr.ListScheduled(hostID)
}

func (a *App) StopScheduled(hostID, id string) error {
	return a.mgr.StopScheduled(hostID, id)
}

func (a *App) DeleteScheduled(hostID, id string) error {
	return a.mgr.DeleteScheduled(hostID, id)
}

// DownloadScheduledAndPlay fetches a server-side recording, decompresses it, and
// loads it into the playback buffer — returns LogMeta so the UI can open it like
// a local log.
func (a *App) DownloadScheduledAndPlay(hostID, id string) (LogMeta, error) {
	// Cap the frames pulled into memory; DownloadScheduled downsamples on the
	// host when the capture is larger, returning the stride it applied.
	frames, stride, err := a.mgr.DownloadScheduled(hostID, id, 6000)
	if err != nil {
		return LogMeta{}, err
	}
	if len(frames) == 0 {
		return LogMeta{}, fmt.Errorf("기록에 프레임이 없습니다 (아직 데이터가 쌓이지 않았을 수 있음)")
	}
	// The sampler's NDJSON carries no hostId (it doesn't know it), so stamp the
	// host we downloaded from — otherwise frames bucket under "" and the playback
	// UI can't resolve them (meta.Hosts[0].ID == "" is treated as falsy).
	byHost := map[string][]monitor.Frame{}
	for _, f := range frames {
		f.HostID = hostID
		byHost[hostID] = append(byHost[hostID], f)
	}
	a.logMu.Lock()
	a.logFrames = byHost
	a.logMu.Unlock()

	meta := LogMeta{Path: id, Stride: stride}
	for hid, fr := range byHost {
		name := hid
		if a.hosts != nil {
			if h, ok, _ := a.hosts.Get(hid); ok && h.Name != "" {
				name = h.Name
			}
		}
		meta.Hosts = append(meta.Hosts, LogHostInfo{
			ID: hid, Name: name, Frames: len(fr), StartT: fr[0].T, EndT: fr[len(fr)-1].T,
		})
	}
	return meta, nil
}

// PrepareScheduledSlices splits a recording into hourly slices on the host (once)
// so any window can be played in seconds afterwards. It emits "recSplit" progress
// events ({id, pct}) while the one-time pass runs, and returns the epoch-hour keys
// that hold data so the UI can build its date→hour tree.
func (a *App) PrepareScheduledSlices(hostID, id string, startMs, endMs int64) ([]int64, error) {
	return a.mgr.PrepareScheduledSlices(hostID, id, startMs, endMs, func(pct float64) {
		wruntime.EventsEmit(a.ctx, "recSplit", map[string]interface{}{"id": id, "pct": pct})
	})
}

// DownloadScheduledSlicesAndPlay loads [startMs, endMs) from the prebuilt hourly
// slices and hands it to the playback buffer. Because only the overlapping hour
// slices are decompressed, a window at the end of a long recording loads as fast
// as one at the start.
func (a *App) DownloadScheduledSlicesAndPlay(hostID, id string, startMs, endMs int64, intervalSec int) (LogMeta, error) {
	frames, stride, err := a.mgr.DownloadScheduledSlices(hostID, id, startMs, endMs, intervalSec, 6000)
	if err != nil {
		return LogMeta{}, err
	}
	if len(frames) == 0 {
		return LogMeta{}, fmt.Errorf("이 구간에 프레임이 없습니다")
	}
	byHost := map[string][]monitor.Frame{}
	for _, f := range frames {
		f.HostID = hostID
		byHost[hostID] = append(byHost[hostID], f)
	}
	a.logMu.Lock()
	a.logFrames = byHost
	a.logMu.Unlock()

	meta := LogMeta{Path: id, Stride: stride}
	for hid, fr := range byHost {
		name := hid
		if a.hosts != nil {
			if h, ok, _ := a.hosts.Get(hid); ok && h.Name != "" {
				name = h.Name
			}
		}
		meta.Hosts = append(meta.Hosts, LogHostInfo{
			ID: hid, Name: name, Frames: len(fr), StartT: fr[0].T, EndT: fr[len(fr)-1].T,
		})
	}
	return meta, nil
}

// DownloadScheduledDayAndPlay fetches just one calendar day [startMs, endMs) of a
// recording and loads it into the playback buffer. Splitting a large multi-day
// capture by day keeps each load bounded and at higher time resolution than
// pulling the whole file at once. intervalSec (the recording cadence) sizes the
// downsample stride.
func (a *App) DownloadScheduledDayAndPlay(hostID, id string, startMs, endMs int64, intervalSec int) (LogMeta, error) {
	frames, stride, err := a.mgr.DownloadScheduledDay(hostID, id, startMs, endMs, intervalSec, 6000)
	if err != nil {
		return LogMeta{}, err
	}
	if len(frames) == 0 {
		return LogMeta{}, fmt.Errorf("이 날짜 구간에 프레임이 없습니다")
	}
	// The sampler's NDJSON carries no hostId; stamp the host we downloaded from
	// so the playback UI can bucket the frames (see DownloadScheduledAndPlay).
	byHost := map[string][]monitor.Frame{}
	for _, f := range frames {
		f.HostID = hostID
		byHost[hostID] = append(byHost[hostID], f)
	}
	a.logMu.Lock()
	a.logFrames = byHost
	a.logMu.Unlock()

	meta := LogMeta{Path: id, Stride: stride}
	for hid, fr := range byHost {
		name := hid
		if a.hosts != nil {
			if h, ok, _ := a.hosts.Get(hid); ok && h.Name != "" {
				name = h.Name
			}
		}
		meta.Hosts = append(meta.Hosts, LogHostInfo{
			ID: hid, Name: name, Frames: len(fr), StartT: fr[0].T, EndT: fr[len(fr)-1].T,
		})
	}
	return meta, nil
}

// ---- Log playback (reader) ----

// OpenLogDialog shows a native open dialog (defaulting to the Desktop), parses
// the selected .ndjson capture, and returns its per-host summary for the
// playback UI. Frames are held in memory and served via LogFrames.
func (a *App) OpenLogDialog() (LogMeta, error) {
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:            "기록 로그 열기",
		DefaultDirectory: desktopDir(),
		Filters:          []wruntime.FileFilter{{DisplayName: "rtaskmgr 로그 (*.ndjson)", Pattern: "*.ndjson"}},
	})
	if err != nil || path == "" {
		return LogMeta{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return LogMeta{}, fmt.Errorf("로그 읽기 실패: %w", err)
	}

	byHost := map[string][]monitor.Frame{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var f monitor.Frame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			continue
		}
		byHost[f.HostID] = append(byHost[f.HostID], f)
	}
	if len(byHost) == 0 {
		return LogMeta{}, fmt.Errorf("유효한 프레임이 없습니다 (.ndjson 형식 확인)")
	}

	a.logMu.Lock()
	a.logFrames = byHost
	a.logMu.Unlock()

	meta := LogMeta{Path: path}
	for id, frames := range byHost {
		name := id
		if a.hosts != nil {
			if h, ok, _ := a.hosts.Get(id); ok && h.Name != "" {
				name = h.Name
			}
		}
		meta.Hosts = append(meta.Hosts, LogHostInfo{
			ID: id, Name: name, Frames: len(frames),
			StartT: frames[0].T, EndT: frames[len(frames)-1].T,
		})
	}
	return meta, nil
}

// LogFrames returns all frames for one host in the opened log (the playback UI
// scrubs through them in memory).
func (a *App) LogFrames(hostID string) []monitor.Frame {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	return a.logFrames[hostID]
}

// LogFrameCount reports how many frames the opened log holds for a host.
func (a *App) LogFrameCount(hostID string) int {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	return len(a.logFrames[hostID])
}

// LogFrameAt returns ONE frame (with its full process list) from the opened log.
// Playback loads frames on demand rather than shipping the whole capture to the
// WebView: an hour of a busy host is thousands of frames × thousands of processes,
// which serialized as one payload OOMs the renderer (STATUS_BREAKPOINT). The
// frames already live in Go memory, so serving them one at a time is cheap.
func (a *App) LogFrameAt(hostID string, index int) monitor.Frame {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	fr := a.logFrames[hostID]
	if index < 0 || index >= len(fr) {
		return monitor.Frame{}
	}
	return fr[index]
}

// LogProcSeries builds one process's CPU/memory/disk timeline from the opened log
// server-side, so the detail modal never needs every frame's process list in the
// renderer.
func (a *App) LogProcSeries(hostID string, pid int) []record.Point {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	fr := a.logFrames[hostID]
	pts := make([]record.Point, 0, len(fr))
	for i := range fr {
		for j := range fr[i].Procs {
			if p := &fr[i].Procs[j]; p.PID == pid {
				pts = append(pts, record.Point{
					T: fr[i].T, CPU: p.CPU, MemPct: p.MemPct,
					RSSKiB: p.RSSKiB, DiskR: p.DiskR, DiskW: p.DiskW,
				})
				break
			}
		}
	}
	return pts
}

// ---- Auto-update --------------------------------------------------------

// GetCurrentVersion returns the build-time version (or "dev" for local builds).
func (a *App) GetCurrentVersion() string {
	if a.updater == nil {
		return a.version
	}
	return a.updater.CurrentVersion()
}

// CheckForUpdate queries GitHub Releases for a newer build (pure check — it
// records no attempt and applies nothing).
func (a *App) CheckForUpdate() (updater.UpdateInfo, error) {
	if a.updater == nil {
		return updater.UpdateInfo{CurrentVersion: a.version}, nil
	}
	return a.updater.Check(a.ctx)
}

// UpdateInstallSupported tells the frontend whether "update now" installs in
// the app (Windows) or only opens the release page (Linux, macOS).
func (a *App) UpdateInstallSupported() bool { return updater.InstallSupported() }

// ApplyUpdate is the manual "update now" button. It installs the new version
// the same way the startup path does (download to %TEMP%, verify, hand off to
// the new exe, quit). If the in-app install cannot start, it falls back to
// opening the release page in the browser and returns the reason. On Linux and
// macOS it only opens the release page.
//
// Design: the newly downloaded exe replaces the old one. The running exe never
// renames or rewrites its own file, and no cmd/batch helper is involved — the
// old app starts the new exe in install mode and quits; the new exe waits for
// it to exit, copies itself over the installed path and starts it. If that
// fails, the old exe is started again with --skip-update.
func (a *App) ApplyUpdate(info updater.UpdateInfo) error {
	if a.updater == nil {
		return errors.New("updater not initialised")
	}
	if updater.InstallSupported() {
		err := a.installUpdate(info)
		if err == nil {
			return nil
		}
		a.openReleasePage(info)
		return fmt.Errorf("자동 설치 실패, 다운로드 페이지를 엽니다: %w", err)
	}
	a.openReleasePage(info)
	return nil
}

func (a *App) openReleasePage(info updater.UpdateInfo) {
	url := "https://github.com/Leejinik/rtaskmgr/releases/latest"
	if info.LatestVersion != "" {
		url = fmt.Sprintf("https://github.com/Leejinik/rtaskmgr/releases/tag/%s", info.LatestVersion)
	}
	wruntime.BrowserOpenURL(a.ctx, url)
}

// exeNameDrawsAV reports whether the running exe's file name contains
// "taskmgr" (e.g. an rtaskmgr.exe downloaded before the asset was renamed).
func exeNameDrawsAV() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	name := filepath.Base(exe)
	return name, strings.Contains(strings.ToLower(name), "taskmgr")
}

// installUpdate stages and verifies the new exe, starts it in install mode,
// and quits this app once the installer confirms it is alive. Single-flight:
// a second call while one is running returns an error.
func (a *App) installUpdate(info updater.UpdateInfo) error {
	if name, bad := exeNameDrawsAV(); bad {
		// Replacing an exe named *taskmgr* gets the whole update quarantined by
		// Bitdefender (see releaseAssetName). Do not try; the callers fall back
		// to the manual badge / the release page, where rtm.exe is offered.
		a.updater.Logf("install %s → %s skipped: exe name %s contains taskmgr", a.version, info.LatestVersion, name)
		return fmt.Errorf("실행 파일 이름(%s)에 taskmgr이 들어 있어 백신이 업데이트를 막습니다. 릴리즈에서 rtm.exe를 받아 쓰세요", name)
	}
	if !a.installing.CompareAndSwap(false, true) {
		return errors.New("이미 업데이트를 설치하는 중입니다")
	}
	a.updater.Logf("install %s → %s: download %s", a.version, info.LatestVersion, info.DownloadURL)
	staged, err := a.updater.Stage(a.ctx, info)
	if err != nil {
		a.installing.Store(false)
		a.updater.Logf("install aborted (download/verify): %v", err)
		return err
	}
	inst, err := a.updater.Launch(staged, info)
	if err != nil {
		a.installing.Store(false)
		a.updater.Logf("install aborted (launch): %v", err)
		return err
	}
	a.updater.Logf("installer is running; quitting %s", a.version)
	go func() {
		time.Sleep(1500 * time.Millisecond) // let the frontend show "installing…"
		// If the installer died meanwhile (killed by an antivirus) or gave up
		// (this app was frozen past its 30 s wait), nobody would start an app
		// after we quit. Stay open; the manual badge comes back.
		if !inst.Alive() {
			a.updater.Logf("installer is gone before quitting; staying on %s", a.version)
			a.installing.Store(false)
			wruntime.EventsEmit(a.ctx, "update:cancelled")
			return
		}
		wruntime.Quit(a.ctx)
	}()
	// The installer waits 30 s for this process to exit. If we are still alive
	// after 45 s, quitting was blocked (e.g. a "discard unsaved changes?" prompt)
	// and the installer gave up without changing anything: allow another try.
	time.AfterFunc(45*time.Second, func() {
		a.updater.Logf("still running 45 s after handing off; install did not happen")
		a.installing.Store(false)
	})
	return nil
}

// AutoUpdate is the startup update check. If a newer release exists it installs
// it (Applying=true, the app quits shortly and the new version starts). It
// falls back to the manual button (Blocked=true) when installing is not
// supported (Linux, macOS), when this run follows a failed install
// (--skip-update), when the same target already failed maxAutoTries times, or
// when staging fails.
func (a *App) AutoUpdate() updater.AutoUpdateResult {
	if a.updater == nil {
		return updater.AutoUpdateResult{}
	}
	if updater.StartedByUpdate() {
		a.updater.Logf("started by update as %s", a.version)
	}
	info, err := a.updater.Check(a.ctx)
	if err != nil {
		a.updater.Logf("check failed: %v", err)
		return updater.AutoUpdateResult{Info: info}
	}
	if !info.Available {
		return updater.AutoUpdateResult{Info: info}
	}
	block := func(reason string) updater.AutoUpdateResult {
		a.updater.Logf("auto-update %s → %s not applied: %s", a.version, info.LatestVersion, reason)
		return updater.AutoUpdateResult{Blocked: true, Reason: reason, Info: info}
	}
	switch {
	case !updater.InstallSupported():
		return block("이 OS에서는 자동 설치를 지원하지 않습니다")
	case updater.SkipUpdateRequested():
		return block("직전 설치가 실패해 이번 실행에서는 자동 설치를 건너뜁니다")
	case !a.updater.ShouldAutoApply(info):
		return block("이 버전 자동 설치가 여러 번 실패해 멈췄습니다")
	}
	if err := a.installUpdate(info); err != nil {
		return block(err.Error())
	}
	return updater.AutoUpdateResult{Applying: true, Info: info}
}

// GetPendingReleaseNotes returns release notes stashed by the previous version
// right before it triggered the update, iff they belong to the current binary
// version. Returns nil when there's nothing to show.
func (a *App) GetPendingReleaseNotes() *updater.PendingNotes {
	if a.updater == nil {
		return nil
	}
	notes, ok, _ := a.updater.LoadPendingNotes()
	if !ok {
		return nil
	}
	return &notes
}

// MarkReleaseNotesSeen deletes the stashed notes file so it won't pop again.
func (a *App) MarkReleaseNotesSeen() error {
	if a.updater == nil {
		return nil
	}
	return a.updater.ClearPendingNotes()
}

// beforeClose finalizes any active immediate recording (the file the user chose
// is already real, so just close it cleanly) and tears down sessions. Scheduled
// server-side recordings AND packet captures intentionally keep running on the
// host — only our own in-flight downloads are cancelled. Returns false to allow
// the window to close.
//
// Note: immediate recording is client-side; closing the app stops it. Scheduled
// recordings and captures survive on the server until their deadline.
func (a *App) beforeClose(ctx context.Context) bool {
	if a.rec != nil && a.rec.IsRecording() {
		a.rec.StopFile()
	}
	a.capDL.cancelAll()
	// A log collection that is mid-transfer leaves its archive on the host, which is
	// the retryable state — and the leftovers section is where it will be found.
	a.logDL.cancelAll()
	a.mgr.StopAll()
	return false
}
