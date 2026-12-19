package ios

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseList(t *testing.T) {
	t.Run("returns iOS simulators with a short runtime and skips other platforms", func(t *testing.T) {
		out := []byte(`{"devices":{
			"com.apple.CoreSimulator.SimRuntime.iOS-27-2":[{"udid":"AAA","name":"iPhone 18 Pro","state":"Booted"}],
			"com.apple.CoreSimulator.SimRuntime.watchOS-12-0":[{"udid":"BBB","name":"Watch","state":"Shutdown"}]}}`)

		sims, err := parseList(out)

		require.NoError(t, err)
		assert.Equal(t, []Simulator{{UDID: "AAA", Name: "iPhone 18 Pro", Runtime: "27.2", State: "Booted"}}, sims)
	})
}

func TestInstances(t *testing.T) {
	t.Run("returns the UDID of every launchd_sim, including clones outside the default device set", func(t *testing.T) {
		cmds := []string{
			"launchd_sim /Users/x/Library/Developer/CoreSimulator/Devices/AB956DF0-D12A-48A3-B50E-8CECA0900118/data/var/run/launchd_bootstrap.plist",
			"launchd_sim /Users/x/Library/Developer/XCTestDevices/12797551-5A1A-477F-890A-F939C6FD58B8/data/var/run/launchd_bootstrap.plist",
			"SpringBoard",
		}

		assert.Equal(t, []string{"AB956DF0-D12A-48A3-B50E-8CECA0900118", "12797551-5A1A-477F-890A-F939C6FD58B8"}, instances(cmds))
	})
}
