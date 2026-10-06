//go:build !unix

package managed

func syscallUmask(m int) int { return m }
