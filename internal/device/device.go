// Package device stores the machines a user has saved (ssh targets) in
// <zenify home>/devices.json. The file never holds a password.
package device

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/managed"
)

// FileName is the store's file name inside the zenify home.
const FileName = "devices.json"

// Device is one saved machine reachable over ssh.
type Device struct {
	Name string `json:"name"`
	Host string `json:"host"`
	User string `json:"user"`
	Port int    `json:"port"`
	Key  string `json:"key,omitempty"`
}

type file struct {
	Devices []Device `json:"devices"`
}

// safeToken allows letters, digits, dot, underscore and dash; a leading dash is
// rejected separately so a value can never be read as an ssh option.
var safeToken = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Load reads the saved devices. A missing file yields nil, nil.
func Load(path string) ([]Device, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304 -- path is <zenify home>/devices.json computed by the kit, not external input
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return f.Devices, nil
}

// Save adds d or replaces the device with the same Name, keeps the list sorted
// by Name and writes the file with mode 0600.
func Save(path string, d Device) error {
	devices, err := Load(path)
	if err != nil {
		return err
	}
	replaced := false
	for i := range devices {
		if devices[i].Name == d.Name {
			devices[i] = d
			replaced = true
			break
		}
	}
	if !replaced {
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Name < devices[j].Name })

	data, err := json.MarshalIndent(file{Devices: devices}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := managed.WriteFileAtomic(path, append(data, '\n')); err != nil {
		return err
	}
	// WriteFileAtomic defaults a NEW file to 0o644; the store is per-user state.
	return os.Chmod(path, 0o600)
}

func checkToken(field, v string) error {
	if !safeToken.MatchString(v) || v[0] == '-' {
		return fmt.Errorf("invalid %s %q: use letters, digits, '.', '_' or '-', not starting with '-'", field, v)
	}
	return nil
}

// Validate rejects values that could be misread by ssh as options or shell syntax.
func (d Device) Validate() error {
	if err := checkToken("name", d.Name); err != nil {
		return err
	}
	if err := checkToken("host", d.Host); err != nil {
		return err
	}
	if err := checkToken("user", d.User); err != nil {
		return err
	}
	if d.Port < 1 || d.Port > 65535 {
		return fmt.Errorf("invalid port %d: must be 1-65535", d.Port)
	}
	if d.Key != "" && !filepath.IsAbs(d.Key) {
		return fmt.Errorf("invalid key %q: must be an absolute path", d.Key)
	}
	return nil
}

// SSHArgs returns the ssh arguments for this device. With tty it asks for a
// terminal; without, it forbids interactive prompts. "--" always precedes the
// destination so it can never be parsed as an option.
func (d Device) SSHArgs(tty bool) []string {
	args := []string{"-p", strconv.Itoa(d.Port)}
	if d.Key != "" {
		args = append(args, "-i", d.Key)
	}
	args = append(args, "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15")
	if tty {
		args = append(args, "-t")
	} else {
		args = append(args, "-o", "BatchMode=yes")
	}
	return append(args, "--", d.User+"@"+d.Host)
}
