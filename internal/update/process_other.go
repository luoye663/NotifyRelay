//go:build !linux

package update

import "os/exec"

func executableVolume(string) bool { return false }

func childAttributes(cmd *exec.Cmd) {}
