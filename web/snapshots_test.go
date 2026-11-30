package web

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/cfg"
	"github.com/rohanthewiz/pbstudy/store"
	"github.com/rohanthewiz/pbstudy/study"
	"github.com/rohanthewiz/pbstudy/syncer"
)

// TestSnapshotBrowserEndToEnd drives the snapshot browser through a real
// server with sync on: the settings page links a snapshot, the comparison
// lists what changed and what was deleted, each page offers the right
// restore, a restore writes the snapshot's version as a new edit and
// schedules the export, and the snapshot file itself is never touched.
func TestSnapshotBrowserEndToEnd(t *testing.T) {
	syncDir := t.TempDir()
	conf := cfg.Config{DataDir: t.TempDir(), SyncDir: syncDir, Port: freePort(t)}

	st, err := store.Open(conf)
	if err != nil {
		t.Fatalf("store.Open() error: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := bible.SeedBooks(st.Bible); err != nil {
		t.Fatalf("SeedBooks() error: %v", err)
	}
	sync, err := syncer.New(st.Study, syncDir)
	if err != nil {
		t.Fatalf("syncer.New() error: %v", err)
	}
	srv, err := New(conf, st, sync)
	if err != nil {
		t.Fatalf("web.New() error: %v", err)
	}
	go func() { _ = srv.Run() }()
	base := "http://127.0.0.1:" + strconv.Itoa(conf.Port)
	waitForServer(t, base)

	// --- the state the snapshot captures -----------------------------------
	rom58 := bible.Ref{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8}
	noteID := mustNote(t, st, study.NoteDraft{
		Title: "Grace abounding", BodyMD: "The text that was lost.",
		Refs: []bible.Ref{rom58}, TagNames: []string{"Grace", "Faith"},
	})
	goneID := mustNote(t, st, study.NoteDraft{Title: "Deleted later", BodyMD: "Still wanted."})
	mustNote(t, st, study.NoteDraft{Title: "Left alone", BodyMD: "Unchanged."})
	sermonID, err := study.CreateSermon(st.Study, "The love of God")
	if err != nil {
		t.Fatalf("CreateSermon() error: %v", err)
	}
	if _, err := study.AppendSection(st.Study, sermonID,
		study.Section{Kind: study.KindNote, NoteID: noteID}); err != nil {
		t.Fatalf("AppendSection() error: %v", err)
	}
	if err := study.SetDraft(st.Study, sermonID, "The draft that was lost.", study.StatusDrafted); err != nil {
		t.Fatalf("SetDraft() error: %v", err)
	}

	snapPath, err := st.BackupStudy(conf.SyncBackupsDir())
	if err != nil {
		t.Fatalf("BackupStudy() error: %v", err)
	}
	name := filepath.Base(snapPath)
	snapBytes, _ := os.ReadFile(snapPath)

	// A sync daemon's conflict copy, whose name needs escaping in a URL.
	conflict := strings.TrimSuffix(name, ".bytdb") + " 2.bytdb"
	if err := os.WriteFile(filepath.Join(conf.SyncBackupsDir(), conflict), snapBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// --- what happens after it ---------------------------------------------
	if err := study.UpdateNote(st.Study, noteID, study.NoteDraft{
		Title: "Grace abounding", BodyMD: "The text that replaced it.",
		Refs: []bible.Ref{rom58}, TagNames: []string{"Grace", "Faith"},
	}); err != nil {
		t.Fatalf("UpdateNote() error: %v", err)
	}
	var faithID string
	if err := st.Study.QueryRow(`SELECT id FROM tags WHERE name = 'Faith'`).Scan(&faithID); err != nil {
		t.Fatal(err)
	}
	if err := study.DeleteTag(st.Study, faithID); err != nil {
		t.Fatalf("DeleteTag() error: %v", err)
	}
	if err := study.DeleteNote(st.Study, goneID); err != nil {
		t.Fatalf("DeleteNote() error: %v", err)
	}
	if err := study.SetDraft(st.Study, sermonID, "A worse draft.", study.StatusDrafted); err != nil {
		t.Fatalf("SetDraft() error: %v", err)
	}

	do := snapshotClient(t, base)
	snapURL := "/snapshots/" + name

	// --- the way in -----------------------------------------------------------
	_, _, body := do(http.MethodGet, "/settings", nil)
	mustContain(t, "settings", body, `href="`+snapURL+`"`, "pbstudy restore")

	_, _, body = do(http.MethodGet, "/snapshots", nil)
	mustContain(t, "/snapshots", body, `href="`+snapURL+`"`, url.PathEscape(conflict))

	// --- the comparison -------------------------------------------------------
	status, _, body := do(http.MethodGet, snapURL, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: status %d", snapURL, status)
	}
	mustContain(t, snapURL, body,
		"Changed since", "Grace abounding", "text changed", "tags changed",
		"Deleted since", "Deleted later",
		"1 unchanged note", "Left alone",
		"The love of God", "draft changed",
		"pbstudy restore "+name,
	)

	// --- one note ---------------------------------------------------------------
	notePage := snapURL + "/notes/" + noteID
	_, _, body = do(http.MethodGet, notePage, nil)
	mustContain(t, notePage, body,
		"The text that was lost.",     // the snapshot's version
		"The text that replaced it.",  // the current one, to compare
		"Replace the current version", // both actions for a changed note
		"Restore as a new note",
		"these will not come back: Faith", // the honest preview of a restore
		`action="`+notePage+`/restore"`,
	)

	status, location, _ := do(http.MethodPost, notePage+"/restore", nil)
	if status != http.StatusSeeOther || location != "/notes/"+noteID {
		t.Fatalf("replace: status %d, Location %q; want 303 to the note", status, location)
	}
	got, err := study.GetNote(st.Study, noteID)
	if err != nil {
		t.Fatalf("GetNote() error: %v", err)
	}
	if got.BodyMD != "The text that was lost." {
		t.Errorf("after replace, body = %q", got.BodyMD)
	}
	if len(got.Tags) != 1 || got.Tags[0].Name != "Grace" {
		t.Errorf("after replace, tags = %+v; want only Grace", got.Tags)
	}
	if !sync.Pending() {
		t.Errorf("a restore did not schedule a sync export")
	}

	status, location, _ = do(http.MethodPost, notePage+"/restore", url.Values{"as": {"copy"}})
	copyID := strings.TrimPrefix(location, "/notes/")
	if status != http.StatusSeeOther || copyID == noteID || copyID == "" {
		t.Fatalf("copy: status %d, Location %q; want 303 to a new note", status, location)
	}
	if cp, err := study.GetNote(st.Study, copyID); err != nil ||
		!strings.HasPrefix(cp.Title, "Grace abounding (snapshot ") {
		t.Errorf("copy = %+v, %v; want the snapshot's note under a marked title", cp.Title, err)
	}

	// A note deleted since comes back under its own id.
	status, location, _ = do(http.MethodPost, snapURL+"/notes/"+goneID+"/restore", nil)
	if status != http.StatusSeeOther || location != "/notes/"+goneID {
		t.Errorf("undelete: status %d, Location %q", status, location)
	}
	if _, err := study.GetNote(st.Study, goneID); err != nil {
		t.Errorf("deleted note did not come back: %v", err)
	}

	// --- one sermon ----------------------------------------------------------
	sermonPage := snapURL + "/sermons/" + sermonID
	_, _, body = do(http.MethodGet, sermonPage, nil)
	mustContain(t, sermonPage, body,
		"The draft that was lost.",
		// The note section links to the note as the snapshot held it.
		`href="`+notePage+`"`,
	)

	// Refused while a draft is being written, since the draft's save would
	// land on top of the restore.
	srv.drafts.begin(sermonID)
	if status, _, _ := do(http.MethodPost, sermonPage+"/restore", nil); status != http.StatusConflict {
		t.Errorf("replace during a draft: status %d, want 409", status)
	}
	srv.drafts.end(sermonID)

	status, location, _ = do(http.MethodPost, sermonPage+"/restore", nil)
	if status != http.StatusSeeOther || location != "/sermons/"+sermonID {
		t.Fatalf("sermon replace: status %d, Location %q", status, location)
	}
	if s, err := study.GetSermon(st.Study, sermonID); err != nil || s.DraftMD != "The draft that was lost." {
		t.Errorf("after sermon replace, draft = %q, %v", s.DraftMD, err)
	}

	// --- names that must not open anything -------------------------------------
	for _, path := range []string{
		"/snapshots/nope.bytdb",
		"/snapshots/..%2Fstudy.bytdb",
		"/snapshots/" + url.PathEscape("../../etc/passwd"),
		"/snapshots/study.bytdb.lock",
		snapURL + "/notes/no-such-note",
		snapURL + "/sermons/no-such-sermon",
	} {
		if status, _, _ := do(http.MethodGet, path, nil); status != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, status)
		}
	}
	// ...and one that must, though its name has a space in it.
	if status, _, _ := do(http.MethodGet, "/snapshots/"+url.PathEscape(conflict), nil); status != http.StatusOK {
		t.Errorf("GET the conflict copy: status %d, want 200", status)
	}

	// --- the snapshot was only ever read ---------------------------------------
	if after, _ := os.ReadFile(snapPath); !bytes.Equal(after, snapBytes) {
		t.Errorf("the snapshot file changed")
	}
	entries, _ := os.ReadDir(conf.SyncBackupsDir())
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{conflict, name}; !reflect.DeepEqual(names, want) {
		t.Errorf("backups folder holds %v, want %v and nothing beside them", names, want)
	}
}

// TestSnapshotBrowserWithSyncOff: no folder, so the list explains and a
// snapshot URL is a 404 rather than a failure.
func TestSnapshotBrowserWithSyncOff(t *testing.T) {
	h := newDraftHarness(t, 0, func(w http.ResponseWriter) {})
	do := snapshotClient(t, h.baseURL)

	status, _, body := do(http.MethodGet, "/snapshots", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /snapshots: status %d", status)
	}
	mustContain(t, "/snapshots", body, "Sync is off", "pbstudy restore")

	if status, _, _ := do(http.MethodGet, "/snapshots/study-20261101-090000.bytdb", nil); status != http.StatusNotFound {
		t.Errorf("GET a snapshot with sync off: status %d, want 404", status)
	}
}

// snapshotClient returns a request helper that does not follow redirects, so
// a test can check where a POST sends the browser.
func snapshotClient(t *testing.T, base string) func(method, path string, form url.Values) (int, string, string) {
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(method, path string, form url.Values) (int, string, string) {
		t.Helper()
		var rd io.Reader
		if form != nil {
			rd = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequest(method, base+path, rd)
		if err != nil {
			t.Fatalf("NewRequest(%s %s) error: %v", method, path, err)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(raw)
	}
}

func mustNote(t *testing.T, st *store.Store, d study.NoteDraft) string {
	t.Helper()
	id, err := study.CreateNote(st.Study, d)
	if err != nil {
		t.Fatalf("CreateNote(%q) error: %v", d.Title, err)
	}
	return id
}

func mustContain(t *testing.T, page, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s does not contain %q", page, w)
		}
	}
}
