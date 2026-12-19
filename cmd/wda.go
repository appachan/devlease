package cmd

import (
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/appachan/devlease/pkg/config"
)

func init() {
	c := &cobra.Command{
		Use:   "wda",
		Short: "Manage WebDriverAgent (WDA) for iOS simulators",
	}
	c.AddCommand(&cobra.Command{
		Use:   "build",
		Short: "Build WDA once and save the path of the .xctestrun file that acquire --wda uses",
		Long: `Build the WDA project at ios.wda_project in the config with xcodebuild build-for-testing,
then write the path of the resulting .xctestrun file to the config as ios.wda_xctestrun.
This takes a few minutes.

Run it once before the first acquire --wda. Rebuild only after updating WDA.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return editConfig(cmd, func(a *app) (any, error) {
				project, err := config.ExpandHome(a.cfg.IOS.WDAProject)
				if err != nil {
					return nil, err
				}
				xctestrun, err := a.wda.Build(cmd.Context(), project, filepath.Join(a.stateDir, "wda"))
				if err != nil {
					return nil, err
				}
				a.cfg.IOS.WDAXCTestRun = xctestrun
				return map[string]string{"wda_xctestrun": xctestrun}, nil
			})
		},
	})
	rootCmd.AddCommand(c)
}
