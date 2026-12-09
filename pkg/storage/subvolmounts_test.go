package storage

import "testing"

func TestSubvolumeMounts(t *testing.T) {
	p := &Plan{Parts: []Partition{
		{Mountpoint: "/boot/efi"},
		{Mountpoint: "/", Subvolumes: []Subvolume{{"@", "/"}, {"/@boot", "/boot"}, {"@snap", ""}}},
	}}
	got := p.SubvolumeMounts()
	if len(got) != 2 || got["@"] != "/" || got["@boot"] != "/boot" {
		t.Errorf("SubvolumeMounts = %v", got)
	}
}
