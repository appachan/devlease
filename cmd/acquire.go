package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/appachan/devlease/pkg/config"
	"github.com/appachan/devlease/pkg/device/ios"
	"github.com/appachan/devlease/pkg/lease"
	"github.com/appachan/devlease/pkg/owner"
)

type acquireResult struct {
	lease.Lease
	UDID   string `json:"udid,omitempty"`
	WDAURL string `json:"wda_url,omitempty"`
}

func init() {
	var platform, api, avd, udid, runtime string
	var wait time.Duration
	var wda bool
	c := &cobra.Command{
		Use:   "acquire",
		Short: "Lease one registered device. Boots a stopped one if fewer than max_running devices are running",
		Long: `Lease one device for your exclusive use and print the lease as JSON on stdout.

The device is picked from those registered in the config (see devlease device add)
that match --platform and the other filters. A running device that nobody has
leased is preferred. If there is none, a stopped device is booted, but only while
fewer devices than max_running in the config are running on this Mac. The count
includes devices that are not registered or were booted by hand. At the limit,
a device that devlease booted and nobody has leased is stopped to make room.

Pass the device to your tests with "serial" for Android, or "udid" and, with
--wda, "wda_url" for iOS. Which environment variables or options your tests read
them from is up to your test tool.

When you are done, return the device with devlease release <id>. If you forget,
the lease is reclaimed automatically when the calling Claude Code process exits
(or, if there is none, the terminal's shell session ends), or when lease_ttl
passes. Use devlease renew <id> to extend it.

If every matching device is leased, or max_running devices are already running, acquire
waits up to --wait and prints the reason on stderr. If --wait runs out, it exits
with an error.`,
		Example: `  devlease acquire --platform android --api 36 --wait 10m
  devlease acquire --platform ios --runtime 27.2 --wda`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if err := a.alloc.StopIdle(ctx); err != nil {
				return err
			}
			var candidates []string
			switch platform {
			case platformAndroid:
				for _, d := range a.cfg.Android.Devices {
					if config.MatchVersion(d.API, api) && (avd == "" || d.AVD == avd) {
						candidates = append(candidates, d.AVD)
					}
				}
			case platformIOS:
				for _, d := range a.cfg.IOS.Devices {
					if config.MatchVersion(d.Runtime, runtime) && (udid == "" || d.UDID == udid) {
						candidates = append(candidates, d.UDID)
					}
				}
				if wda && a.cfg.IOS.WDAXCTestRun == "" {
					return fmt.Errorf("WDA has not been built yet. Run devlease wda build first")
				}
			default:
				return fmt.Errorf("--platform must be android or ios")
			}
			o, err := owner.Find()
			if err != nil {
				return err
			}
			l, err := a.alloc.Acquire(ctx, lease.Request{Platform: platform, Candidates: candidates, Owner: o, Wait: wait})
			if err != nil {
				return err
			}
			res := acquireResult{Lease: l}
			if platform == platformAndroid {
				return printJSON(res)
			}
			res.UDID = l.DeviceID
			if wda {
				if res.Lease, err = a.startWDA(cmd, l); err != nil {
					// WDA が動かない貸し出しは使えないので返す
					_ = a.alloc.Release(ctx, l.ID)
					return err
				}
				res.WDAURL = ios.URL(res.WDAPort)
			}
			return printJSON(res)
		},
	}
	c.Flags().StringVar(&platform, "platform", "", "android or ios (required)")
	c.Flags().StringVar(&api, "api", "", `Android API level of the device (e.g. 36, 36.1, or a preview codename). "36" also matches 36.1`)
	c.Flags().StringVar(&avd, "avd", "", "Android AVD name")
	c.Flags().StringVar(&runtime, "runtime", "", `iOS runtime version (e.g. 27.2). "26" matches every 26.x`)
	c.Flags().StringVar(&udid, "udid", "", "iOS simulator UDID")
	c.Flags().DurationVar(&wait, "wait", 0, "how long to wait when no device is available (e.g. 10m); 0 fails immediately")
	c.Flags().BoolVar(&wda, "wda", false, "iOS only: start WebDriverAgent on the simulator and return its URL as wda_url")
	_ = c.MarkFlagRequired("platform")
	rootCmd.AddCommand(c)
}

func (a *app) startWDA(cmd *cobra.Command, l lease.Lease) (lease.Lease, error) {
	ctx := cmd.Context()
	r := a.cfg.IOS.WDAPortRange
	port, err := a.alloc.AssignWDAPort(ctx, l.ID, r[0], r[1])
	if err != nil {
		return l, err
	}
	pid, err := a.wda.Start(ctx, a.cfg.IOS.WDAXCTestRun, l.DeviceID, port)
	if err != nil {
		return l, err
	}
	if err := a.alloc.SetWDAPID(ctx, l.ID, pid); err != nil {
		ios.Stop(pid)
		return l, err
	}
	l.WDAPort, l.WDAPID = port, pid
	return l, nil
}
