package web

import (
	"net/http"
	"time"

	"github.com/rohanthewiz/rweb"

	"github.com/rohanthewiz/pbstudy/study"
	"github.com/rohanthewiz/pbstudy/syncer"
	"github.com/rohanthewiz/pbstudy/web/ui"
)

// Recently deleted, and the way back from a delete.
//
// A restore is a POST like every other write here, so syncOnWrite schedules
// the export that carries it to the other machines. study.RestoreNote bumps
// updated_at, which is what makes that export win over the tombstone file the
// delete left in the sync folder. See study/trash.go.

// handleDeleted renders Recently deleted.
func (s *Server) handleDeleted(ctx rweb.Context) error {
	notes, err := study.DeletedNotes(s.store.Study, 0)
	if err != nil {
		return s.studyUnavailable(ctx, err)
	}
	sermons, err := study.DeletedSermons(s.store.Study, 0)
	if err != nil {
		return s.studyUnavailable(ctx, err)
	}

	return s.render(ctx, ui.Page{
		Title: "Recently deleted",
		// No nav tab: the page belongs to Notes and Sermons both, and
		// lighting either one would hide that it lists the other.
		Translation: s.defaultTranslation(),
		Body: ui.DeletedPage{
			Notes:         notes,
			Sermons:       sermons,
			RetentionDays: int(syncer.DefaultRetention / (24 * time.Hour)),
		},
	})
}

// handleNoteRestore brings a deleted note back and opens it.
func (s *Server) handleNoteRestore(ctx rweb.Context) error {
	id := ctx.Request().Param("id")

	restored, err := study.RestoreNote(s.store.Study, id)
	if err != nil {
		return s.renderError(ctx, http.StatusInternalServerError,
			"Cannot restore note", "The study database could not be written.", err)
	}
	if !restored {
		// Nothing was in the bin under this id. The usual reason is benign:
		// the note was already restored (a second click, or another tab), and
		// then the right answer is the note itself. Otherwise compaction has
		// taken it, and there is nothing left to bring back.
		if _, err := study.GetNote(s.store.Study, id); err == nil {
			return ctx.Redirect(http.StatusSeeOther, ui.NoteURL(id))
		}
		return s.notFound(ctx, "That note is no longer in Recently deleted. "+
			"It may have been removed for good by `pbstudy compact`.")
	}
	return ctx.Redirect(http.StatusSeeOther, ui.NoteURL(id))
}

// handleSermonRestore brings a deleted sermon back and opens its builder, on
// the same terms as handleNoteRestore.
func (s *Server) handleSermonRestore(ctx rweb.Context) error {
	id := ctx.Request().Param("id")

	restored, err := study.RestoreSermon(s.store.Study, id)
	if err != nil {
		return s.renderError(ctx, http.StatusInternalServerError,
			"Cannot restore sermon", "The study database could not be written.", err)
	}
	if !restored {
		if _, err := study.GetSermon(s.store.Study, id); err == nil {
			return ctx.Redirect(http.StatusSeeOther, ui.SermonURL(id))
		}
		return s.notFound(ctx, "That sermon is no longer in Recently deleted. "+
			"It may have been removed for good by `pbstudy compact`.")
	}
	return ctx.Redirect(http.StatusSeeOther, ui.SermonURL(id))
}
