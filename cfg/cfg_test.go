package cfg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rohanthewiz/serr"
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

	// The paths are placed under an empty temp dir, so none of them exists
	// and only the segment comparison can decide. Used as given, they would
	// send each lookup through macOS's /home automounter, about 0.2 s apiece.
	base := t.TempDir()
	// Join cleans away a trailing slash. It is put back, so the
	// trailing-slash case still reaches checkDirsDisjoint with one.
	under := func(rel string) string {
		p := j(base, rel)
		if strings.HasSuffix(rel, "/") {
			p += string(filepath.Separator)
		}
		return p
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkDirsDisjoint(under(c.data), under(c.sync))
			if (err != nil) != c.wantErr {
				t.Errorf("checkDirsDisjoint(%q, %q) error = %v, wantErr %v",
					c.data, c.sync, err, c.wantErr)
			}
		})
	}
}

// TestDirAtRoot: a root path already ends in a separator, so adding another
// would give "//", and the segment comparison would never see anything inside
// it. Both comparisons are pinned. In the full check the identity comparison
// would catch it anyway ("/" exists), so a broken segment comparison would
// not show up there.
func TestDirAtRoot(t *testing.T) {
	root := string(filepath.Separator)
	if got := segmentRelation(root, filepath.Join(root, "x", "sync")); got != syncInsideData {
		t.Errorf("segmentRelation(root, root/x/sync) = %d, want syncInsideData", got)
	}
	if got := segmentRelation(filepath.Join(root, "x", "data"), root); got != dataInsideSync {
		t.Errorf("segmentRelation(root/x/data, root) = %d, want dataInsideSync", got)
	}
	if err := checkDirsDisjoint(root, j(t.TempDir(), "sync")); err == nil {
		t.Error("checkDirsDisjoint accepted a data dir at the root")
	}
}

// TestCheckDirsDisjointOnDisk runs the same rule on real directories reached
// through symlinks. Compared as strings, every path pair here looks like two
// separate trees. Only where the directories really are decides.
func TestCheckDirsDisjointOnDisk(t *testing.T) {
	cases := []struct {
		name string
		// setup builds the tree under root and returns the two paths as a
		// user would configure them.
		setup   func(t *testing.T, root string) (data, sync string)
		wantErr bool
	}{
		{
			// The case from the bug report, one way round: a shortcut into
			// the sync folder used as the data dir.
			name: "data reached through a link into the sync dir",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, "cloud/pb/live")
				symlink(t, root, "cloud/pb", "shortcut")
				return j(root, "shortcut/live"), j(root, "cloud/pb")
			},
			wantErr: true,
		},
		{
			// The link points two levels below the sync dir. Walking up
			// the unresolved data path visits shortcut/ and then root/, and
			// never cloud/. Only after resolving do its parents include the
			// sync dir. This is why resolution comes before the identity
			// comparison.
			name: "data through a link that points deep inside the sync dir",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, "cloud/deep/pb/live")
				symlink(t, root, "cloud/deep/pb", "shortcut")
				return j(root, "shortcut/live"), j(root, "cloud")
			},
			wantErr: true,
		},
		{
			// The other way round, shaped like iCloud: the sync dir is
			// configured through the friendly link, and the data dir is
			// spelled out in full under the link's target.
			name: "sync reached through a link, data under its target",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, "Mobile Documents/CloudDocs/pb/live")
				symlink(t, root, "Mobile Documents/CloudDocs", "iCloud")
				return j(root, "Mobile Documents/CloudDocs/pb/live"), j(root, "iCloud/pb")
			},
			wantErr: true,
		},
		{
			// The sync dir is created on first export, so at startup only an
			// ancestor exists. That ancestor is resolved, and the missing
			// part is put back on the end.
			name: "sync dir not created yet, through a link into data",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, ".pbstudy")
				symlink(t, root, ".pbstudy", "exports")
				return j(root, ".pbstudy"), j(root, "exports/sync")
			},
			wantErr: true,
		},
		{
			name: "sync dir is a link to the data dir",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, ".pbstudy")
				symlink(t, root, ".pbstudy", "sync")
				return j(root, ".pbstudy"), j(root, "sync")
			},
			wantErr: true,
		},
		{
			name: "separate trees, sync through a link",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, ".pbstudy", "cloud")
				symlink(t, root, "cloud", "iCloud")
				return j(root, ".pbstudy"), j(root, "iCloud/pb")
			},
			wantErr: false,
		},
		{
			// Spelled as if inside the data dir, but the link leads out of
			// it. The exports land in cloud/, and the live files are not
			// under anything a daemon watches. Physical location decides, in
			// this direction as well as the other.
			name: "sync spelled inside data, but a link leads out",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, ".pbstudy", "cloud")
				symlink(t, root, "cloud", ".pbstudy/out")
				return j(root, ".pbstudy"), j(root, ".pbstudy/out/pb")
			},
			wantErr: false,
		},
		{
			// A dangling link cannot be resolved. Its target could later be
			// created inside the data dir, so it is refused.
			name: "sync through a dangling link",
			setup: func(t *testing.T, root string) (string, string) {
				mkdirs(t, root, ".pbstudy")
				symlink(t, root, "nowhere", "gone")
				return j(root, ".pbstudy"), j(root, "gone/pb")
			},
			wantErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, sync := c.setup(t, t.TempDir())
			err := checkDirsDisjoint(data, sync)
			if (err != nil) != c.wantErr {
				t.Errorf("checkDirsDisjoint(%q, %q) error = %v, wantErr %v", data, sync, err, c.wantErr)
			}
		})
	}
}

// TestCheckDirsDisjointCaseInsensitive: on a case-insensitive volume (the
// macOS default) two spellings that differ only in case are one directory,
// and no symlink is involved for resolving to find. The identity comparison
// is what catches it. Skipped on a case-sensitive volume, where the two
// spellings really are two directories.
func TestCheckDirsDisjointCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "Study", "Cloud/pb")
	if _, err := os.Stat(j(root, "STUDY")); err != nil {
		t.Skip("temp dir is on a case-sensitive volume")
	}

	cases := []struct{ name, data, sync string }{
		{"same dir, other case", j(root, "Study"), j(root, "STUDY")},
		{"sync inside data, not created yet", j(root, "Study"), j(root, "study/sync")},
		{"data inside sync", j(root, "Cloud/pb"), j(root, "cloud")},
	}
	for _, c := range cases {
		err := checkDirsDisjoint(c.data, c.sync)
		if err == nil {
			t.Errorf("%s: checkDirsDisjoint(%q, %q) = nil, want an error", c.name, c.data, c.sync)
			continue
		}
		// The refusal says why two unrelated-looking paths were refused. It
		// is a field, not part of the message, and logger.LogErr prints the
		// fields at startup.
		var se *serr.SErr
		if !errors.As(err, &se) || !strings.Contains(se.FieldsMap()["note"], "spelled differently") {
			t.Errorf("%s: error %v does not explain the different spelling", c.name, err)
		}
	}
}

// TestResolveDir: the deepest existing ancestor is resolved and the missing
// tail is put back unchanged.
func TestResolveDir(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "real/a")
	symlink(t, root, "real", "link")

	// The temp dir may itself sit behind a link (/var → /private/var on
	// macOS), so the expectation is built from the resolved root.
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveDir(j(root, "link/a/b/c"))
	if err != nil {
		t.Fatal(err)
	}
	if want := j(realRoot, "real/a/b/c"); got != want {
		t.Errorf("resolveDir = %q, want %q", got, want)
	}
}

// TestLoadRefusesLinkedSyncDir drives Load end to end: a sync dir that is a
// link into the data dir stops startup.
func TestLoadRefusesLinkedSyncDir(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, ".pbstudy")
	symlink(t, root, ".pbstudy", "sync")

	t.Setenv(EnvDataDir, j(root, ".pbstudy"))
	t.Setenv(EnvSyncDir, j(root, "sync/pb"))
	t.Setenv(EnvBind, "")
	if _, err := Load(); err == nil {
		t.Error("Load() accepted a sync dir that is a link into the data dir")
	}
}

// j joins a slash-separated relative path onto root.
func j(root, rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }

// mkdirs creates each slash-separated relative directory under root.
func mkdirs(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		if err := os.MkdirAll(j(root, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// symlink creates root/link pointing at root/target, both slash-separated
// and relative to root. It skips the test where symlinks cannot be made
// (Windows without developer mode).
func symlink(t *testing.T, root, target, link string) {
	t.Helper()
	if err := os.Symlink(j(root, target), j(root, link)); err != nil {
		t.Skipf("cannot create symlink: %v", err)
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
