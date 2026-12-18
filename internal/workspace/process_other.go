//go:build !unix

package workspace

import "os/exec"

func setProcessGroup(*exec.Cmd) {}
