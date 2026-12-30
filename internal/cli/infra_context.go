package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

// The targets of `infra env` and `infra logs`.
const (
	targetLocal   = "local"
	targetStaging = "staging"
)

// infraContextFile is the file under the zenify home holding the saved target.
const infraContextFile = "infra-context"

// zenifyDir is the zenify home of these deps.
func (d infraDeps) zenifyDir() string { return zenifyHome(d.getenv, d.home) }

// readInfraContext returns the saved target; no file means local.
func readInfraContext(home string) (string, error) {
	path := filepath.Join(home, infraContextFile)
	raw, err := os.ReadFile(path) //nolint:gosec // G304 -- fixed name under the zenify home
	if errors.Is(err, os.ErrNotExist) {
		return targetLocal, nil
	}
	if err != nil {
		return "", exitcode.New(exitcode.Fail, fmt.Errorf("read infra context: %w", err))
	}
	v := strings.TrimSpace(string(raw))
	if v != targetLocal && v != targetStaging {
		return "", exitcode.New(exitcode.BadArgs, fmt.Errorf("%s holds %q, want %s or %s: run zenify infra context local|staging", path, v, targetLocal, targetStaging))
	}
	return v, nil
}

// resolveTarget picks where env and logs run: --local or --stg, else the
// saved context in home, else local.
func resolveTarget(local, stg bool, home string) (string, error) {
	switch {
	case local && stg:
		return "", exitcode.New(exitcode.BadArgs, errors.New("--local and --stg cannot be used together"))
	case local:
		return targetLocal, nil
	case stg:
		return targetStaging, nil
	}
	return readInfraContext(home)
}

// checkTargetFlags rejects flags the target does not take: stgOnly at the
// local target, --slug at staging. It prints the staging notice.
func checkTargetFlags(cmd *cobra.Command, target string, stgOnly ...string) error {
	if target == targetStaging {
		if cmd.Flags().Changed("slug") {
			return exitcode.New(exitcode.BadArgs, errors.New("--slug is local only"))
		}
		fmt.Fprintln(cmd.ErrOrStderr(), "context: staging")
		return nil
	}
	for _, f := range stgOnly {
		if cmd.Flags().Changed(f) {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("--%s needs the staging context", f))
		}
	}
	return nil
}

// targetFor resolves the target of cmd from its --local and --stg flags and
// checks its flags against it.
func (d infraDeps) targetFor(cmd *cobra.Command, local, stg bool, stgOnly ...string) (string, error) {
	target, err := resolveTarget(local, stg, d.zenifyDir())
	if err != nil {
		return "", err
	}
	if err := checkTargetFlags(cmd, target, stgOnly...); err != nil {
		return "", err
	}
	return target, nil
}

func (d infraDeps) contextCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "context [local|staging]",
		Short: "In hoặc đặt nơi chạy infra env, ui và logs (local hoặc staging)", //znf:allow-lang
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home := d.zenifyDir()
			if len(args) == 0 {
				v, err := readInfraContext(home)
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), v)
				return nil
			}
			return writeInfraContext(cmd.OutOrStdout(), home, args[0])
		},
	}
}

func writeInfraContext(out io.Writer, home, v string) error {
	if v != targetLocal && v != targetStaging {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("unknown context %q: want %s or %s", v, targetLocal, targetStaging))
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return failStep("context", err)
	}
	path := filepath.Join(home, infraContextFile)
	if err := os.WriteFile(path, []byte(v+"\n"), 0o600); err != nil {
		return failStep("context", err)
	}
	// WriteFile keeps the mode of a file that already exists
	if err := os.Chmod(path, 0o600); err != nil {
		return failStep("context", err)
	}
	fmt.Fprintf(out, "context: %s\n", v)
	return nil
}
