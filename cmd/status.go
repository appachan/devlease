package cmd

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/appachan/devlease/pkg/lease"
)

type deviceStatus struct {
	Platform         string `json:"platform"`
	ID               string `json:"id"`
	API              string `json:"api,omitempty"`
	Runtime          string `json:"runtime,omitempty"`
	Running          bool   `json:"running"`
	Serial           string `json:"serial,omitempty"`
	LeaseID          string `json:"lease_id,omitempty"`
	BootedByDevlease bool   `json:"booted_by_devlease"`
}

type status struct {
	Devices []deviceStatus `json:"devices"`
	Leases  []lease.Lease  `json:"leases"`
}

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show registered devices and current leases as JSON",
		Long: `Print the state of every registered device as JSON: its API level (api) or
iOS runtime (runtime), whether it is running,
which lease holds it (lease_id), and whether devlease booted it (booted_by_devlease).
Also prints all current leases.

Before reading the state, it reclaims leases whose owner process has exited or
whose lease_ttl has passed, and stops devices that devlease booted and nobody has
leased for idle_timeout.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			// 回収と、借りられていない端末の停止を済ませてから、状態を読む
			if err := a.alloc.StopIdle(ctx); err != nil {
				return err
			}
			s, err := a.status(ctx)
			if err != nil {
				return err
			}
			return printJSON(s)
		},
	})
}

func (a *app) status(ctx context.Context) (status, error) {
	var s status
	st, err := a.alloc.Store.Read(ctx)
	if err != nil {
		return s, err
	}
	s.Leases = st.Leases
	if s.Leases == nil {
		s.Leases = []lease.Lease{}
	}
	registered := map[string][]deviceStatus{}
	for _, d := range a.cfg.Android.Devices {
		registered[platformAndroid] = append(registered[platformAndroid], deviceStatus{Platform: platformAndroid, ID: d.AVD, API: d.API})
	}
	for _, d := range a.cfg.IOS.Devices {
		registered[platformIOS] = append(registered[platformIOS], deviceStatus{Platform: platformIOS, ID: d.UDID, Runtime: d.Runtime})
	}
	for _, platform := range []string{platformAndroid, platformIOS} {
		running, err := a.alloc.Backends[platform].Running(ctx)
		if err != nil {
			return s, err
		}
		for _, d := range registered[platform] {
			d.BootedByDevlease = st.Devices[lease.DeviceKey(platform, d.ID)].BootedByDevlease
			d.Serial, d.Running = running[d.ID]
			if l, ok := st.LeaseOn(platform, d.ID); ok {
				d.LeaseID = l.ID
			}
			s.Devices = append(s.Devices, d)
		}
	}
	return s, nil
}
