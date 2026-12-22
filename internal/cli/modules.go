package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
	"github.com/spf13/cobra"
)

// modulesNow is the clock the expiry rule reads; tests replace it.
var modulesNow = time.Now

// maxSubjectsShown caps the files listed under one violation group.
const maxSubjectsShown = 20

// newModulesCmd builds `zenify modules` — the checks on a repo's module
// manifest (.github/modules.json). Exit 0 clean, 1 violations, 2 input error.
func newModulesCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "modules",
		Short: "kiểm tra module của repo theo .github/modules.json: check, plan, render", //znf:allow-lang
	}
	c.AddCommand(newModulesCheckCmd(), newModulesPlanCmd(), newModulesRenderCmd())
	return c
}

// inputErr marks an error as bad input (exit 2): a missing or unreadable
// manifest, a bad flag, a base ref git cannot resolve.
func inputErr(err error) error { return exitcode.New(exitcode.BadArgs, err) }

// modulesRepo resolves the repo to work on: --repo, or the current directory,
// moved up to the top of its git work tree.
func modulesRepo(flag string) (string, error) {
	dir := flag
	if dir == "" {
		dir = "."
	}
	root, err := modules.RepoRoot(gitx.ExecRunner(), dir)
	if err != nil {
		return "", inputErr(err)
	}
	return root, nil
}

// loadManifest reads the manifest, turning every failure into exit 2 with the
// command that fixes it.
func loadManifest(root string) (modules.Manifest, error) {
	m, err := modules.Load(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return modules.Manifest{}, inputErr(fmt.Errorf("%s does not exist in %s: register a module with `zenify module add <name> --include <glob> --lang <lang> --profile <profile>`, which creates it", modules.ManifestPath, root))
	case err != nil:
		return modules.Manifest{}, inputErr(err)
	}
	return m, nil
}

// printViolations prints the violations grouped by (message, fix): a hundred
// files under one directory become one block with one command.
func printViolations(u *ui.Writer, vs []modules.Violation) {
	for _, g := range modules.GroupViolations(vs) {
		if len(g.Subjects) == 1 {
			u.Step(ui.StatusFail, clean(g.Subjects[0])+": "+clean(g.Message), "")
		} else {
			u.Step(ui.StatusFail, clean(g.Message), fmt.Sprintf("(%d)", len(g.Subjects)))
			for i, s := range g.Subjects {
				if i == maxSubjectsShown {
					u.Note(fmt.Sprintf("... and %d more", len(g.Subjects)-maxSubjectsShown))
					break
				}
				u.Note(clean(s))
			}
		}
		u.Note("fix: " + clean(g.Fix))
	}
}

// clean replaces control characters, so a file name cannot start a new log
// line or a CI workflow command.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, s)
}

func newModulesCheckCmd() *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:   "check",
		Short: "kiểm tra mọi file code thuộc đúng một module, và module đủ điều kiện (exit 1 nếu vi phạm)", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := modulesRepo(repo)
			if err != nil {
				return err
			}
			m, err := loadManifest(root)
			if err != nil {
				return err
			}
			tracked, untracked, err := modules.ListFiles(gitx.ExecRunner(), root)
			if err != nil {
				return inputErr(err)
			}
			files := append(append([]string{}, tracked...), untracked...)
			vs := modules.Check(modules.CheckInput{Repo: root, Manifest: m, Files: files, Untracked: untracked, Provider: profileProvider, Now: modulesNow(), FixRepo: repo})
			if len(vs) > 0 {
				printViolations(uiOut(cmd), vs)
				return exitcode.New(exitcode.Fail, fmt.Errorf("modules check: %d violation(s)", len(vs)))
			}
			uiOut(cmd).Step(ui.StatusOK, "modules check: clean", fmt.Sprintf("%d module(s), %d file(s)", len(m.Modules), len(files)))
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "thư mục repo cần kiểm (mặc định: thư mục hiện tại)") //znf:allow-lang
	return c
}

func newModulesPlanCmd() *cobra.Command {
	var repo, base string
	var asJSON bool
	c := &cobra.Command{
		Use:   "plan",
		Short: "liệt kê module bị chạm so với base, kèm lệnh đã resolve (--json cho CI)", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if base == "" {
				return inputErr(errors.New("--base <ref> is required: the ref to diff against, for example origin/main"))
			}
			root, err := modulesRepo(repo)
			if err != nil {
				return err
			}
			m, err := loadManifest(root)
			if err != nil {
				return err
			}
			changed, err := modules.ChangedFiles(gitx.ExecRunner(), root, base)
			if err != nil {
				return inputErr(err)
			}
			res, vs := modules.Plan(m, profileProvider, changed, modulesNow())
			if len(vs) > 0 {
				printViolations(uiErr(cmd), vs) // stdout carries only the plan, CI parses it

				return exitcode.New(exitcode.Fail, fmt.Errorf("modules plan: the manifest has %d violation(s); run `zenify modules check`", len(vs)))
			}
			res.Base = base
			if asJSON {
				b, err := json.Marshal(res)
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			printPlan(cmd, res, len(changed))
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "thư mục repo (mặc định: thư mục hiện tại)")              //znf:allow-lang
	c.Flags().StringVar(&base, "base", "", "ref để so, ví dụ origin/main (bắt buộc)")                //znf:allow-lang
	c.Flags().BoolVar(&asJSON, "json", false, "in JSON một dòng trên stdout, đúng định dạng CI đọc") //znf:allow-lang
	return c
}

func printPlan(cmd *cobra.Command, res modules.PlanResult, changed int) {
	u := uiOut(cmd)
	switch {
	case res.All:
		u.Step(ui.StatusOK, "modules plan: every module is touched", res.AllReason+" changed")
	case len(res.Modules) == 0:
		u.Step(ui.StatusOK, "modules plan: no module touched", fmt.Sprintf("%d changed file(s) vs %s", changed, res.Base))
		return
	default:
		u.Step(ui.StatusOK, fmt.Sprintf("modules plan: %d module(s) touched", len(res.Modules)), fmt.Sprintf("%d changed file(s) vs %s", changed, res.Base))
	}
	for _, m := range res.Modules {
		var steps []string
		for _, s := range m.Steps {
			steps = append(steps, s.Name)
		}
		u.Note(fmt.Sprintf("%s  %s  (%s)  steps: %s", m.Name, m.Profile, m.Reason, strings.Join(steps, ", ")))
	}
}

func newModulesRenderCmd() *cobra.Command {
	var repo string
	c := &cobra.Command{
		Use:   "render",
		Short: "sinh lại file config của các module từ profile + exceptions", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := modulesRepo(repo)
			if err != nil {
				return err
			}
			m, err := loadManifest(root)
			if err != nil {
				return err
			}
			vs := modules.ValidateManifest(m, profileProvider, modulesNow())
			files, rvs := modules.RenderFiles(m, profileProvider)
			if vs = append(vs, rvs...); len(vs) > 0 {
				printViolations(uiOut(cmd), vs)
				return exitcode.New(exitcode.Fail, fmt.Errorf("modules render: the manifest has %d violation(s); nothing was written", len(vs)))
			}
			written, err := modules.WriteRendered(root, files)
			if err != nil {
				return inputErr(err)
			}
			u := uiOut(cmd)
			for _, w := range written {
				u.Step(ui.StatusOK, "wrote "+w, "")
			}
			u.Step(ui.StatusOK, "modules render", fmt.Sprintf("%d file(s) rendered, %d written, %d already up to date", len(files), len(written), len(files)-len(written)))
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "thư mục repo (mặc định: thư mục hiện tại)") //znf:allow-lang
	return c
}
