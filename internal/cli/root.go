package cli

import (
	"sync"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/version"
	"github.com/spf13/cobra"
)

var defaultChecksOnce sync.Once

// NewRootCmd builds the top-level `zenify` command. Subcommands attach here.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "zenify",
		Short:         "zenify — bộ công cụ workspace dùng chung của team", //znf:allow-lang
		Version:       version.Current(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// A flag-parse error is a usage error → exit 2 (BadArgs), not 1.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return exitcode.New(exitcode.BadArgs, err)
	})
	var noColor bool
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable colored output")
	root.PersistentPreRun = func(_ *cobra.Command, _ []string) { ui.SetNoColor(noColor) }
	root.AddCommand(newVersionCmd())
	root.AddCommand(newUpdateCmd())
	defaultChecksOnce.Do(registerDefaultChecks)
	root.AddCommand(newDoctorCmd())
	root.AddCommand(newUpCmd())
	root.AddCommand(newEnsureCmd())
	root.AddCommand(newDownCmd())
	root.AddCommand(newWtCmd())
	root.AddCommand(newDBReadCmd())
	root.AddCommand(newDataCmd())
	root.AddCommand(newBrokerCmd())
	root.AddCommand(newRedisReadCmd())
	root.AddCommand(newCatalogCmd())
	root.AddCommand(newObsCmd())
	root.AddCommand(newEnvCmd())
	root.AddCommand(newGitGuardCmd())
	root.AddCommand(newSecretScanCmd())
	root.AddCommand(newGuardCmd())
	root.AddCommand(newNpmCmd())
	root.AddCommand(newSkillsCmd())
	root.AddCommand(newGateCmd())
	root.AddCommand(newUIVerifyCmd())
	root.AddCommand(newFigmaCmd())
	root.AddCommand(newHotfixCmd())
	root.AddCommand(newObserveCmd())
	root.AddCommand(newCostCmd())
	root.AddCommand(newTrackCmd())
	root.AddCommand(newReviewVerifyCmd())
	root.AddCommand(newReviewBundleCmd())
	root.AddCommand(newReviewerCmd())
	root.AddCommand(newReviewCodexCmd())
	root.AddCommand(newRouteLogCmd())
	root.AddCommand(newAnalyzeCmd())
	root.AddCommand(newDbPerfCmd())
	root.AddCommand(newStandardsCmd())
	root.AddCommand(newReleaseReportCmd())
	root.AddCommand(newSpecCmd())
	root.AddCommand(newReleaseNoteCmd())
	root.AddCommand(newConfigCmd())
	root.AddCommand(newFeatureCmd())
	root.AddCommand(newRulesCmd())
	root.AddCommand(newMigrateCmd())
	root.AddCommand(newDocsCmd())
	root.AddCommand(newVisualCmd())
	root.AddCommand(newE2eCmd())
	root.AddCommand(newHooksRunCmd())
	root.AddCommand(newPmCmd())
	root.AddCommand(newBrowserCmd())
	root.AddCommand(newAwaitCmd())
	root.AddCommand(newAgentCmd())
	root.AddCommand(newPlaneMCPCmd())
	root.AddCommand(newPlaneCmd())
	root.AddCommand(newInfraCmd())
	root.AddCommand(newModulesCmd())
	root.AddCommand(newModuleCmd())
	return root
}
