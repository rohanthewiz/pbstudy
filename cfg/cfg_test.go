package cfg

import (
	"path/filepath"
	"testing"
)

// TestCheckDirsDisjoint guards the one misconfiguration that can destroy the
// data this app exists to protect: the live, unlocked, append-only databases
// ending up under a sync daemon's watch.
func TestCheckDirsDisjoint(t *testing.T) {
	cases := []struct {
		name       string
		data, sync string
		wantErr    bool
	}{
		{"separate trees", "/home/x/.pbstudy", "/home/x/iCloud/pbstudy", false},
		{"same dir", "/home/x/.pbstudy", "/home/x/.pbstudy", true},
		{"sync inside data", "/home/x/.pbstudy", "/home/x/.pbstudy/sync", true},
		{"data inside sync", "/home/x/iCloud/pb/data", "/home/x/iCloud/pb", true},
		// The check compares whole path segments, so a directory whose name
		// merely begins with the other's is not nested.
		{"shared prefix only", "/home/x/pbstudy", "/home/x/pbstudy-sync", false},
		{"trailing slash", "/home/x/.pbstudy/", "/home/x/sync/", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkDirsDisjoint(filepath.FromSlash(c.data), filepath.FromSlash(c.sync))
			if (err != nil) != c.wantErr {
				t.Errorf("checkDirsDisjoint(%q, %q) error = %v, wantErr %v",
					c.data, c.sync, err, c.wantErr)
			}
		})
	}
}

// TestSyncBackupsDir pins where snapshots land — the one place a database file
// is allowed inside the sync directory, because those are engine snapshots
// rather than copies of a file being appended to.
func TestSyncBackupsDir(t *testing.T) {
	if got := (Config{}).SyncBackupsDir(); got != "" {
		t.Errorf("with no sync dir, SyncBackupsDir() = %q, want empty", got)
	}
	want := filepath.Join("/tmp/sync", "backups")
	if got := (Config{SyncDir: "/tmp/sync"}).SyncBackupsDir(); got != want {
		t.Errorf("SyncBackupsDir() = %q, want %q", got, want)
	}
}

// TestParseBind: PBSTUDY_BIND takes an IP literal (or "localhost") and
// nothing else, so the interface the server listens on is never a guess.
func TestParseBind(t *testing.T) {
	cases := []struct {
		in, want string
		wantErr  bool
	}{
		{"127.0.0.1", "127.0.0.1", false},
		{"0.0.0.0", "0.0.0.0", false},
		{"192.168.1.5", "192.168.1.5", false},
		{"::", "::", false},
		{"[::1]", "::1", false},
		{"localhost", DefaultBind, false},
		{"LOCALHOST", DefaultBind, false},
		{"mac.lan", "", true},
		{"0.0.0.0:8000", "", true}, // the port has its own variable
		{"300.1.1.1", "", true},
	}
	for _, c := range cases {
		got, err := parseBind(c.in)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("parseBind(%q) = %q, %v; want %q, wantErr %v", c.in, got, err, c.want, c.wantErr)
		}
	}
}

// TestAddress: the listen address is host:port with the bind IP, and a
// Config with no Bind falls back to loopback, never to every interface.
func TestAddress(t *testing.T) {
	cases := []struct {
		c        Config
		want     string
		loopback bool
	}{
		{Config{Port: 8000}, "127.0.0.1:8000", true},
		{Config{Port: 8000, Bind: "127.0.0.1"}, "127.0.0.1:8000", true},
		{Config{Port: 8000, Bind: "::1"}, "[::1]:8000", true},
		{Config{Port: 9000, Bind: "0.0.0.0"}, "0.0.0.0:9000", false},
		{Config{Port: 8000, Bind: "::"}, "[::]:8000", false},
		{Config{Port: 8000, Bind: "192.168.1.5"}, "192.168.1.5:8000", false},
	}
	for _, c := range cases {
		if got := c.c.Address(); got != c.want {
			t.Errorf("Address() with Bind %q = %q, want %q", c.c.Bind, got, c.want)
		}
		if got := c.c.LoopbackOnly(); got != c.loopback {
			t.Errorf("LoopbackOnly() with Bind %q = %v, want %v", c.c.Bind, got, c.loopback)
		}
	}
}

// TestLoadBind drives the environment end to end: the default is loopback,
// and the variables are read and validated.
func TestLoadBind(t *testing.T) {
	t.Setenv(EnvDataDir, t.TempDir())
	t.Setenv(EnvSyncDir, "")

	t.Setenv(EnvBind, "")
	c, err := Load()
	if err != nil || c.Bind != DefaultBind {
		t.Fatalf("default Load() Bind = %q, err %v; want %q", c.Bind, err, DefaultBind)
	}

	t.Setenv(EnvBind, "0.0.0.0")
	t.Setenv(EnvHosts, " Mac.LAN., ,studybox ")
	c, err = Load()
	if err != nil || c.Bind != "0.0.0.0" {
		t.Fatalf("Load() Bind = %q, err %v; want 0.0.0.0", c.Bind, err)
	}
	if len(c.ExtraHosts) != 2 || c.ExtraHosts[0] != "mac.lan" || c.ExtraHosts[1] != "studybox" {
		t.Errorf("ExtraHosts = %q, want [mac.lan studybox]", c.ExtraHosts)
	}

	t.Setenv(EnvBind, "not-an-ip")
	if _, err := Load(); err == nil {
		t.Error("Load() accepted a bind address that is not an IP")
	}
}
