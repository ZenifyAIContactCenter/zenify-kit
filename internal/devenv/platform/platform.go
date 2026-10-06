// Package platform hides the differences between the supported host OSes
// (Linux, macOS) behind one interface.
package platform

import (
	"fmt"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/execx"
)

// Networking is how compose services reach the host network.
type Networking string

const (
	// HostNetwork runs containers on the host network (Linux).
	HostNetwork Networking = "host"
	// PortMapping publishes container ports to the host (macOS).
	PortMapping Networking = "ports"
)

// Platform is the OS-specific behaviour of `zenify local`.
type Platform interface {
	Name() string
	ComposeNetworking() Networking
	// UpstreamHost is how a container reaches a process on the host.
	UpstreamHost() string
	// PortHolder returns "<pid> <comm>" for the process listening on port that
	// conflicts with host ("" = any address), "unknown" when a conflicting
	// listener exists but cannot be identified, or "" when the port is free.
	// A listener conflicts when bound to host or to a wildcard address, never
	// when bound to a different specific address. err is non-nil when the
	// probe tool is missing or fails, so "cannot tell" is never read as free.
	// Port 53 (DNS) is probed over TCP and UDP.
	PortHolder(x execx.Runner, host string, port int) (holder string, err error)
	// InstallHint returns an OS-appropriate command that installs tool.
	InstallHint(tool string) string
}

// Detect returns the Platform for a GOOS value.
func Detect(goos string) (Platform, error) {
	switch goos {
	case "linux":
		return linux{}, nil
	case "darwin":
		return darwin{}, nil
	}
	return nil, unsupported(goos)
}

// splitLocal splits a local address ("127.0.0.53%lo:53", "[::]:80", "*:53")
// into its host (zone and brackets removed) and port text.
func splitLocal(addr string) (host, port string) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, ""
	}
	host, port = addr[:i], addr[i+1:]
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if j := strings.Index(host, "%"); j >= 0 {
		host = host[:j]
	}
	return host, port
}

// conflicts reports whether a listener bound to bound blocks want ("" = any).
func conflicts(want, bound string) bool {
	switch bound {
	case "", "*", "0.0.0.0", "::":
		return true
	}
	return want == "" || want == bound
}

func genericHint(tool string) string {
	return fmt.Sprintf("install %s with your package manager", tool)
}
