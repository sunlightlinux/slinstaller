package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEditions(t *testing.T) {
	if got := EditionNames(); !reflect.DeepEqual(got, []string{EditionMinimalServer, EditionServer, EditionKDEMinimal}) {
		t.Errorf("EditionNames = %v", got)
	}
	if e, ok := LookupEdition(""); !ok || e.Name != EditionMinimalServer {
		t.Errorf("the default edition = %q %v", e.Name, ok)
	}
	if _, ok := LookupEdition("gnome"); ok {
		t.Error("an unknown edition was found")
	}
	for _, e := range Editions {
		if e.Title == "" || e.Desc == "" {
			t.Errorf("%s has no title or description", e.Name)
		}
	}

	c := btrfsConfig()
	if c.UsesNetworkManager() || len(c.AllServices()) != 0 || len(c.EditionInfo().Packages) != 0 {
		t.Error("the default edition adds something")
	}
	c.Edition = "gnome"
	if c.EditionInfo().Name != EditionMinimalServer {
		t.Error("an unknown edition is not read as the default")
	}
	c.Edition = EditionServer
	if !strings.Contains(strings.Join(c.EditionInfo().Packages, " "), "linux-firmware") || c.UsesNetworkManager() {
		t.Errorf("server: %v", c.EditionInfo())
	}
	// The edition's services come first, then the config's, each once.
	c.Edition = EditionKDEMinimal
	// A laptop's Wi-Fi needs the regulatory database, or it stays on the
	// world domain (cfg80211: failed to load regulatory.db).
	if !slices.Contains(c.EditionInfo().Packages, "wireless-regdb") {
		t.Error("kde-minimal does not install wireless-regdb")
	}
	// Nothing in the list depends on kded6, and without it the volume
	// keys do nothing (plasma-pa's shortcuts are a kded module).
	if !slices.Contains(c.EditionInfo().Packages, "kf6-kded") {
		t.Error("kde-minimal does not install kf6-kded")
	}
	// io-tune is installed for the user to enable: its service stays off.
	for _, p := range []string{"kwalletmanager", "sunlight-desktop-sysctl", "io-tune"} {
		if !slices.Contains(c.EditionInfo().Packages, p) {
			t.Errorf("kde-minimal does not install %s", p)
		}
	}
	c.Services = []string{"docker", "sddm"}
	if got := c.AllServices(); !reflect.DeepEqual(got, []string{"polkitd", "sddm", "bluetoothd", "power-profiles-daemon", "docker"}) {
		t.Errorf("AllServices = %v", got)
	}
	if !c.UsesNetworkManager() || !c.EditionInfo().Desktop {
		t.Error("kde-minimal is not a desktop on NetworkManager")
	}
}

func TestEditionValidation(t *testing.T) {
	c := btrfsConfig()
	for _, ed := range EditionNames() {
		c.Edition = ed
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", ed, err)
		}
	}
	c.Edition = "gnome"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), `edition: "gnome" is not one of`) {
		t.Errorf("unknown edition: %v", err)
	}
	c.Edition = EditionKDEMinimal
	c.NetworkInterfaces = []*Interface{{Name: "eth0"}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "edition: kde-minimal runs NetworkManager") {
		t.Errorf("kde-minimal with networkInterfaces: %v", err)
	}
	c.Edition = EditionServer
	if err := c.Validate(); err != nil {
		t.Errorf("server with networkInterfaces: %v", err)
	}
}
