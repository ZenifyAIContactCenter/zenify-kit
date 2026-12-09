package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
	"github.com/spf13/cobra"
)

var moduleNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// newModuleCmd builds `zenify module` — one module of the manifest. `add`
// registers a module that already exists in the repo; `new` scaffolds a strict
// one that does not.
func newModuleCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "module",
		Short: "quản lý từng module trong .github/modules.json", //znf:allow-lang
	}
	c.AddCommand(newModuleAddCmd())
	c.AddCommand(newModuleNewCmd())
	return c
}

func newModuleAddCmd() *cobra.Command {
	var repo, lang, profile, runtime, lockfile string
	var include []string
	c := &cobra.Command{
		Use:   "add <name>",
		Short: "đăng ký một module có sẵn vào .github/modules.json", //znf:allow-lang
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return inputErr(fmt.Errorf("module add takes exactly one <name>, got %d", len(args)))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			mod := modules.Module{Name: args[0], Include: include, Lang: lang, Profile: profile, Runtime: runtime, Lockfile: lockfile}
			if err := validateNewModule(mod); err != nil {
				return inputErr(err)
			}
			root, err := modulesRepo(repo)
			if err != nil {
				return err
			}
			m, err := modules.Load(root)
			switch {
			case errors.Is(err, os.ErrNotExist):
				m = modules.Manifest{Version: modules.SchemaVersion}
			case err != nil:
				return inputErr(err)
			}
			for _, existing := range m.Modules {
				if existing.Name == mod.Name {
					return inputErr(fmt.Errorf("module %q is already registered in %s: edit it there, or pick another name", mod.Name, modules.ManifestPath))
				}
			}
			m.Modules = append(m.Modules, mod)
			out, err := modules.Marshal(m)
			if err != nil {
				return err
			}
			full := filepath.Join(root, filepath.FromSlash(modules.ManifestPath))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // G301 -- .github is a tracked repo directory, not private
				return err
			}
			if err := os.WriteFile(full, out, 0o644); err != nil { //nolint:gosec // G306 -- the manifest is tracked in git, world-readable like any repo file
				return err
			}
			u := uiOut(cmd)
			u.Step(ui.StatusOK, "registered module "+mod.Name, modules.ManifestPath)
			u.Note("next: zenify modules check")
			return nil
		},
	}
	c.Flags().StringVar(&repo, "repo", "", "thư mục repo (mặc định: thư mục hiện tại)")                                            //znf:allow-lang
	c.Flags().StringArrayVar(&include, "include", nil, "glob file thuộc module, tính từ gốc repo; lặp cờ để thêm glob (bắt buộc)") //znf:allow-lang
	c.Flags().StringVar(&lang, "lang", "", "ngôn ngữ của module, ví dụ python, typescript, go, shell (bắt buộc)")                  //znf:allow-lang
	c.Flags().StringVar(&profile, "profile", "", "profile của kit, ví dụ python-strict hoặc python-ratchet (bắt buộc)")            //znf:allow-lang
	c.Flags().StringVar(&lockfile, "lockfile", "", "lockfile của module, tính từ gốc repo (bắt buộc trừ module shell)")            //znf:allow-lang
	c.Flags().StringVar(&runtime, "runtime", "", "phiên bản runtime CI dựng cho module, ví dụ 3.12")                               //znf:allow-lang
	return c
}

// validateNewModule rejects the input `module add` cannot register: it checks
// shape and the profile, not the repo's files (that is `modules check`).
func validateNewModule(mod modules.Module) error {
	switch {
	case !moduleNameRE.MatchString(mod.Name):
		return fmt.Errorf("module name %q must match %s", mod.Name, moduleNameRE)
	case len(mod.Include) == 0:
		return fmt.Errorf("--include <glob> is required, for example --include '%s/**'", mod.Name)
	case mod.Lang == "":
		return fmt.Errorf("--lang is required, for example --lang python")
	case mod.Profile == "":
		return fmt.Errorf("--profile is required, one of: %s", strings.Join(profileProvider.Names(), ", "))
	}
	for _, g := range mod.Include {
		if err := modules.ValidateGlob(g); err != nil {
			return err
		}
	}
	if !profileProvider.Has(mod.Profile) {
		return fmt.Errorf("profile %q does not exist, known profiles: %s; a new language needs a PR to zenify-kit that adds its profile", mod.Profile, strings.Join(profileProvider.Names(), ", "))
	}
	if pl, _, ok := modules.SplitProfile(mod.Profile); ok && pl != mod.Lang {
		return fmt.Errorf("profile %q is for %s but --lang is %q", mod.Profile, pl, mod.Lang)
	}
	return nil
}
