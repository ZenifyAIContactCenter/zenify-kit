package cli

import "github.com/spf13/cobra"

// newModuleCmd builds `zenify module` — one module of .github/modules.json.
// `new` scaffolds a strict module that does not exist yet.
func newModuleCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "module",
		Short: "quản lý từng module trong .github/modules.json", //znf:allow-lang
	}
	c.AddCommand(newModuleNewCmd())
	return c
}
