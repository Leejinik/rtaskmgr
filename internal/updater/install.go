package updater

import (
	"os"
	"strconv"
	"strings"
)

// Command-line flags used by the update handoff. Apps that read os.Args for
// their own purposes (e.g. a file to open) must skip these with IsUpdaterArg.
const (
	FlagInstall    = "--install-update" // <target exe>: run as installer, replace target with self
	FlagWaitPID    = "--wait-pid"       // <pid>: old app to wait for before replacing
	FlagExpect     = "--expect"         // <tag>: version the installer must be
	FlagReadyFile  = "--ready-file"     // <path>: written as soon as the installer is alive
	FlagConfigDir  = "--config-dir"     // <dir>: where update.log lives
	FlagSkipUpdate = "--skip-update"    // started after a failed install: no auto-update this run
	FlagUpdated    = "--updated"        // started by a successful install
)

var valueFlags = map[string]bool{FlagInstall: true, FlagWaitPID: true, FlagExpect: true, FlagReadyFile: true, FlagConfigDir: true}

type installArgs struct {
	target, expect, readyFile, configDir string
	waitPID                              int
}

// parseInstallArgs returns ok=false when FlagInstall is absent.
func parseInstallArgs(args []string) (installArgs, bool) {
	var a installArgs
	found := false
	for i := 0; i < len(args); i++ {
		k := args[i]
		if !valueFlags[k] {
			continue
		}
		v := ""
		if i+1 < len(args) {
			v = args[i+1]
			i++
		}
		switch k {
		case FlagInstall:
			a.target, found = v, true
		case FlagWaitPID:
			a.waitPID, _ = strconv.Atoi(v)
		case FlagExpect:
			a.expect = v
		case FlagReadyFile:
			a.readyFile = v
		case FlagConfigDir:
			a.configDir = v
		}
	}
	return a, found
}

// SkipUpdateRequested reports whether this run was started with --skip-update
// (after a failed install). The app must not auto-apply in that run.
func SkipUpdateRequested() bool { return hasArg(FlagSkipUpdate) }

// StartedByUpdate reports whether this run was started by a successful install.
func StartedByUpdate() bool { return hasArg(FlagUpdated) }

func hasArg(flag string) bool {
	for _, a := range os.Args[1:] {
		if a == flag {
			return true
		}
	}
	return false
}

// NonUpdaterArgs returns os.Args[1:] without the updater's own flags (and
// their values), for apps that treat positional args as files to open.
func NonUpdaterArgs() []string {
	var out []string
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if valueFlags[a] {
			i++
			continue
		}
		if a == FlagSkipUpdate || a == FlagUpdated || strings.HasPrefix(a, "--install-") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Installer is the install-mode process started by Launch.
type Installer struct {
	alive func() bool // asks the OS directly whether the process still runs
}

// Alive reports whether the installer process is still running. The old app
// checks this right before it quits: if the installer was killed (e.g. by an
// antivirus) or gave up (this app was frozen past its 30 s wait), nobody would
// start an app after the quit, so the old app must stay open instead.
//
// It asks the OS at the moment of the call instead of waiting for a goroutine
// to notice the exit: after this app is frozen and thawed, that goroutine may
// not have run yet (test E3).
func (i *Installer) Alive() bool {
	return i != nil && i.alive != nil && i.alive()
}
