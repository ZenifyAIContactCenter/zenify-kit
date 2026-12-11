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
	return UnitFileWith(goos, exe, home, UnitOptions{})
}

// UnitOptions is what install captures for the service: the daemon runs with the service manager's bare PATH, so the
// PATH of the installing shell (where claude, tmux and gh were found) is written into the unit.
type UnitOptions struct {
	Path string
	// Args are appended to `agent serve` (each one a separate argument).
	Args []string
}

// UnitFileWith is UnitFile with the options above.
func UnitFileWith(goos, exe, home string, opt UnitOptions) (path string, body []byte) {
	switch goos {
	case "linux":
		exec := exe
		if strings.ContainsAny(exe, " \t\"'\\$%") {
			exec = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(exe) + `"`
		}
		execLine := exec + " agent serve"
		for _, a := range opt.Args {
			execLine += " " + systemdQuote(a)
		}
		env := ""
		if opt.Path != "" {
			env = "Environment=" + systemdQuote("PATH="+opt.Path) + "\n"
		}
		return filepath.Join(home, ".config", "systemd", "user", systemdUnit+".service"),
			[]byte("[Unit]\nDescription=Zenify personal agent seat\nAfter=network-online.target\n\n" +
				"[Service]\nExecStart=" + execLine + "\n" + env + "Restart=on-failure\nRestartSec=5\n" +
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
    <string>serve</string>` + plistArgs(opt.Args) + `
  </array>` + plistEnv(opt.Path) + `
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

// systemdQuote quotes one word of a unit line when it needs it (space, quote, backslash, $ or %).
func systemdQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'\\$%") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(s) + `"`
}

func plistArgs(args []string) string {
	var b strings.Builder
	for _, a := range args {
		b.WriteString("\n    <string>" + xmlEsc(a) + "</string>")
	}
	return b.String()
}

func plistEnv(path string) string {
	if path == "" {
		return ""
	}
	return "\n  <key>EnvironmentVariables</key>\n  <dict>\n    <key>PATH</key>\n    <string>" + xmlEsc(path) + "</string>\n  </dict>"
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
