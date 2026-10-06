//go:build unix

package managed

import "syscall"

func syscallUmask(m int) int { return syscall.Umask(m) }
