package web

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/rohanthewiz/pbstudy/store"
	"github.com/rohanthewiz/pbstudy/study"
	"github.com/rohanthewiz/pbstudy/web/ui"
)

// TestSermonsListCapEndToEnd drives the real cap through the real handler:
// one sermon more than DefaultSermonLimit, so the oldest is the one the
// capped page leaves out. Sermons rather than notes because they are the
// case with no other way in (search does not cover them), and because one
// sermon is one INSERT, which keeps seeding a full page cheap.
//
// It also checks the sermon builder's note picker is fed by the titles-only
// query: a note written for the purpose appears as an option.
func TestSermonsListCapEndToEnd(t *testing.T) {
	h := newDraftHarness(t, 0, func(w http.ResponseWriter) {})
	get := snapshotClient(t, h.baseURL)

	// The harness's own sermon is the oldest; every one created now is newer.
	oldest := "The love of God"
	for i := range study.DefaultSermonLimit {
		if _, err := study.CreateSermon(h.store.Study, "Sermon "+strconv.Itoa(i)); err != nil {
			t.Fatalf("CreateSermon(%d) error: %v", i, err)
		}
	}
	total := strconv.Itoa(study.DefaultSermonLimit + 1)

	status, _, body := get(http.MethodGet, "/sermons", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /sermons: status %d", status)
	}
	mustContain(t, "capped /sermons", body,
		"Showing the "+strconv.Itoa(study.DefaultSermonLimit)+" most recently edited of "+total+" sermons.",
		`href="`+ui.SermonsAllURL+`"`, "Show all "+total)
	if strings.Contains(body, oldest) {
		t.Errorf("capped /sermons lists the oldest sermon; the cap did not apply")
	}

	status, _, body = get(http.MethodGet, ui.SermonsAllURL, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: status %d", ui.SermonsAllURL, status)
	}
	mustContain(t, ui.SermonsAllURL, body, oldest)
	if strings.Contains(body, "Showing the") {
		t.Errorf("%s still says it is capped", ui.SermonsAllURL)
	}

	mustNote(t, h.store, study.NoteDraft{Title: "Love that goes first", BodyMD: "1 John 4:19"})
	status, _, body = get(http.MethodGet, "/sermons/"+h.sermonID, nil)
	if status != http.StatusOK {
		t.Fatalf("GET builder: status %d", status)
	}
	mustContain(t, "builder picker", body, ">Love that goes first</option>")
}

// TestListTotal covers listTotal's decision of when to count, with a counter
// that records whether it was asked. Counting is the only extra query an
// index page makes, so "not asked" is as much a part of the contract as the
// number returned.
func TestListTotal(t *testing.T) {
	s := &Server{store: &store.Store{}}

	cases := []struct {
		name         string
		shown, limit int
		count        int
		countErr     error
		want         int
		wantAsked    bool
	}{
		{"short list is complete", 3, 500, 0, nil, 3, false},
		{"show all is complete", 900, study.NoLimit, 0, nil, 900, false},
		{"full list with more behind it", 500, 500, 612, nil, 612, true},
		{"full list that is exactly everything", 500, 500, 500, nil, 500, true},
		{"failed count claims nothing hidden", 500, 500, 0, errors.New("boom"), 500, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asked := false
			count := func(*sql.DB) (int, error) {
				asked = true
				return tc.count, tc.countErr
			}
			if got := s.listTotal(tc.shown, tc.limit, count, "things"); got != tc.want {
				t.Errorf("listTotal() = %d, want %d", got, tc.want)
			}
			if asked != tc.wantAsked {
				t.Errorf("count asked = %v, want %v", asked, tc.wantAsked)
			}
		})
	}
}
