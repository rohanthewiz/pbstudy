// Package web wires the HTTP surface: routes, handlers, and the rendering
// helpers that turn a ui component into a response.
package web

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"sync"
	"time"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
	"github.com/rohanthewiz/rweb/middleware/stylus"
	"github.com/rohanthewiz/serr"

	"github.com/rohanthewiz/go-styl/stylserve"

	"github.com/rohanthewiz/pbstudy/assets"
	"github.com/rohanthewiz/pbstudy/cfg"
	"github.com/rohanthewiz/pbstudy/store"
	"github.com/rohanthewiz/pbstudy/syncer"
	"github.com/rohanthewiz/pbstudy/web/ui"
)

// Server holds what every handler needs. Handlers are methods on it rather
// than closures over globals, so the whole app is constructible in a test
// with a temporary data directory.
type Server struct {
	cfg   cfg.Config
	store *store.Store
	rweb  *rweb.Server
	// drafts is the only mutable server-wide state: which sermons are being
	// drafted right now, so a reconnecting EventSource cannot start a second
	// generation for the same one. See drafts.go.
	drafts *draftJobs
	// aiEndpoint overrides the Anthropic API URL. Empty everywhere but the
	// end-to-end drafting test; see Server.draftClient.
	aiEndpoint string
	// draftStall is how long a draft event waits for the browser before the
	// generator concludes it has gone. Per-server rather than a package
	// variable so a test can shorten its own server's without racing another
	// server's in-flight goroutines. See defaultDraftStall.
	draftStall time.Duration
	// sync reconciles the study database with the sync directory. Nil when no
	// sync directory is configured — sync is optional, and every handler that
	// touches it checks first rather than the app refusing to start.
	sync *syncer.Syncer
	// hosts is the set of names the server answers to. See host.go.
	hosts hostAllowlist
	// lastSync holds the report from the most recent manual run (and the
	// result of the most recent backup) so the settings page can show it after
	// the POST's redirect. Guarded because a debounced export and a request
	// can touch it at once.
	lastSync   syncOutcome
	lastSyncMu sync.RWMutex
}

// syncOutcome is what the settings page shows after a sync or backup action.
// One slot for both, because they are the same kind of thing from the page's
// point of view: something the user pressed a button for, whose result they now
// need to see.
type syncOutcome struct {
	At      time.Time
	Report  syncer.Report
	Problem string
	// Backup is the path written by the backup button, when that is what ran.
	Backup string
}

// New builds the server and registers all routes.
//
// sync may be nil, which is what "no sync directory configured" looks like all
// the way down: the settings page says so, the routes report it, and nothing
// else in the app changes behaviour.
func New(conf cfg.Config, st *store.Store, sync *syncer.Syncer) (*Server, error) {
	s := &Server{
		cfg:   conf,
		store: st,
		rweb: rweb.NewServer(rweb.ServerOptions{
			Address: conf.Address(),
			Verbose: true,
		}),
		drafts:     newDraftJobs(),
		draftStall: defaultDraftStall,
		sync:       sync,
		hosts:      newHostAllowlist(conf.ExtraHosts),
	}

	s.rweb.Use(rweb.RequestInfo)
	// First of the guards: a request for a name that is not ours (DNS
	// rebinding) is refused before anything reads or writes. See host.go.
	s.rweb.Use(s.guardHost)
	// Before syncOnWrite, so a refused request never reaches a handler and
	// never schedules an export. See origin.go.
	s.rweb.Use(s.guardCrossOrigin)
	s.rweb.Use(s.syncOnWrite)

	if err := s.registerRoutes(); err != nil {
		return nil, err
	}
	return s, nil
}

// syncOnWrite schedules a debounced export after any successful mutation.
//
// One middleware rather than a call at the end of a dozen handlers. Every
// mutation in this app is a POST that ends in a redirect or a re-render, and
// every future one will be too, so the hook belongs where that rule lives
// instead of in each handler that happens to remember it. The debounce is what
// makes this cheap: three outline edits in five seconds are one export.
//
// Failed requests are excluded — a 4xx/5xx wrote nothing worth publishing —
// and Touch itself never blocks, so nothing here is on the response's critical
// path.
func (s *Server) syncOnWrite(ctx rweb.Context) error {
	err := ctx.Next()

	if s.sync != nil && ctx.Request().Method() == http.MethodPost &&
		err == nil && ctx.Response().Status() < 400 {
		s.sync.Touch()
	}
	return err
}

// Run starts listening. It blocks until the server stops.
func (s *Server) Run() error {
	logger.Info("pbstudy listening", "address", s.cfg.Address(),
		"dataDir", s.cfg.DataDir)
	// Say which side of the N-027 trade-off this run is on. Loopback is the
	// default, so the hint is how to reach it from a phone; anything else is
	// a deliberate choice, but one worth a warning on every start, since the
	// laptop may since have joined a network the choice was not made for.
	if s.cfg.LoopbackOnly() {
		logger.Info("reachable from this machine only; set " + cfg.EnvBind +
			"=0.0.0.0 to open it to the local network")
	} else {
		logger.Warn("reachable from the network with no login: anyone who can reach "+
			"this port can read and change the notes and use the AI draft",
			cfg.EnvBind, s.cfg.Bind)
	}
	if err := s.rweb.Run(); err != nil {
		return serr.Wrap(err, "server stopped")
	}
	return nil
}

func (s *Server) registerRoutes() error {
	// --- static assets ----------------------------------------------------
	// Stylus sources compile on first request and are then served from an
	// ETag-validated cache, so the second load of a page is a 304.
	styles, err := assets.Styles()
	if err != nil {
		return err
	}
	s.rweb.Get("/css/*path", stylus.Handler(stylserve.Options{FS: styles}))

	js, err := assets.JS()
	if err != nil {
		return err
	}
	s.rweb.Get("/js/*path", s.serveJS(js))

	// --- pages ------------------------------------------------------------
	s.rweb.Get("/", s.handleDashboard)

	// /read with no location lands on the default; /read/go is where the
	// book/chapter picker posts. Both redirect to a canonical
	// /read/:translation/:book/:chapter URL so every reader state is
	// bookmarkable and shareable.
	s.rweb.Get("/read", s.handleReadDefault)
	s.rweb.Get("/read/go", s.handleReadGo)
	s.rweb.Get("/read/:translation/:book/:chapter", s.handleRead)

	s.rweb.Get("/verse/:book/:chapter/:verse", s.handleVerse)

	s.rweb.Get("/search", s.handleSearch)
	s.rweb.Get("/settings", s.handleSettings)

	// --- notes ------------------------------------------------------------
	// Every mutation is a POST that ends in a redirect (303), so a refresh
	// after saving re-renders the note rather than re-submitting the form.
	// /notes/new is registered before /notes/:id; rweb resolves the static
	// segment first, so "new" is never read as an id.
	s.rweb.Get("/notes", s.handleNotes)
	s.rweb.Get("/notes/new", s.handleNoteNew)
	s.rweb.Post("/notes", s.handleNoteCreate)
	s.rweb.Get("/notes/:id", s.handleNoteShow)
	s.rweb.Get("/notes/:id/edit", s.handleNoteEdit)
	s.rweb.Post("/notes/:id", s.handleNoteUpdate)
	s.rweb.Post("/notes/:id/delete", s.handleNoteDelete)
	s.rweb.Post("/notes/:id/restore", s.handleNoteRestore)

	// --- tags -------------------------------------------------------------
	// No create route: tags come into being by being typed into a note.
	s.rweb.Get("/tags", s.handleTags)
	s.rweb.Get("/tags/:id", s.handleTagShow)
	s.rweb.Post("/tags/:id/descrip", s.handleTagDescrip)
	s.rweb.Post("/tags/:id/delete", s.handleTagDelete)

	// --- cross-references -------------------------------------------------
	// No index page: a cross-reference is only meaningful at one of its ends,
	// so it is created and removed from the verse hub it belongs to.
	s.rweb.Post("/xrefs", s.handleXrefCreate)
	s.rweb.Post("/xrefs/:id/delete", s.handleXrefDelete)

	// --- sermons ----------------------------------------------------------
	// Outline sections are addressed by their own id rather than their
	// position, so a button clicked on a page that has since been reordered
	// still moves the row it was rendered against — see study.Section.ID.
	s.rweb.Get("/sermons", s.handleSermons)
	s.rweb.Post("/sermons", s.handleSermonCreate)
	s.rweb.Get("/sermons/:id", s.handleSermonShow)
	s.rweb.Post("/sermons/:id", s.handleSermonRename)
	s.rweb.Post("/sermons/:id/delete", s.handleSermonDelete)
	s.rweb.Post("/sermons/:id/restore", s.handleSermonRestore)

	s.rweb.Post("/sermons/:id/sections", s.handleSectionAdd)
	s.rweb.Post("/sermons/:id/sections/:sectionId/edit", s.handleSectionEdit)
	s.rweb.Post("/sermons/:id/sections/:sectionId/move", s.handleSectionMove)
	s.rweb.Post("/sermons/:id/sections/:sectionId/delete", s.handleSectionDelete)

	s.rweb.Get("/sermons/:id/export.md", s.handleSermonExportMD)
	s.rweb.Get("/sermons/:id/export.html", s.handleSermonExportHTML)
	// The stored AI draft, as opposed to the outline the two exports carry.
	// Registered with the exports, not with the drafting routes below, and
	// works with no API key: a draft synced from another machine, or written
	// before the key was removed, is still the user's to keep.
	s.rweb.Get("/sermons/:id/draft.md", s.handleSermonDraftMD)

	// Drafting is two requests on purpose: the POST validates and redirects,
	// and the generation starts when the browser opens the stream. One
	// request, one goroutine, one channel — so no event is produced before
	// there is a reader for it. See handleSermonDraftStream.
	s.rweb.Post("/sermons/:id/draft", s.handleSermonDraft)
	s.rweb.Get("/sermons/:id/draft/stream", s.handleSermonDraftStream)

	// --- recently deleted -------------------------------------------------
	// Lists tombstoned notes and sermons. The restores are registered beside
	// the deletes they undo, above. See study/trash.go.
	s.rweb.Get("/deleted", s.handleDeleted)

	// --- snapshots --------------------------------------------------------
	// Read a snapshot from the sync folder's backups beside the live
	// database, and bring one note or sermon back from it as a new edit.
	// See handlers_snapshots.go for why this is per row.
	s.rweb.Get("/snapshots", s.handleSnapshots)
	s.rweb.Get("/snapshots/:name", s.handleSnapshotShow)
	s.rweb.Get("/snapshots/:name/notes/:id", s.handleSnapshotNote)
	s.rweb.Post("/snapshots/:name/notes/:id/restore", s.handleSnapshotNoteRestore)
	s.rweb.Get("/snapshots/:name/sermons/:id", s.handleSnapshotSermon)
	s.rweb.Post("/snapshots/:name/sermons/:id/restore", s.handleSnapshotSermonRestore)

	// --- sync -------------------------------------------------------------
	// Both are POST-then-redirect: the result is held on the server and shown
	// on the settings page, so a refresh after a sync re-reads the report
	// rather than running a second one.
	s.rweb.Post("/sync/run", s.handleSyncRun)
	s.rweb.Post("/backup", s.handleBackup)

	return nil
}

// serveJS serves the embedded scripts.
//
// Hand-rolled rather than routed through a static-file middleware: there is
// exactly one script, it lives in the binary, and this way the path handling
// is explicit — the wildcard is cleaned and forced relative, so no request
// can escape the embedded root.
func (s *Server) serveJS(fsys fs.FS) rweb.Handler {
	return func(ctx rweb.Context) error {
		name := path.Clean("/" + ctx.Request().PathParam("path"))[1:]
		if name == "" || name == "." {
			return s.notFound(ctx, "no script named")
		}

		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return s.notFound(ctx, "no such script: "+name)
		}

		res := ctx.Response()
		res.SetHeader("Content-Type", "application/javascript; charset=utf-8")
		// The script is compiled into the binary, so its content cannot
		// change without a restart — but a long max-age would outlive the
		// binary across upgrades. Revalidation keeps it honest and costs
		// one conditional request.
		res.SetHeader("Cache-Control", "no-cache")

		// The validator that makes the sentence above true. "no-cache" tells
		// the browser to revalidate before reusing its copy, but with nothing
		// to revalidate against (no ETag, no Last-Modified) it can only fetch
		// the whole file again, on every page:
		//
		//	without ETag:  GET /js/app.js              -> 200 + full body, always
		//	with ETag:     GET /js/app.js
		//	               If-None-Match: "<hash>"     -> 304, no body
		//
		// The tag is a hash of the bytes served, so a new binary with a
		// changed script answers 200 on its own; there is no version to bump.
		// Hashing per request rather than caching the tags: there are two
		// scripts of a few kilobytes, and a map with a mutex would cost more
		// to read than this does to compute. The comparison is the same exact
		// match the stylesheet handler (rweb's stylus middleware) makes.
		etag := scriptETag(body)
		res.SetHeader("ETag", etag)
		if ctx.Request().Header("If-None-Match") == etag {
			ctx.SetStatus(http.StatusNotModified)
			return nil
		}
		return ctx.Bytes(body)
	}
}

// scriptETag is a strong ETag for an embedded script: the first half of its
// SHA-256, quoted as the header requires. Sixteen bytes is far more than is
// needed to tell two builds of one file apart.
func scriptETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// --- rendering helpers ----------------------------------------------------

// render writes a full page. The builder comes from element's pool because
// every page render allocates one and they are short-lived.
func (s *Server) render(ctx rweb.Context, page ui.Page) error {
	b := element.AcquireBuilder()
	defer element.ReleaseBuilder(b)

	page.Render(b)
	return ctx.WriteHTMLBytes(b.Bytes())
}

// renderError writes an error page at the given status. The error is logged
// with its full serr context; the page shows only the human-readable detail,
// since this is a local app but stack detail still belongs in the log.
func (s *Server) renderError(ctx rweb.Context, status int, heading, detail string, err error) error {
	if err != nil {
		logger.LogErr(err, "request failed", "status", status, "path", ctx.Request().Path())
	}

	ctx.SetStatus(status)
	return s.render(ctx, ui.Page{
		Title: heading,
		Body: ui.ErrorPage{
			Status:  status,
			Heading: heading,
			Detail:  detail,
		},
	})
}

// notFound is the common 404 path.
func (s *Server) notFound(ctx rweb.Context, detail string) error {
	return s.renderError(ctx, http.StatusNotFound, "Not found", detail, nil)
}

// The comingSoon placeholder handler that stood in for /sermons is gone: every
// nav destination now resolves to a real page.
