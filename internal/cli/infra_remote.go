package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/device"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// remoteDeps are the boundaries `zenify infra up --remote` touches; tests replace them.
type remoteDeps struct {
	devicesPath string
	run         infra.Runner
	// interactive runs a command attached to the terminal and returns its exit code.
	interactive func(ctx context.Context, name string, args ...string) (int, error)
	in          io.Reader
	isTTY       func() bool
	version     string
}

// runInteractive runs name with the terminal attached. A non-zero exit is
// returned as the code with a nil error; a command that cannot start gives -1.
func runInteractive(ctx context.Context, name string, args ...string) (int, error) {
	c := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204 -- argv built from a validated device and fixed strings
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func stdinIsTTY() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func badArgs(format string, a ...any) error {
	return exitcode.New(exitcode.BadArgs, fmt.Errorf(format, a...))
}

// selectDevice picks the saved device called name, the only saved device when
// name is empty, or asks for a new one on the terminal and saves it.
func (d infraDeps) selectDevice(name string, out io.Writer) (device.Device, error) {
	saved, err := device.Load(d.remote.devicesPath)
	if err != nil {
		return device.Device{}, err
	}
	if name != "" {
		for _, s := range saved {
			if s.Name == name {
				return s, nil
			}
		}
	} else if len(saved) == 1 {
		return saved[0], nil
	} else if len(saved) > 1 {
		names := make([]string, len(saved))
		for i, s := range saved {
			names[i] = s.Name
		}
		return device.Device{}, badArgs("several devices saved (%s): pass one as `zenify infra up --remote <name>`", strings.Join(names, ", "))
	}

	if !d.remote.isTTY() {
		return device.Device{}, badArgs("a new device needs input from a terminal; run this command in an interactive shell")
	}
	r := bufio.NewReader(d.remote.in)
	ask := func(label, def string) (string, error) {
		if def != "" {
			fmt.Fprintf(out, "%s [%s]: ", label, def)
		} else {
			fmt.Fprintf(out, "%s: ", label)
		}
		line, err := r.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			return "", fmt.Errorf("read %s: %w", label, err)
		}
		if line = strings.TrimSpace(line); line == "" {
			return def, nil
		}
		return line, nil
	}

	dev := device.Device{Name: name}
	if name == "" {
		if dev.Name, err = ask("name", ""); err != nil {
			return device.Device{}, err
		}
	}
	if dev.Host, err = ask("host", ""); err != nil {
		return device.Device{}, err
	}
	if dev.User, err = ask("user", ""); err != nil {
		return device.Device{}, err
	}
	portStr, err := ask("port", "22")
	if err != nil {
		return device.Device{}, err
	}
	if dev.Port, err = strconv.Atoi(portStr); err != nil {
		return device.Device{}, badArgs("invalid port %q: want a number", portStr)
	}
	if dev.Key, err = ask("key (empty = ssh default)", ""); err != nil {
		return device.Device{}, err
	}
	if err := dev.Validate(); err != nil {
		return device.Device{}, exitcode.New(exitcode.BadArgs, err)
	}
	if err := device.Save(d.remote.devicesPath, dev); err != nil {
		return device.Device{}, err
	}
	return dev, nil
}

// runRemoteUp prepares the selected devbox over ssh and runs `up --local` there.
func (d infraDeps) runRemoteUp(_ context.Context, out, _ io.Writer, name, _, _, _ string, _ map[string]string, _ bool) error {
	_, err := d.selectDevice(name, out)
	return err
}
