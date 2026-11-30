// Package cfg resolves runtime configuration for pbstudy.
//
// Configuration is deliberately thin: this is a single-user, local-first app,
// so there is no config file to parse or reload. Everything comes from
// environment variables with sane defaults, which keeps startup total and
// makes the app trivially scriptable (PBSTUDY_DATA_DIR=/tmp/x pbstudy serve).
package cfg

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rohanthewiz/serr"
)

// Env var names. Collected here so the settings page can document them
// without duplicating string literals.
const (
	EnvDataDir      = "PBSTUDY_DATA_DIR"
	EnvSyncDir      = "PBSTUDY_SYNC_DIR"
	EnvPort         = "PBSTUDY_PORT"
	EnvBind         = "PBSTUDY_BIND"
	EnvHosts        = "PBSTUDY_HOSTS"
	EnvAnthropicKey = "ANTHROPIC_API_KEY"
)

// Default listen port. 8000 matches the house convention for local Go apps.
const defaultPort = 8000

// DefaultBind is the interface the server listens on unless PBSTUDY_BIND
// says otherwise: loopback only.
//
// The app has no authentication. Bound to every interface, anyone on the same
// network (a café, a hotel, an office) could read and delete the notes and
// spend the API key through the draft endpoint, with no browser involved for
// the origin check (web/origin.go) to catch. Reading from a phone on the home
// LAN is still supported; it is one variable away (PBSTUDY_BIND=0.0.0.0) and
// is a choice made for a known network rather than a default carried onto
// every network the laptop joins.
const DefaultBind = "127.0.0.1"

// Config is the resolved runtime configuration, built once at startup.
type Config struct {
	// DataDir holds the live database files. Never point this at a
	// sync-daemon-watched directory: bytdb does no file locking, and a
	// daemon copying a file mid-append yields a torn tail.
	DataDir string

	// SyncDir is where JSON entity exports and backup snapshots land. This
	// one IS meant to live in iCloud/Syncthing/a git checkout. Empty means
	// sync is disabled.
	SyncDir string

	// Port is the local HTTP listen port.
	Port int

	// Bind is the IP address the server listens on: DefaultBind unless
	// PBSTUDY_BIND is set. "0.0.0.0" (or "::") means every interface. Always
	// an IP literal, never a name, so the listen address is not at the mercy
	// of whatever a resolver says at startup.
	Bind string

	// ExtraHosts are host names, beyond the built-in ones, that the server
	// answers to (PBSTUDY_HOSTS, comma-separated, lowercased). For a name the
	// machine is reached by that it cannot discover itself, such as a router's
	// "mac.lan" or a Tailscale name. See web/host.go.
	ExtraHosts []string

	// AnthropicKey enables the optional "Draft with AI" feature. Held in
	// memory only — never written to a database, an export, or a backup.
	AnthropicKey string
}

// BibleDBPath is the scripture cache: large, rebuildable via
// `pbstudy download`, and never synced.
func (c Config) BibleDBPath() string { return filepath.Join(c.DataDir, "bible.bytdb") }

// StudyDBPath is the precious data — notes, tags, cross-references, sermons.
// Synced indirectly, via JSON exports and Backup() snapshots, never by
// copying this file while the process holds it open.
func (c Config) StudyDBPath() string { return filepath.Join(c.DataDir, "study.bytdb") }

// SyncBackupsDir is where snapshot files land inside the sync directory. A
// snapshot is a self-consistent copy taken by the engine, so unlike the live
// database it is safe for a sync daemon to pick up.
func (c Config) SyncBackupsDir() string {
	if c.SyncDir == "" {
		return ""
	}
	return filepath.Join(c.SyncDir, "backups")
}

// AIEnabled reports whether the optional AI draft feature should be offered.
// The UI hides the button entirely when this is false, rather than showing a
// control that fails on click.
func (c Config) AIEnabled() bool { return c.AnthropicKey != "" }

// SyncEnabled reports whether a sync directory has been configured.
func (c Config) SyncEnabled() bool { return c.SyncDir != "" }

// Load resolves configuration from the environment and ensures DataDir
// exists. It returns an error rather than falling back to a temp directory:
// silently writing the user's study notes somewhere unexpected is worse than
// refusing to start.
func Load() (Config, error) {
	c := Config{
		SyncDir:      os.Getenv(EnvSyncDir),
		AnthropicKey: os.Getenv(EnvAnthropicKey),
		Port:         defaultPort,
		Bind:         DefaultBind,
	}

	dataDir := os.Getenv(EnvDataDir)
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return c, serr.Wrap(err, "cannot determine home directory; set "+EnvDataDir)
		}
		dataDir = filepath.Join(home, ".pbstudy")
	}
	// Absolute paths keep log lines and the settings page unambiguous
	// regardless of where the binary was launched from.
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return c, serr.Wrap(err, "cannot resolve data dir", "dir", dataDir)
	}
	c.DataDir = abs

	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return c, serr.Wrap(err, "cannot create data dir", "dir", c.DataDir)
	}

	if p := os.Getenv(EnvPort); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return c, serr.New("invalid port", EnvPort, p)
		}
		c.Port = port
	}

	if b := strings.TrimSpace(os.Getenv(EnvBind)); b != "" {
		bind, err := parseBind(b)
		if err != nil {
			return c, err
		}
		c.Bind = bind
	}

	c.ExtraHosts = parseHosts(os.Getenv(EnvHosts))

	if c.SyncDir != "" {
		abs, err := filepath.Abs(c.SyncDir)
		if err != nil {
			return c, serr.Wrap(err, "cannot resolve sync dir", "dir", c.SyncDir)
		}
		c.SyncDir = abs

		if err := checkDirsDisjoint(c.DataDir, c.SyncDir); err != nil {
			return c, err
		}
	}

	return c, nil
}

// checkDirsDisjoint refuses a configuration where the live databases would end
// up inside the synced directory (or the reverse).
//
// This is the one misconfiguration that can destroy the data this app exists to
// protect. bytdb does no file locking and its files are append-only, so a sync
// daemon that copies study.bytdb mid-append captures a torn tail — and the
// machine on the other end then imports a database that is subtly, silently
// wrong. Nesting either way puts the live files under a daemon's watch, so the
// check is symmetric and startup fails loudly rather than degrading.
//
// The safe arrangement is two separate trees:
//
//	~/.pbstudy/            live: bible.bytdb, study.bytdb   (never synced)
//	~/iCloud/pbstudy/      synced: notes/, tags/, backups/  (never opened)
//
// What is compared is where the directories are on disk, not how they are
// spelled. A string compare cannot tell that two spellings name one
// directory, and there are three common ways they can:
//
//   - a symlink, e.g. ~/iCloud → ~/Library/Mobile Documents/com~apple~CloudDocs
//   - letter case, on a case-insensitive volume (the macOS default), where
//     ~/PBStudy and ~/pbstudy are one directory
//   - a macOS firmlink, where /System/Volumes/Data/Users/x is /Users/x
//
// So both paths are first resolved through their symlinks (resolveDir). That
// alone fixes the first case, and it also makes walking up a path with
// filepath.Dir visit the directory's real parents, which the second comparison
// depends on. Then two comparisons run:
//
//  1. by path segment (segmentRelation): works for a sync dir that does not
//     exist yet, which has nothing on disk to compare
//  2. by file identity (identityRelation, os.SameFile: device and inode):
//     catches case and firmlinks, which resolving symlinks leaves alone
//
// Either one finding the directories nested is enough to refuse.
func checkDirsDisjoint(dataDir, syncDir string) error {
	data, err := resolveDir(dataDir)
	if err != nil {
		return serr.Wrap(err, "cannot resolve data dir", EnvDataDir, dataDir)
	}
	// A sync dir that cannot be resolved is refused, not let through. Without
	// knowing where it really is, the check cannot show that it is safe.
	// Nothing workable is lost: whatever stopped resolveDir (no permission, a
	// symlink loop, a file where a directory should be) would also stop the
	// syncer from writing there.
	sync, err := resolveDir(syncDir)
	if err != nil {
		return serr.Wrap(err, "cannot resolve sync dir", EnvSyncDir, syncDir,
			"why", "the check that keeps the live databases out of the sync dir needs to know where it really is")
	}

	rel := segmentRelation(data, sync)
	byIdentity := false
	if rel == dirsDisjoint {
		if rel, err = identityRelation(data, sync); err != nil {
			return serr.Wrap(err, "cannot compare data dir and sync dir",
				EnvDataDir, data, EnvSyncDir, sync)
		}
		byIdentity = rel != dirsDisjoint
	}
	if rel == dirsDisjoint {
		return nil
	}

	// The error names each path as configured, since that is what the user
	// recognises and edits. When a path resolved to somewhere else, or the
	// nesting was found only by identity, a note says so. Otherwise a refusal
	// of two paths that look unrelated would read as a bug in the check.
	fields := []string{EnvDataDir, filepath.Clean(dataDir), EnvSyncDir, filepath.Clean(syncDir)}
	if data != filepath.Clean(dataDir) {
		fields = append(fields, "data_dir_resolved", data)
	}
	if sync != filepath.Clean(syncDir) {
		fields = append(fields, "sync_dir_resolved", sync)
	}
	if byIdentity {
		fields = append(fields, "note",
			"the paths are spelled differently but lead to the same place on disk (letter case on a case-insensitive volume, or a firmlink)")
	}

	switch rel {
	case dirsSame:
		return serr.New("sync dir must not be the data dir",
			append(fields, "why", "a sync daemon copying a live bytdb file captures a torn tail")...)
	case syncInsideData:
		return serr.New("sync dir must not be inside the data dir", fields...)
	default: // dataInsideSync
		return serr.New("data dir must not be inside the sync dir",
			append(fields, "why", "the live databases would be handed to the sync daemon")...)
	}
}

// dirRelation is how the data dir and the sync dir sit relative to each other.
type dirRelation int

const (
	dirsDisjoint dirRelation = iota
	dirsSame
	syncInsideData
	dataInsideSync
)

// segmentRelation compares two paths by whole path segments, without touching
// the disk. Called with resolved paths (resolveDir), so a symlink anywhere in
// the existing part of either one has already been followed.
func segmentRelation(data, sync string) dirRelation {
	if data == sync {
		return dirsSame
	}
	// Compare with a trailing separator so /a/pbstudy-sync is not read as
	// living inside /a/pbstudy.
	if strings.HasPrefix(withTrailingSep(sync), withTrailingSep(data)) {
		return syncInsideData
	}
	if strings.HasPrefix(withTrailingSep(data), withTrailingSep(sync)) {
		return dataInsideSync
	}
	return dirsDisjoint
}

// withTrailingSep appends a separator unless p already ends in one. Only a
// root ("/", `C:\`) does after filepath.Clean. Appending another there would
// give "//", which no real path starts with, so a data dir of "/" would never
// be seen as containing anything.
func withTrailingSep(p string) string {
	if strings.HasSuffix(p, string(filepath.Separator)) {
		return p
	}
	return p + string(filepath.Separator)
}

// resolveDir returns p, cleaned, with every symlink in it followed, so that
// walking up the result with filepath.Dir visits its real parents.
//
// p need not exist. The sync dir is created by the syncer on first export,
// after this check has run, and filepath.EvalSymlinks fails on any path that
// does not exist. So the walk climbs to the deepest ancestor that exists,
// resolves that, and puts the missing tail back on the end:
//
//	~/iCloud/pbstudy/sync                                         configured; pbstudy/ not created yet
//	~/iCloud                                                      deepest ancestor that exists
//	~/Library/Mobile Documents/com~apple~CloudDocs                ← EvalSymlinks
//	~/Library/Mobile Documents/com~apple~CloudDocs/pbstudy/sync   returned
//
// The re-attached tail has no symlinks in it, because none of it exists yet.
// When it is created later, os.MkdirAll makes it from plain directories under
// the ancestor that was resolved, so the answer still holds.
//
// The walk climbs only on "does not exist". It stops on two other things:
//   - a symlink whose target is missing (a dangling link): resolving
//     it fails with "does not exist" although the link itself is there.
//     Climbing past it would compare the link's name instead of its target,
//     and the target could be created inside the data dir later. So it is an
//     error.
//   - any other failure (permission denied, a symlink loop, a file where a
//     directory should be): returned as is.
func resolveDir(p string) (string, error) {
	p = filepath.Clean(p)
	var tail []string // the components that do not exist, outermost first
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", serr.Wrap(err, "cannot resolve path", "path", p)
		}
		// p "does not exist", yet Lstat finds it: p itself is a symlink
		// whose target is missing.
		if _, lerr := os.Lstat(p); lerr == nil {
			return "", serr.New("path goes through a symlink whose target does not exist",
				"link", p)
		}
		parent := filepath.Dir(p)
		if parent == p {
			// Not even the root exists, e.g. a Windows drive letter with
			// nothing mounted. There is nothing to resolve against.
			return filepath.Join(append([]string{p}, tail...)...), nil
		}
		tail = append([]string{filepath.Base(p)}, tail...)
		p = parent
	}
}

// identityRelation compares two resolved paths by file identity (os.SameFile:
// the same device and inode) rather than by name. It catches spellings of
// one directory that are not symlinks, which segmentRelation cannot see:
// letter case on a case-insensitive volume, and macOS firmlinks.
//
// Both walks go up with filepath.Dir. That visits the real parents only
// because the paths were resolved first. Unresolved, a parent of
// /a/link/data would be /a, not the link target's parent.
//
//	sync inside data, or the same:  data is sync, or one of sync's parents
//	data inside sync:               sync is one of data's parents
//
// A path that does not exist has no identity. When data does not exist (only
// in tests; Load creates it first), only segmentRelation's answer counts.
// When sync does not exist yet, its parents that do exist still count, and
// data cannot be inside a directory that does not exist.
func identityRelation(data, sync string) (dirRelation, error) {
	dataInfo, err := os.Stat(data)
	if errors.Is(err, fs.ErrNotExist) {
		return dirsDisjoint, nil
	}
	if err != nil {
		return dirsDisjoint, err
	}

	for _, p := range selfAndParents(sync) {
		info, err := os.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue // the part of the sync dir not created yet
		}
		if err != nil {
			return dirsDisjoint, err
		}
		if os.SameFile(info, dataInfo) {
			if p == sync {
				return dirsSame, nil
			}
			return syncInsideData, nil
		}
	}

	syncInfo, err := os.Stat(sync)
	if errors.Is(err, fs.ErrNotExist) {
		return dirsDisjoint, nil
	}
	if err != nil {
		return dirsDisjoint, err
	}
	// Skip data itself: had it been sync, the walk above would already have
	// matched it.
	for _, p := range selfAndParents(data)[1:] {
		info, err := os.Stat(p)
		if err != nil {
			return dirsDisjoint, err // data exists, so every parent of it does
		}
		if os.SameFile(info, syncInfo) {
			return dataInsideSync, nil
		}
	}
	return dirsDisjoint, nil
}

// selfAndParents lists p and then each directory above it, ending at the root.
func selfAndParents(p string) []string {
	out := []string{p}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return out
		}
		out = append(out, parent)
		p = parent
	}
}

// parseBind validates PBSTUDY_BIND. Only an IP literal is accepted, plus
// "localhost" as a convenience that means DefaultBind.
//
// A host name is refused rather than resolved: "localhost" can resolve to ::1
// on one machine and 127.0.0.1 on another, and a typo'd name would otherwise
// either fail obscurely inside net.Listen or, worse, resolve to something
// unexpected. An IP says exactly which interface is meant.
func parseBind(v string) (string, error) {
	if strings.EqualFold(v, "localhost") {
		return DefaultBind, nil
	}
	// Brackets are tolerated ("[::1]") since that is how an IPv6 address is
	// usually written next to a port.
	ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(v, "["), "]"))
	if ip == nil {
		return "", serr.New("invalid bind address; want an IP such as 127.0.0.1 or 0.0.0.0",
			EnvBind, v)
	}
	return ip.String(), nil
}

// parseHosts splits PBSTUDY_HOSTS on commas, trims, lowercases and drops a
// trailing dot from each name ("mac.lan." and "mac.lan" are the same name to a
// resolver, so they must be the same name to the allowlist). Empty entries are
// dropped, so a stray comma is harmless.
func parseHosts(v string) []string {
	var out []string
	for _, h := range strings.Split(v, ",") {
		h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

// Address is the listen address, "host:port", handed to net.Listen by rweb.
// JoinHostPort brackets an IPv6 bind ("[::]:8000").
func (c Config) Address() string {
	bind := c.Bind
	if bind == "" {
		// A Config built by hand (tests) without a Bind gets the safe default,
		// not the empty host, which would mean every interface.
		bind = DefaultBind
	}
	return net.JoinHostPort(bind, strconv.Itoa(c.Port))
}

// LoopbackOnly reports whether the server is reachable only from this
// machine. Used to decide whether startup warns that it is exposed.
func (c Config) LoopbackOnly() bool {
	ip := net.ParseIP(c.Bind)
	return c.Bind == "" || (ip != nil && ip.IsLoopback())
}
