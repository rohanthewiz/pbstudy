package web

import (
	"net/http"
	"net/url"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"

	"github.com/rohanthewiz/pbstudy/store"
	"github.com/rohanthewiz/pbstudy/study"
	"github.com/rohanthewiz/pbstudy/web/ui"
)

// The snapshot browser: open a snapshot from the sync folder's backups beside
// the live database, see which notes and sermons differ, and bring one back.
//
// # Why per-row, when a whole snapshot could be put back
//
// With sync on, a whole-file restore cannot undo a change that has already
// synced: the next import re-applies every file newer than the snapshot (see
// store/snapshot.go). The case the daily snapshots exist for, an offline edit
// that lost to the other machine's (N-008), is exactly that. Copying the one
// row out of the snapshot, as a new edit with a fresh clock, is what brings it
// back and carries it to every machine.
//
// # Request flow
//
//	GET  /snapshots                              every snapshot in the folder
//	GET  /snapshots/:name                        what differs from now
//	GET  /snapshots/:name/notes/:id              one note as it was
//	POST /snapshots/:name/notes/:id/restore      write it back (as=copy: beside)
//	GET  /snapshots/:name/sermons/:id            one sermon as it was
//	POST /snapshots/:name/sermons/:id/restore
//
// Every request opens its own private copy of the snapshot and deletes it
// before returning (store.OpenSnapshot). Nothing is cached between requests:
// the pages are visited rarely, a copy and open is milliseconds at this size
// (measured in the N-030 session doc), and a cache would need its own
// lifetime and eviction for the sake of a page nobody keeps open. The restore
// POSTs pass through syncOnWrite like every other write, which schedules the
// export that carries the restored version out.
//
// The browser reads only the sync folder's backups directory. A name in the
// URL is checked by store.SnapshotPath, which refuses anything but a plain
// *.bytdb file in that one directory, so a request cannot open an arbitrary
// path. With sync off there is no such directory, and the pages say so.

// handleSnapshots lists every snapshot in the backups folder.
func (s *Server) handleSnapshots(ctx rweb.Context) error {
	dir := s.cfg.SyncBackupsDir()
	page := ui.SnapshotList{Enabled: dir != "", Dir: dir}
	if dir != "" {
		files, err := store.ListSnapshots(dir)
		if err != nil {
			return s.renderError(ctx, http.StatusInternalServerError,
				"Cannot list snapshots", "The backups folder could not be read.", err)
		}
		page.Files = backupFiles(files)
	}
	return s.render(ctx, ui.Page{
		Title:       "Snapshots",
		Translation: s.defaultTranslation(),
		Body:        page,
	})
}

// handleSnapshotShow compares one snapshot with the live database.
func (s *Server) handleSnapshotShow(ctx rweb.Context) error {
	return s.withSnapshot(ctx, func(snap *store.Snapshot, file ui.BackupFile) error {
		notes, err := study.NoteVersions(snap.Study, s.store.Study)
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		sermons, err := study.SermonVersions(snap.Study, s.store.Study)
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		return s.render(ctx, ui.Page{
			Title:       "Snapshot " + file.Label(),
			Translation: s.defaultTranslation(),
			Body:        ui.SnapshotPage{File: file, Notes: notes, Sermons: sermons},
		})
	})
}

// handleSnapshotNote shows one note as the snapshot held it, beside what
// differs now.
func (s *Server) handleSnapshotNote(ctx rweb.Context) error {
	return s.withSnapshot(ctx, func(snap *store.Snapshot, file ui.BackupFile) error {
		v, ok, err := s.findNoteVersion(snap, ctx.Request().Param("id"))
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		if !ok {
			return s.notFound(ctx, "That note is not in this snapshot.")
		}

		// Markdown failures blank the body rather than the page, as on the
		// note page itself (handleNoteShow).
		thenHTML, err := study.RenderMarkdown(v.Then.BodyMD)
		if err != nil {
			logger.LogErr(err, "cannot render snapshot note markdown", "note", v.Then.ID)
			thenHTML = ""
		}
		nowHTML := ""
		if v.State == study.VersionChanged && v.Now != nil {
			if nowHTML, err = study.RenderMarkdown(v.Now.BodyMD); err != nil {
				logger.LogErr(err, "cannot render note markdown", "note", v.Now.ID)
				nowHTML = ""
			}
		}

		lost, err := study.LostTags(s.store.Study, v.Then.Tags)
		if err != nil {
			return s.studyUnavailable(ctx, err)
		}

		return s.render(ctx, ui.Page{
			Title:       v.Then.Title,
			Active:      ui.NavNotes,
			Translation: s.defaultTranslation(),
			Body: ui.SnapshotNote{
				File:        file,
				Version:     v,
				ThenHTML:    thenHTML,
				NowHTML:     nowHTML,
				LostTags:    lost,
				Translation: s.defaultTranslation(),
			},
		})
	})
}

// handleSnapshotNoteRestore writes the snapshot's version of a note into the
// live database as a new edit and opens the result.
//
// The form's "as" field picks the mode: "copy" writes a new note beside the
// live one, anything else replaces it. A note that has not changed since the
// snapshot has nothing to restore, so replacing it is a no-op that lands on
// the note; the buttons are not offered for one, but a stale page can still
// post.
func (s *Server) handleSnapshotNoteRestore(ctx rweb.Context) error {
	return s.withSnapshot(ctx, func(snap *store.Snapshot, file ui.BackupFile) error {
		v, ok, err := s.findNoteVersion(snap, ctx.Request().Param("id"))
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		if !ok {
			return s.notFound(ctx, "That note is not in this snapshot.")
		}

		asCopy := ctx.Request().FormValue("as") == "copy"
		if !asCopy && v.State == study.VersionSame {
			return ctx.Redirect(http.StatusSeeOther, ui.NoteURL(v.Then.ID))
		}

		rec := v.Then
		if asCopy {
			rec.Title = copyTitle(rec.Title, file)
		}
		id, err := study.RestoreNoteVersion(s.store.Study, rec, asCopy)
		if err != nil {
			return s.renderError(ctx, http.StatusInternalServerError,
				"Cannot restore note", "The study database could not be written.", err)
		}
		return ctx.Redirect(http.StatusSeeOther, ui.NoteURL(id))
	})
}

// handleSnapshotSermon shows one sermon as the snapshot held it.
func (s *Server) handleSnapshotSermon(ctx rweb.Context) error {
	return s.withSnapshot(ctx, func(snap *store.Snapshot, file ui.BackupFile) error {
		v, ok, err := s.findSermonVersion(snap, ctx.Request().Param("id"))
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		if !ok {
			return s.notFound(ctx, "That sermon is not in this snapshot.")
		}

		translation := s.defaultTranslation()

		// Note sections are labelled with the note's title as the snapshot
		// held it: this page shows the outline as it was. A note the snapshot
		// itself had already lost reads as missing, as on the builder.
		var noteIDs []string
		for _, sec := range v.Then.Outline {
			if sec.Kind == study.KindNote && sec.NoteID != "" {
				noteIDs = append(noteIDs, sec.NoteID)
			}
		}
		referenced, err := study.NotesByIDs(snap.Study, noteIDs)
		if err != nil {
			logger.LogErr(err, "cannot resolve snapshot outline notes", "sermon", v.Then.ID)
			referenced = map[string]study.Note{}
		}
		rows := make([]ui.OutlineRow, 0, len(v.Then.Outline))
		for _, sec := range v.Then.Outline {
			row := ui.OutlineRow{
				Section: sec,
				Label:   study.DescribeSection(sec),
				Href:    ui.SectionHref(sec, translation),
			}
			if sec.Kind == study.KindNote {
				if note, ok := referenced[sec.NoteID]; ok {
					row.Label = note.Title
					// The note as the snapshot held it, not the live one:
					// it is the version this outline was built against,
					// and the live note may be gone.
					row.Href = ui.SnapshotNoteURL(file.Name, sec.NoteID)
				} else {
					row.Label = "This note had been deleted."
					row.Href = ""
					row.Missing = true
				}
			}
			rows = append(rows, row)
		}

		draftHTML := ""
		if v.Then.DraftMD != "" {
			if draftHTML, err = study.RenderMarkdown(v.Then.DraftMD); err != nil {
				logger.LogErr(err, "cannot render snapshot sermon draft", "sermon", v.Then.ID)
				draftHTML = ""
			}
		}

		return s.render(ctx, ui.Page{
			Title:       v.Then.Title,
			Active:      ui.NavSermons,
			Translation: translation,
			Body: ui.SnapshotSermon{
				File:      file,
				Version:   v,
				Rows:      rows,
				DraftHTML: draftHTML,
				Drafting:  s.drafts.running(v.Then.ID),
			},
		})
	})
}

// handleSnapshotSermonRestore is handleSnapshotNoteRestore for a sermon.
//
// Replacing a sermon that is being drafted right now is refused: the
// generator saves its draft when it finishes, over whatever the row then
// holds, so the restored draft would be silently lost a minute later. A copy
// is a different row and is always allowed.
func (s *Server) handleSnapshotSermonRestore(ctx rweb.Context) error {
	return s.withSnapshot(ctx, func(snap *store.Snapshot, file ui.BackupFile) error {
		v, ok, err := s.findSermonVersion(snap, ctx.Request().Param("id"))
		if err != nil {
			return s.snapshotUnreadable(ctx, err)
		}
		if !ok {
			return s.notFound(ctx, "That sermon is not in this snapshot.")
		}

		asCopy := ctx.Request().FormValue("as") == "copy"
		if !asCopy && v.State == study.VersionSame {
			return ctx.Redirect(http.StatusSeeOther, ui.SermonURL(v.Then.ID))
		}
		if !asCopy && s.drafts.running(v.Then.ID) {
			return s.renderError(ctx, http.StatusConflict, "A draft is being written",
				"This sermon is being drafted right now, and the draft would be saved over "+
					"the restored version when it finishes. Wait for it to finish, then try "+
					"again, or restore the snapshot's version as a new sermon.", nil)
		}

		rec := v.Then
		if asCopy {
			rec.Title = copyTitle(rec.Title, file)
		}
		id, err := study.RestoreSermonVersion(s.store.Study, rec, asCopy)
		if err != nil {
			return s.renderError(ctx, http.StatusInternalServerError,
				"Cannot restore sermon", "The study database could not be written.", err)
		}
		return ctx.Redirect(http.StatusSeeOther, ui.SermonURL(id))
	})
}

// --- shared plumbing -------------------------------------------------------

// withSnapshot resolves the :name parameter to a file in the backups folder,
// opens a private copy of it for the length of fn, and deletes the copy
// afterwards. A name that is refused, or names nothing, is a 404.
func (s *Server) withSnapshot(ctx rweb.Context,
	fn func(snap *store.Snapshot, file ui.BackupFile) error) error {

	dir := s.cfg.SyncBackupsDir()
	if dir == "" {
		return s.notFound(ctx, "Sync is off, so there is no snapshot folder to read. "+
			"A snapshot written elsewhere can be put back whole with `pbstudy restore <file>`.")
	}

	name := snapshotParam(ctx)
	path, err := store.SnapshotPath(dir, name)
	if err != nil {
		return s.notFound(ctx, "There is no snapshot by that name in "+dir+". "+
			"It may have been pruned; the newest are kept.")
	}

	snap, err := store.OpenSnapshot(path)
	if err != nil {
		return s.renderError(ctx, http.StatusInternalServerError, "Cannot open snapshot",
			"The snapshot file could not be read as a study database. It may be damaged, "+
				"or still arriving from another machine.", err)
	}
	defer func() {
		if err := snap.Close(); err != nil {
			logger.LogErr(err, "cannot clean up snapshot copy", "snapshot", path)
		}
	}()

	file := ui.BackupFile{Name: name}
	file.Taken, _ = store.SnapshotTaken(name)
	return fn(snap, file)
}

// snapshotParam reads the :name segment. Snapshot names pbstudy mints are
// URL-safe, but a renamed keepsake or a sync conflict copy
// ("study-… 2.bytdb") may carry a space or other escaped characters, and the
// router hands the segment over as it appeared in the URL.
func snapshotParam(ctx rweb.Context) string {
	raw := ctx.Request().Param("name")
	if name, err := url.PathUnescape(raw); err == nil {
		return name
	}
	return raw
}

// snapshotUnreadable is the failure page for a snapshot that opened but could
// not be queried, or a live database that could not be read beside it.
func (s *Server) snapshotUnreadable(ctx rweb.Context, err error) error {
	return s.renderError(ctx, http.StatusInternalServerError, "Cannot compare snapshot",
		"The snapshot or the live study database could not be read.", err)
}

// findNoteVersion compares the whole snapshot and picks out one note.
//
// Comparing everything to show one row is wasteful on paper and free in
// practice: the whole-table export is what sync runs on every pass, and it
// keeps the version on this page identical to the one the list linked from.
func (s *Server) findNoteVersion(snap *store.Snapshot, id string) (study.NoteVersion, bool, error) {
	versions, err := study.NoteVersions(snap.Study, s.store.Study)
	if err != nil {
		return study.NoteVersion{}, false, err
	}
	for _, v := range versions {
		if v.Then.ID == id {
			return v, true, nil
		}
	}
	return study.NoteVersion{}, false, nil
}

// findSermonVersion is findNoteVersion for sermons.
func (s *Server) findSermonVersion(snap *store.Snapshot, id string) (study.SermonVersion, bool, error) {
	versions, err := study.SermonVersions(snap.Study, s.store.Study)
	if err != nil {
		return study.SermonVersion{}, false, err
	}
	for _, v := range versions {
		if v.Then.ID == id {
			return v, true, nil
		}
	}
	return study.SermonVersion{}, false, nil
}

// copyTitle names a version restored as a copy, so it is told apart from the
// live one in every list: "Grace abounding (snapshot 28 Nov 2026)".
func copyTitle(title string, file ui.BackupFile) string {
	when := file.Name
	if !file.Taken.IsZero() {
		when = file.Taken.Local().Format("2 Jan 2006")
	}
	return title + " (snapshot " + when + ")"
}

// backupFiles adapts store's listing for the view, which does not import
// store.
func backupFiles(in []store.SnapshotInfo) []ui.BackupFile {
	out := make([]ui.BackupFile, 0, len(in))
	for _, f := range in {
		out = append(out, ui.BackupFile{Name: f.Name, Size: f.Size, Taken: f.Taken})
	}
	return out
}
