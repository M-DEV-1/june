//go:build !windows

package update

import "errors"

// canSelfInstall is false off Windows: the Linux release is a tarball that install.sh unpacks, and its banner links to the release page. It is a variable so update_test.go can run a whole update here.
var canSelfInstall = func(string) bool { return false }

// startInstaller is never reached off Windows, since canSelfInstall is false there; update_test.go replaces it to stand in for the installer.
var startInstaller = func(string, string) (func() error, error) {
	return nil, errors.New("June installs its own updates only on Windows")
}

// publisher, ownPublisher and samePublisher are never reached off Windows either; there is no Authenticode signature to hold an installer to.
type publisher struct{}

func ownPublisher() (*publisher, error) { return nil, nil }

func samePublisher(string, *publisher) error { return nil }
