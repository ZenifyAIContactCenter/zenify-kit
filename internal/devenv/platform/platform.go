// Package platform hides the differences between the supported host OSes
// (Linux, macOS) behind one interface.
package platform

import (
	"fmt"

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
	// PortHolder returns "<pid> <comm>" for the process listening on port,
	// "unknown" when something listens but cannot be identified, or "" when
	// the port is free (or cannot be probed).
	PortHolder(x execx.Runner, port int) string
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

func genericHint(tool string) string {
	return fmt.Sprintf("install %s with your package manager", tool)
}
