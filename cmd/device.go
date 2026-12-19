package cmd

import (
	"context"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/appachan/devlease/pkg/config"
	"github.com/appachan/devlease/pkg/device/android"
)

type candidate struct {
	Platform string `json:"platform"`
	AVD      string `json:"avd,omitempty"`
	API      string `json:"api,omitempty"`
	UDID     string `json:"udid,omitempty"`
	Name     string `json:"name,omitempty"`
	Runtime  string `json:"runtime,omitempty"`
}

func init() {
	c := &cobra.Command{
		Use:   "device",
		Short: "Manage which devices devlease may lease (the devices registered in the config)",
	}
	c.AddCommand(&cobra.Command{
		Use:   "candidates",
		Short: "List AVDs and iOS simulators on this Mac that are not registered yet, as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			all, err := a.candidates(cmd.Context())
			if err != nil {
				return err
			}
			res := []candidate{}
			for _, c := range all {
				if !a.registered(c) {
					res = append(res, c)
				}
			}
			return printJSON(res)
		},
	})
	var avd, udid string
	add := &cobra.Command{
		Use:     "add",
		Short:   "Register an AVD or iOS simulator so acquire can lease it. The API level or iOS runtime is detected automatically",
		Example: "  devlease device add --avd E2E_API36\n  devlease device add --udid 12797551-...",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return editConfig(cmd, func(a *app) (any, error) {
				all, err := a.candidates(cmd.Context())
				if err != nil {
					return nil, err
				}
				i := slices.IndexFunc(all, func(c candidate) bool {
					return (avd != "" && c.AVD == avd) || (udid != "" && c.UDID == udid)
				})
				if i < 0 {
					return nil, fmt.Errorf("no such AVD or simulator. Run devlease device candidates to see the names you can register")
				}
				c := all[i]
				if a.registered(c) {
					return nil, fmt.Errorf("this device is already registered")
				}
				if c.Platform == platformAndroid {
					a.cfg.Android.Devices = append(a.cfg.Android.Devices, config.AndroidDevice{AVD: c.AVD, API: c.API})
				} else {
					a.cfg.IOS.Devices = append(a.cfg.IOS.Devices, config.IOSDevice{UDID: c.UDID, Runtime: c.Runtime})
				}
				return c, nil
			})
		},
	}
	remove := &cobra.Command{
		Use:     "remove",
		Short:   "Unregister a device. Refuses while the device is leased",
		Example: "  devlease device remove --avd E2E_API36",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return editConfig(cmd, func(a *app) (any, error) {
				st, err := a.alloc.Store.Read(cmd.Context())
				if err != nil {
					return nil, err
				}
				platform, id := platformAndroid, avd
				if udid != "" {
					platform, id = platformIOS, udid
				}
				if _, leased := st.LeaseOn(platform, id); leased {
					return nil, fmt.Errorf("cannot unregister a leased device. Run devlease status to see who holds the lease")
				}
				na, ni := len(a.cfg.Android.Devices), len(a.cfg.IOS.Devices)
				a.cfg.Android.Devices = slices.DeleteFunc(a.cfg.Android.Devices, func(d config.AndroidDevice) bool { return d.AVD == avd })
				a.cfg.IOS.Devices = slices.DeleteFunc(a.cfg.IOS.Devices, func(d config.IOSDevice) bool { return d.UDID == udid })
				if na == len(a.cfg.Android.Devices) && ni == len(a.cfg.IOS.Devices) {
					return nil, fmt.Errorf("this device is not registered")
				}
				return map[string]string{"removed": id}, nil
			})
		},
	}
	for _, sub := range []*cobra.Command{add, remove} {
		sub.Flags().StringVar(&avd, "avd", "", "Android AVD name")
		sub.Flags().StringVar(&udid, "udid", "", "iOS simulator UDID")
		sub.MarkFlagsOneRequired("avd", "udid")
		sub.MarkFlagsMutuallyExclusive("avd", "udid")
		c.AddCommand(sub)
	}
	rootCmd.AddCommand(c)
}

// editConfig は、設定をロックの中で読み直して fn で書き換え、保存できてから fn が返した値を JSON で出す。
func editConfig(cmd *cobra.Command, fn func(a *app) (any, error)) error {
	a, err := newApp()
	if err != nil {
		return err
	}
	var res any
	if err := config.Update(cmd.Context(), a.cfgPath, func(cfg *config.Config) error {
		a.cfg = *cfg
		if res, err = fn(a); err != nil {
			return err
		}
		*cfg = a.cfg
		return nil
	}); err != nil {
		return err
	}
	return printJSON(res)
}

func (a *app) candidates(ctx context.Context) ([]candidate, error) {
	avds, err := android.ListAVDs(a.avdHome)
	if err != nil {
		return nil, err
	}
	var res []candidate
	for _, v := range avds {
		res = append(res, candidate{Platform: platformAndroid, AVD: v.Name, API: v.API})
	}
	sims, err := a.ios.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sims {
		res = append(res, candidate{Platform: platformIOS, UDID: s.UDID, Name: s.Name, Runtime: s.Runtime})
	}
	return res, nil
}

func (a *app) registered(c candidate) bool {
	if c.Platform == platformAndroid {
		return slices.ContainsFunc(a.cfg.Android.Devices, func(d config.AndroidDevice) bool { return d.AVD == c.AVD })
	}
	return slices.ContainsFunc(a.cfg.IOS.Devices, func(d config.IOSDevice) bool { return d.UDID == c.UDID })
}
