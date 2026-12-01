package roomnet

import (
	"testing"

	"github.com/xzcode/network-core-ex/pkg/engine"
)

func TestConfigureRoomNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, platform, game, profile, room, discovery string
	}{
		{"Windows custom unicast", "windows", "custom", "", "10.160.0.0/24", ""},
		{"Windows CS unicast", "windows", "cs16", "", "10.160.0.0/24", ""},
		{"Windows Warcraft profile", "windows", "warcraft3", "warcraft3-directed-v1", "", "10.160.0.0/24"},
		{"Linux Warcraft profile", "linux", "warcraft3", "warcraft3-directed-v1", "", "10.160.0.0/24"},
		{"Linux unicast unchanged", "linux", "custom", "", "", ""},
		{"macOS unchanged", "darwin", "custom", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c engine.Config
			s := Snapshot{LocalIP: "10.160.0.2", GameID: tc.game, DiscoveryProfile: tc.profile}
			if err := configureRoomNetwork(&c, s, tc.platform); err != nil {
				t.Fatal(err)
			}
			if c.WindowsRoomCIDR != tc.room || c.NetworkCIDR != tc.discovery {
				t.Fatalf("unexpected network: %+v", c)
			}
			if tc.discovery == "" && len(c.Discovery.Rules) != 0 {
				t.Fatal("unicast enabled discovery")
			}
			if tc.discovery != "" && (len(c.Discovery.Rules) != 1 || c.Discovery.Rules[0].Destination != "10.160.0.255" || c.Discovery.Rules[0].Port != 6112) {
				t.Fatal("invalid discovery")
			}
		})
	}
	for _, s := range []Snapshot{
		{LocalIP: "192.168.0.1", GameID: "custom"},
		{LocalIP: "10.160.0.255", GameID: "custom"},
		{LocalIP: "10.160.0.1", GameID: "custom", DiscoveryProfile: "warcraft3-directed-v1"},
	} {
		var c engine.Config
		if err := configureRoomNetwork(&c, s, "windows"); err == nil {
			t.Fatal("invalid room accepted")
		}
	}
}
