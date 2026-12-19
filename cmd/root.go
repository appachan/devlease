// Package cmd は devlease のサブコマンドを、1 ファイル 1 コマンドで置く。
package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	cobradocs "github.com/suzuki-shunsuke/cobra-util/docs"

	"github.com/appachan/devlease/docs"
)

const name = "devlease"

// docsHint は、AI エージェントに docs コマンドの存在を知らせる文。--help、エラー、--version で出す。
var docsHint = (&cobradocs.Command{FS: docs.FS, Name: name}).Hint()

var rootCmd = &cobra.Command{
	Use:   name,
	Short: "Lease Android emulators and iOS simulators to multiple sessions on one Mac",
	Long: `devlease lets several sessions (such as Claude Code sessions) on the same Mac share
Android emulators and iOS simulators without getting in each other's way.

Each session leases a device with devlease acquire, uses it exclusively, and returns
it with devlease release. To keep the Mac from running out of memory, devlease
boots a stopped device only while fewer than max_running devices are running.

` + docsHint,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute は devlease を実行し、終了コードを返す。
func Execute(version string) int {
	rootCmd.Version = version
	rootCmd.SetVersionTemplate("{{.Version}}\n")
	cobradocs.With(rootCmd, docs.FS)

	err := rootCmd.Execute()
	if f := rootCmd.Flags().Lookup("version"); f != nil && f.Changed {
		// エージェントが最初に叩くのは --version だけのことが多いので、ここでも docs を知らせる
		fmt.Fprintln(os.Stderr, docsHint)
	}
	if err == nil {
		return 0
	}
	fmt.Fprintf(os.Stderr, "error: %v\n%s\n", err, docsHint)
	var coder interface{ ExitCode() int }
	if errors.As(err, &coder) {
		return coder.ExitCode()
	}
	return 1
}
