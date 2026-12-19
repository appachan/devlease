package cmd

import (
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "renew <lease_id>",
		Short: "Extend a lease so that it expires lease_ttl from now",
		Long: `Extend the lease <lease_id> (the "id" field printed by acquire) so that it expires
lease_ttl from now, and print the updated lease as JSON. Use it when you need a
device for longer than lease_ttl.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			l, err := a.alloc.Renew(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return printJSON(l)
		},
	})
}
