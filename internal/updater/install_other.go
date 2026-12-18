//go:build !windows

package updater

import "errors"

// Launch is Windows-only; other platforms keep the notify-only flow.
func (u *Updater) Launch(staged string, info UpdateInfo) (*Installer, error) {
	return nil, errors.New("in-app install is only supported on Windows")
}

// RunInstallerIfRequested is a no-op outside Windows.
func RunInstallerIfRequested(version string) bool { return false }

// InstallSupported reports whether Launch can work on this platform.
func InstallSupported() bool { return false }
