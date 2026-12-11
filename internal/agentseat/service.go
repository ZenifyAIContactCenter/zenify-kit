package agentseat

import (
	"bytes"
	"encoding/xml"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	systemdUnit  = "zenify-agent"
	launchdLabel = "vn.zenify.agent"
)

// UnitFile returns where the user-service definition lives and its content; ("", nil) for an unsupported OS.
func UnitFile(goos, exe, home string) (path string, body []byte) {
	switch goos {
	case "linux":
		exec := exe
		if strings.ContainsAny(exe, " \t\"'\\$%") {
			exec = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(exe) + `"`
		}
		return filepath.Join(home, ".config", "systemd", "user", systemdUnit+".service"),
			[]byte("[Unit]\nDescription=Zenify personal agent seat\nAfter=network-online.target\n\n" +
				"[Service]\nExecStart=" + exec + " agent serve\nRestart=on-failure\nRestartSec=5\n" +
				// The job sessions live in tmux: a restart of the daemon must not take them down; serve recovers them.
				"KillMode=process\n\n" +
				"[Install]\nWantedBy=default.target\n")
	case "darwin":
		logPath := filepath.Join(home, ".zenify", "agent.log")
		var b bytes.Buffer
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + launchdLabel + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>` + xmlEsc(exe) + `</string>
    <string>agent</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>` + xmlEsc(logPath) + `</string>
  <key>StandardErrorPath</key>
  <string>` + xmlEsc(logPath) + `</string>
</dict>
</plist>
`)
		return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist"), b.Bytes()
	}
	return "", nil
}

func xmlEsc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// InstallCmds are the command lines that register and start the service whose file is at path.
func InstallCmds(goos, path string, uid int) [][]string {
	switch goos {
	case "linux":
		return [][]string{
			{"systemctl", "--user", "daemon-reload"},
			{"systemctl", "--user", "enable", "--now", systemdUnit},
		}
	case "darwin":
		return [][]string{{"launchctl", "bootstrap", "gui/" + strconv.Itoa(uid), path}}
	}
	return nil
}

// PreInstallCmds are command lines to run before InstallCmds whose failure is ignored: launchd refuses to
// bootstrap a label that is already loaded, so it is booted out first ("not loaded" is the normal answer).
func PreInstallCmds(goos, path string, uid int) [][]string {
	if goos == "darwin" {
		return [][]string{{"launchctl", "bootout", "gui/" + strconv.Itoa(uid), path}}
	}
	return nil
}

// StopCmds are the command lines that stop and unregister the service.
func StopCmds(goos, path string, uid int) [][]string {
	switch goos {
	case "linux":
		return [][]string{{"systemctl", "--user", "disable", "--now", systemdUnit}}
	case "darwin":
		return [][]string{{"launchctl", "bootout", "gui/" + strconv.Itoa(uid), path}}
	}
	return nil
}
