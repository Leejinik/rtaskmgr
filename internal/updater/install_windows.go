//go:build windows

package updater

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	waitOldExit   = 30 * time.Second // installer waits this long for the old app to exit
	replaceTries  = 10               // AV scanners can hold the file briefly
	replaceDelay  = 500 * time.Millisecond
	waitTimeout   = 0x00000102 // WAIT_TIMEOUT
	synchronize   = 0x00100000 // SYNCHRONIZE access right
	errInvalidArg = syscall.Errno(87)
)

// InstallSupported reports whether Launch can work on this platform.
func InstallSupported() bool { return true }

// Launch starts the staged exe in install mode and waits (up to readyTimeout)
// until it has written the ready file. Only when Launch returns nil may the
// caller quit; on error the staged process (if any) has been stopped and the
// current app should keep running.
//
// Exactly ONE process is started here. There are no retries that spawn more.
func (u *Updater) Launch(staged string, info UpdateInfo) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate exe: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	if strings.EqualFold(filepath.Clean(exePath), filepath.Clean(staged)) {
		return errors.New("staged exe is the running exe")
	}
	ready := filepath.Join(filepath.Dir(staged), "ready")
	_ = os.Remove(ready)

	_ = u.SavePendingNotes(PendingNotes{Version: info.LatestVersion, Notes: info.ReleaseNotes})

	cmd := exec.Command(staged,
		FlagInstall, exePath,
		FlagWaitPID, strconv.Itoa(os.Getpid()),
		FlagExpect, info.LatestVersion,
		FlagReadyFile, ready,
		FlagConfigDir, u.configDir,
	)
	cmd.Dir = filepath.Dir(staged)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start installer: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready); err == nil {
			return nil // installer is alive and waiting for us to exit
		}
		select {
		case err := <-exited:
			return fmt.Errorf("installer exited before it was ready: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = cmd.Process.Kill()
	return errors.New("installer did not report ready in time")
}

// RunInstallerIfRequested must be the FIRST call in main(). It returns true
// when this process was started with --install-update; the caller must then
// return from main without starting the UI.
//
// Order: write ready file → wait for old app to exit → check own version →
// copy self to <target>.new → atomic rename onto target → start target.
// Any failure after the old app has exited restarts the OLD target with
// --skip-update, so the user always gets a working app back.
func RunInstallerIfRequested(version string) bool {
	a, ok := parseInstallArgs(os.Args[1:])
	if !ok {
		return false
	}
	logf := func(format string, args ...any) { appendLog(a.configDir, "installer: "+format, args...) }
	if a.readyFile != "" {
		_ = os.WriteFile(a.readyFile, []byte(version), 0644)
	}
	logf("start: me=%s target=%q wait-pid=%d expect=%s", version, a.target, a.waitPID, a.expect)

	if a.target == "" || !filepath.IsAbs(a.target) || !strings.EqualFold(filepath.Ext(a.target), ".exe") {
		logf("abort: bad target path")
		return true
	}
	if st, err := os.Stat(a.target); err != nil || st.IsDir() {
		logf("abort: target missing: %v", err)
		return true
	}
	self, err := os.Executable()
	if err != nil {
		logf("abort: locate self: %v", err)
		return true
	}
	if strings.EqualFold(filepath.Clean(self), filepath.Clean(a.target)) {
		logf("abort: target is myself")
		return true
	}

	if a.waitPID > 0 {
		exited, err := waitForExit(a.waitPID, waitOldExit)
		if err != nil {
			logf("abort: wait for old app: %v (nothing changed)", err)
			return true
		}
		if !exited {
			// Old app is still running (stuck dialog, second instance...). Do NOT
			// kill it and do NOT touch its file.
			logf("abort: old app (pid %d) did not exit within %s (nothing changed)", a.waitPID, waitOldExit)
			return true
		}
	}

	restartOld := func(why string) bool {
		logf("failed: %s → restarting old app with %s", why, FlagSkipUpdate)
		if err := startDetached(a.target, FlagSkipUpdate); err != nil {
			logf("could not restart old app: %v", err)
		}
		return true
	}

	if a.expect == "" || version != a.expect {
		return restartOld(fmt.Sprintf("version mismatch: I am %q, release tag is %q", version, a.expect))
	}

	tmp := a.target + ".new"
	if err := copyFile(self, tmp); err != nil {
		_ = os.Remove(tmp)
		return restartOld("copy new exe next to target: " + err.Error())
	}
	var renameErr error
	for i := 1; i <= replaceTries; i++ {
		if renameErr = os.Rename(tmp, a.target); renameErr == nil {
			break
		}
		logf("replace try %d/%d: %v", i, replaceTries, renameErr)
		time.Sleep(replaceDelay)
	}
	if renameErr != nil {
		_ = os.Remove(tmp)
		return restartOld("replace target: " + renameErr.Error())
	}
	logf("replaced %s with %s", a.target, version)
	if err := startDetached(a.target, FlagUpdated); err != nil {
		logf("start new app: %v", err)
		return true
	}
	logf("done")
	return true
}

// waitForExit returns (true, nil) once pid has exited (or never existed).
func waitForExit(pid int, timeout time.Duration) (bool, error) {
	h, err := syscall.OpenProcess(synchronize, false, uint32(pid))
	if err != nil {
		if errors.Is(err, errInvalidArg) {
			return true, nil // no such process: already gone
		}
		return false, err
	}
	defer syscall.CloseHandle(h)
	ev, err := syscall.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return false, err
	}
	return ev != waitTimeout, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// startDetached starts exe with args and does not wait. No cmd.exe, no
// console flags: the apps are GUI-subsystem binaries.
func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
