package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/wt"
	"github.com/spf13/cobra"
)

// exitChecksUndeclared is the exit code of `wt checks` when the repo declares no "checks": the caller
// falls back to guessing. 0 with empty stdout means declared, but none covers the changed files.
const exitChecksUndeclared = exitcode.Cancelled

// changedFiles lists the paths changed since base (added, modified, deleted, type-changed; a rename counts as delete plus add) plus
// untracked files, repo-root-relative with slashes. dir must be the repo root: ls-files prints cwd-relative paths.
func changedFiles(r gitx.Runner, dir, base string) ([]string, error) {
	mb, err := r.Run(dir, "merge-base", base, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("wt checks: no merge-base of %s and HEAD: %w", base, err)
	}
	var out []string
	for _, args := range [][]string{
		{"-c", "core.quotePath=false", "diff", "--no-renames", "--name-only", "--diff-filter=ACMRDT", strings.TrimSpace(string(mb))},
		{"-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard"},
	} {
		b, err := r.Run(dir, args...)
		if err != nil {
			return nil, fmt.Errorf("wt checks: git %s: %w", args[2], err)
		}
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, l)
			}
		}
	}
	return out, nil
}

// printWtChecks writes one "<name>\t<run>" line per declared check that covers files (all of them with all).
func printWtChecks(cfg *wt.Config, files []string, all bool, w io.Writer) error {
	if cfg.ChecksErr != "" {
		return fmt.Errorf("wt checks: .claude/worktree.json: %s", cfg.ChecksErr)
	}
	if len(cfg.Checks) == 0 {
		return exitcode.New(exitChecksUndeclared, fmt.Errorf("wt checks: this repo declares no checks in .claude/worktree.json"))
	}
	for _, ck := range cfg.Checks {
		if all || ck.Applies(files) {
			_, _ = fmt.Fprintf(w, "%s\t%s\n", ck.Name, ck.Run)
		}
	}
	return nil
}

func newWtChecksCmd() *cobra.Command {
	var base string
	var all bool
	c := &cobra.Command{
		Use:   "checks",
		Short: "In lệnh lint/test/type mà repo khai trong worktree.json và áp cho các file đã đổi", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			root, err := repoRoot()
			if err != nil {
				return err
			}
			cfg, err := wt.Load(root)
			if errors.Is(err, os.ErrNotExist) {
				return exitcode.New(exitChecksUndeclared, err)
			}
			if err != nil {
				return err
			}
			// Undeclared or broken is answered before any git call: a missing base ref must not turn exit 3 into 1.
			if err := printWtChecks(cfg, nil, true, io.Discard); err != nil {
				return err
			}
			var files []string
			if !all {
				if base == "" {
					base = resolveWtBase(gitx.ExecRunner(), cwd, func(string) (*wt.Config, error) { return cfg, nil }, cmd.ErrOrStderr())
				}
				if files, err = changedFiles(gitx.ExecRunner(), root, base); err != nil {
					return err
				}
			}
			return printWtChecks(cfg, files, all, cmd.OutOrStdout())
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	c.Flags().StringVar(&base, "base", "", "ref to diff against (default: `zenify wt base`)")
	c.Flags().BoolVar(&all, "all", false, "print every declared check, ignoring the changed files")
	return c
}
