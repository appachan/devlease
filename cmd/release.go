package cmd

import (
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "release <lease_id>",
		Short: "Return a leased device. Also stops WebDriverAgent if acquire --wda started it",
		Long: `Return the device held by <lease_id> (the "id" field printed by acquire) so other
sessions can lease it, and print {"released": "<lease_id>"} as JSON.

A device that devlease booted is stopped after nobody leases it for idle_timeout.
Devices booted outside devlease are never stopped.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			if err := a.alloc.Release(cmd.Context(), args[0]); err != nil {
				return err
			}
			if err := a.alloc.StopIdle(cmd.Context()); err != nil {
				return err
			}
			return printJSON(map[string]string{"released": args[0]})
		},
	})
}
