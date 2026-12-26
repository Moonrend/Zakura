package docker

import "testing"

func TestParseSelfContainerID(t *testing.T) {
	id := "839ee8305e0dbf9f04296fad354e01cc40b6e1f5d4e816f5ba87558e466fb5d5"
	other := "1111111111111111111111111111111111111111111111111111111111111111"
	line := func(id, file string) string {
		return "1051 1039 0:38 /docker/containers/" + id + "/" + file + " /etc/" + file + " rw,noatime - btrfs /dev/vdb1 rw\n"
	}
	cases := []struct {
		name, mountinfo, want string
	}{
		{"docker default", line(id, "hostname") + line(id, "hosts") + line(id, "resolv.conf"), id},
		{"var lib docker", "1 0 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n", id},
		{"not a container", "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n", ""},
		{"ambiguous", line(id, "hostname") + line(other, "hosts"), ""},
		{"unrelated destination", "1 0 8:1 /var/lib/docker/containers/" + id + "/hostname /mnt/hostname rw - ext4 /dev/sda1 rw\n", ""},
	}
	for _, c := range cases {
		if got := parseSelfContainerID(c.mountinfo); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
