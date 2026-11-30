// Command browsercheck checks, in a real Chrome, the parts of pbstudy that
// only a browser can exercise: today, the unsaved-text guard in
// assets/js/app.js (N-037). It covers the prompt on leaving a page with
// unsaved typing, its absence when nothing was typed, and Cmd/Ctrl+S.
//
// Run it from anywhere inside the repository:
//
//	cd tools/browsercheck && go run .
//	go run . -show          # a visible window, so the dialogs can be watched
//
// What it does:
//
//	go build pbstudy ──▶ start it on a free port, throwaway data dir,
//	                     sync and AI switched off
//	launch Chrome    ──▶ separate profile, headless unless -show
//	run scenarios    ──▶ trusted clicks / key presses over DevTools;
//	                     each "Leave site?" dialog arrives as
//	                     Page.javascriptDialogOpening{type: beforeunload}
//	                     and is answered Cancel or Leave, as a person would
//	tear down        ──▶ close Chrome, stop the server, delete the temp dir
//
// Design choices:
//
//   - Its own module (this directory has its own go.mod), so go-rod and its
//     dependencies never enter pbstudy's go.mod, and `go build ./...` at the
//     repository root does not build this directory.
//   - It always starts its own server rather than taking a URL. One scenario
//     saves a note with Cmd+S, and that must never land in someone's real
//     notes or, through the sync folder, on their other machines.
//   - It drives a separate Chrome over the DevTools protocol, not the user's
//     browser through an extension. A beforeunload dialog is modal: in an
//     extension-driven tab it blocks every further command, whereas DevTools
//     reports it as an event and can answer it.
//   - All input is trusted (Input.dispatchMouseEvent / dispatchKeyEvent).
//     Chrome shows a beforeunload dialog only to a page the user has
//     interacted with (sticky activation). Script-made events such as
//     el.click() would not count, so the check would pass for the wrong
//     reason or fail for one.
//   - Headless Chrome opens the same dialog but does not draw it. -show runs a
//     visible window and pauses on each dialog before answering it.
//
// Safari is not covered. Driving it needs Safari's Remote Automation setting
// switched on by hand, so that check is done by a person (see N-037 in
// ai_docs/todo/next-list.md).
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

const modulePath = "github.com/rohanthewiz/pbstudy"

// Selectors shared by the scenarios. They name what the templates in web/ui
// render: the top navigation, the full note editor (notes.go) and the verse
// hub's quick note (verse.go).
const (
	navRead      = `nav.site-nav a[href="/read"]`
	noteBody     = `form.note-editor textarea[name=body]`
	noteRefs     = `form.note-editor input[name=refs]`
	noteSave     = `form.note-editor button[type=submit]`
	quickSummary = `details.quick-add > summary`
	quickBody    = `details.quick-add form[data-guard-unsaved] textarea`
)

func main() {
	chromeFlag := flag.String("chrome", "", "path to the Chrome binary (default: the installed Google Chrome)")
	repoFlag := flag.String("repo", "", "pbstudy repository root (default: found by walking up from the working directory)")
	show := flag.Bool("show", false, "run Chrome in a visible window and pause on each dialog")
	flag.Parse()

	failures, err := run(*chromeFlag, *repoFlag, *show)
	if err != nil {
		fmt.Fprintln(os.Stderr, "browsercheck:", err)
		os.Exit(2)
	}
	fmt.Printf("\n%d failure(s)\n", failures)
	if failures > 0 {
		os.Exit(1)
	}
}

// run owns every resource (temp dir, server, browser) and releases them in
// defers. Main must not os.Exit before those defers run, and a panic from a
// rod Must* call unwinds through them too, so the server is not left running
// after a crash.
func run(chromeBin, repo string, show bool) (failures int, err error) {
	if repo == "" {
		if repo, err = findRepo(); err != nil {
			return 0, err
		}
	}
	if chromeBin == "" {
		if chromeBin, err = findChrome(); err != nil {
			return 0, err
		}
	}

	tmp, err := os.MkdirTemp("", "pbstudy-browsercheck-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	base, stopServer, err := startServer(repo, tmp)
	if err != nil {
		return 0, err
	}
	defer stopServer()

	// Leakless is off: it is a helper binary whose only job is to kill
	// Chrome if this process dies, and on macOS an unsigned helper unpacked
	// to a temp dir is a needless source of security prompts. The deferred
	// Close below covers the normal and panic paths.
	l := launcher.New().
		Bin(chromeBin).
		Headless(!show).
		Leakless(false).
		UserDataDir(filepath.Join(tmp, "chrome-profile"))
	controlURL, err := l.Launch()
	if err != nil {
		return 0, fmt.Errorf("launch Chrome: %w", err)
	}
	b := rod.New().ControlURL(controlURL).MustConnect()
	defer func() { _ = b.Close(); l.Cleanup() }()

	fmt.Println("Browser:", b.MustVersion().Product)
	fmt.Println("Server: ", base)

	c := &checker{b: b, base: base, show: show}
	for _, s := range []func(){
		c.noTyping,
		c.linkClick,
		c.back,
		c.saveShortcut,
		c.rejectedSave,
		c.quickNote,
		c.closeTab,
	} {
		c.scenario(s)
	}
	return c.failures, nil
}

// ---- scenarios --------------------------------------------------------------

type checker struct {
	b        *rod.Browser
	base     string
	show     bool
	failures int
}

func (c *checker) check(ok bool, what string) {
	mark := "PASS"
	if !ok {
		mark = "FAIL"
		c.failures++
	}
	fmt.Printf("  %s  %s\n", mark, what)
}

// scenario runs one scenario and turns a panic from a rod Must* call (an
// element that never appeared, the tab's deadline) into a FAIL line.
// Without this, one broken scenario stops the run, and the scenarios after
// it, which may well pass, never report. The scenario's own deferred
// discard still runs while the panic unwinds, so its tab is closed.
func (c *checker) scenario(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			c.check(false, fmt.Sprintf("scenario aborted: %v", r))
		}
	}()
	fn()
}

// textIs checks a field's value and prints what was actually there, which
// is the first thing anyone debugging a failure needs.
func (c *checker) textIs(t *tab, selector, want, what string) {
	got := t.value(selector)
	c.check(got == want, fmt.Sprintf("%s (%q)", what, got))
}

// A control case. The link click below is the same click that raises the
// dialog in linkClick, so "no dialog" here shows that the guard asks only
// because of the typing, not because of how the link was clicked.
func (c *checker) noTyping() {
	fmt.Println("A. fresh editor, nothing typed, click the Read nav link")
	t := c.open("/notes/new")
	defer t.discard()
	t.clickAsync(navRead)
	e := t.waitDialog(2 * time.Second)
	c.check(e == nil, "no dialog ("+dialogType(e)+")")
	if e != nil {
		t.answer(true)
	}
	u := t.waitURL(contains("/read"), 3*time.Second)
	c.check(strings.Contains(u, "/read"), "navigated to "+u)
}

// The main case. Cancel must keep the page with its text. Leave must go, and
// the guard must ask again on the second attempt (it is not one-shot).
func (c *checker) linkClick() {
	fmt.Println("B. type in a note, click the Read nav link, press Cancel; again, press Leave")
	t := c.open("/notes/new")
	defer t.discard()
	t.typeInto(noteBody, "grace upon grace")

	t.clickAsync(navRead)
	e := t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog on the first click ("+dialogType(e)+")")
	if e != nil {
		t.answer(false)
	}
	t.settle()
	c.check(strings.HasSuffix(t.url(), "/notes/new"), "Cancel stayed on "+t.url())
	c.textIs(t, noteBody, "grace upon grace", "text intact after Cancel")

	t.clickAsync(navRead)
	e = t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog on the second click ("+dialogType(e)+")")
	if e != nil {
		t.answer(true)
	}
	u := t.waitURL(contains("/read"), 3*time.Second)
	c.check(strings.Contains(u, "/read"), "Leave went to "+u)
}

// Back is a browser-initiated navigation: no page script runs to start it,
// so this is the path that relies wholly on the browser asking.
// Page.navigateToHistoryEntry is what the Back button does.
func (c *checker) back() {
	fmt.Println("C. type in a note, go Back, press Cancel")
	t := c.open("/notes")
	defer t.discard()
	t.p.MustNavigate(c.base + "/notes/new").MustWaitLoad()
	t.typeInto(noteBody, "back button")

	hist, err := proto.PageGetNavigationHistory{}.Call(t.p)
	if err != nil || hist.CurrentIndex < 1 {
		c.check(false, fmt.Sprintf("read history: %v", err))
		return
	}
	prev := hist.Entries[hist.CurrentIndex-1]
	go func() { _ = proto.PageNavigateToHistoryEntry{EntryID: prev.ID}.Call(t.p) }()

	e := t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog ("+dialogType(e)+")")
	if e != nil {
		t.answer(false)
	}
	t.settle()
	c.check(strings.HasSuffix(t.url(), "/notes/new"), "Cancel stayed on "+t.url())
	c.textIs(t, noteBody, "back button", "text intact after Cancel")
}

// Cmd+S (Ctrl+S off macOS, as a person there would press it) submits the
// form. The submit is the one way off the page that must not ask.
func (c *checker) saveShortcut() {
	fmt.Println("D. type a note, press Cmd/Ctrl+S")
	t := c.open("/notes/new")
	defer t.discard()
	t.typeInto(noteBody, "saved with the keyboard")

	mod := input.ControlLeft
	if runtime.GOOS == "darwin" {
		mod = input.MetaLeft
	}
	go func() { _ = t.p.KeyActions().Press(mod).Type('s').Do() }()

	e := t.waitDialog(2 * time.Second)
	c.check(e == nil, "no dialog ("+dialogType(e)+")")
	if e != nil {
		t.answer(true)
	}
	saved := func(u string) bool {
		return strings.Contains(u, "/notes/") && !strings.HasSuffix(u, "/notes/new")
	}
	u := t.waitURL(saved, 3*time.Second)
	c.check(saved(u), "landed on "+u)
	t.p.MustWaitLoad()
	c.check(strings.Contains(t.p.MustElement("body").MustText(), "saved with the keyboard"),
		"the saved note shows the text")
}

// A save the server refuses comes back as a fresh page with the typed text
// in it and data-guard-unsaved="dirty". Nothing has been typed into that new
// page, yet its text exists nowhere else, so leaving must ask. The link click
// itself gives the page the user activation Chrome requires.
func (c *checker) rejectedSave() {
	fmt.Println("E. save a note with a bad reference, then click the Read nav link without typing")
	t := c.open("/notes/new")
	defer t.discard()
	t.typeInto(noteRefs, "Xyzzy 99")
	t.typeInto(noteBody, "rejected text")
	t.p.MustElement(noteSave).MustClick()
	t.p.MustWaitLoad()
	notice, err := t.p.Timeout(3 * time.Second).Element(".notice")
	c.check(err == nil && strings.Contains(notice.MustText(), "Not saved"), "the server refused the save")

	t.clickAsync(navRead)
	e := t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog with nothing typed ("+dialogType(e)+")")
	if e != nil {
		t.answer(false)
	}
	t.settle()
	c.textIs(t, noteBody, "rejected text", "text intact after Cancel")
}

// The verse hub's quick note is the second guarded form. It sits in a
// collapsed <details>, so open it first, as a person would.
func (c *checker) quickNote() {
	fmt.Println("F. verse hub quick note: type, click the Read nav link, press Leave")
	t := c.open("/verse/43/3/16?t=kjv")
	defer t.discard()
	t.p.MustElement(quickSummary).MustClick()
	t.typeInto(quickBody, "quick thought")

	t.clickAsync(navRead)
	e := t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog ("+dialogType(e)+")")
	if e != nil {
		t.answer(true)
	}
	u := t.waitURL(contains("/read"), 3*time.Second)
	c.check(strings.Contains(u, "/read"), "Leave went to "+u)
}

// Page.close runs beforeunload the way closing a tab does. Target.closeTarget,
// used by discard, skips it.
func (c *checker) closeTab() {
	fmt.Println("G. type in a note, close the tab, press Cancel; close again, press Leave")
	t := c.open("/notes/new")
	defer t.discard() // no-op once the tab has really closed
	t.typeInto(noteBody, "closing")

	go func() { _ = proto.PageClose{}.Call(t.p) }()
	e := t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog on the first close ("+dialogType(e)+")")
	if e != nil {
		t.answer(false)
	}
	t.settle()
	c.textIs(t, noteBody, "closing", "Cancel kept the tab and its text")

	go func() { _ = proto.PageClose{}.Call(t.p) }()
	e = t.waitDialog(3 * time.Second)
	c.check(isBeforeUnload(e), "dialog on the second close ("+dialogType(e)+")")
	if e != nil {
		t.answer(true)
	}
}

// ---- one browser tab --------------------------------------------------------

// tab is a page with its dialog events funnelled into a channel.
//
// Anything that needs the renderer (a click's input event, an evaluation)
// can block while a beforeunload dialog is open. So every action that might
// raise one runs in a goroutine, and the scenario waits on this channel
// instead. Queries that only need the browser process (url) keep working
// while a dialog is up.
type tab struct {
	p       *rod.Page
	b       *rod.Browser
	show    bool
	dialogs chan *proto.PageJavascriptDialogOpening
}

// tabDeadline bounds everything one scenario does in its tab. rod's Must*
// lookups otherwise wait forever for an element. In a failing run the tab
// is often on the wrong page, where that element never appears, and the
// whole run would hang instead of reporting. A scenario takes a few seconds
// (about ten with -show), so 30s is slack, not a tuning knob.
const tabDeadline = 30 * time.Second

func (c *checker) open(path string) *tab {
	t := &tab{
		p:       c.b.MustPage("").Timeout(tabDeadline),
		b:       c.b,
		show:    c.show,
		dialogs: make(chan *proto.PageJavascriptDialogOpening, 4),
	}
	// Subscribe before the first navigation so no dialog can be missed.
	// EachEvent enables the Page domain itself.
	go t.p.EachEvent(func(e *proto.PageJavascriptDialogOpening) { t.dialogs <- e })()
	t.p.MustNavigate(c.base + path).MustWaitLoad()
	return t
}

// discard closes the tab without running beforeunload, so a scenario that
// ends with unsaved text cannot leave a dialog open for the next one.
func (t *tab) discard() {
	_, _ = proto.TargetCloseTarget{TargetID: t.p.TargetID}.Call(t.b)
}

func (t *tab) url() string {
	info, err := t.p.Info()
	if err != nil {
		return "error: " + err.Error()
	}
	return info.URL
}

// waitDialog returns the next dialog, or nil if none opens within d.
func (t *tab) waitDialog(d time.Duration) *proto.PageJavascriptDialogOpening {
	select {
	case e := <-t.dialogs:
		return e
	case <-time.After(d):
		return nil
	}
}

// answer presses Leave (true) or Cancel (false). With -show it waits first,
// so the dialog is on screen long enough to be seen.
func (t *tab) answer(leave bool) {
	if t.show {
		time.Sleep(1500 * time.Millisecond)
	}
	if err := (proto.PageHandleJavaScriptDialog{Accept: leave}).Call(t.p); err != nil {
		fmt.Println("  answer dialog:", err)
	}
}

// settle gives a cancelled navigation time to be abandoned before the page
// is inspected. There is no event for "a navigation did not happen".
func (t *tab) settle() { time.Sleep(500 * time.Millisecond) }

// waitURL polls until the URL satisfies ok or d passes, and returns the last
// URL seen either way, so a failure message can show where the tab ended up.
func (t *tab) waitURL(ok func(string) bool, d time.Duration) string {
	end := time.Now().Add(d)
	for {
		u := t.url()
		if ok(u) || time.Now().After(end) {
			return u
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// typeInto clicks the field (a real click, which also gives the page user
// activation) and types the text one key at a time, so keydown and input
// events fire as they do for a person. Text is limited to characters on
// rod's US key map: letters, digits, space and common punctuation.
func (t *tab) typeInto(selector, text string) {
	t.p.MustElement(selector).MustClick()
	keys := make([]input.Key, 0, len(text))
	for _, r := range text {
		keys = append(keys, input.Key(r))
	}
	t.p.Keyboard.MustType(keys...)
}

// clickAsync clicks without waiting for the click to finish. A link's
// beforeunload dialog can hold the click's input event until it is answered.
func (t *tab) clickAsync(selector string) {
	el := t.p.MustElement(selector)
	go func() { _ = el.Click(proto.InputMouseButtonLeft, 1) }()
}

// value reads a field, giving up after two seconds. It runs right after a
// Cancel, where a guard that failed to ask has already left the page and
// the field is gone. That is a FAIL to report, not an element to wait for.
func (t *tab) value(selector string) string {
	el, err := t.p.Timeout(2 * time.Second).Element(selector)
	if err != nil {
		return "no " + selector + " on " + t.url()
	}
	v, err := el.Eval(`() => this.value`)
	if err != nil {
		return "error: " + err.Error()
	}
	return v.Value.Str()
}

func isBeforeUnload(e *proto.PageJavascriptDialogOpening) bool {
	return e != nil && e.Type == proto.PageDialogTypeBeforeunload
}

func dialogType(e *proto.PageJavascriptDialogOpening) string {
	if e == nil {
		return "none"
	}
	return string(e.Type)
}

func contains(s string) func(string) bool {
	return func(u string) bool { return strings.Contains(u, s) }
}

// ---- setup ------------------------------------------------------------------

// findRepo walks up from the working directory to the pbstudy module root.
// It skips this tool's own go.mod by checking the module line rather than
// stopping at the first go.mod it meets.
func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if f, err := os.Open(filepath.Join(dir, "go.mod")); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				if strings.TrimSpace(sc.Text()) == "module "+modulePath {
					f.Close()
					return dir, nil
				}
			}
			f.Close()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("not inside the pbstudy repository; pass -repo")
		}
		dir = parent
	}
}

// findChrome returns the installed Chrome. It never falls back to rod's
// automatic browser download: a check that fetches a browser from the
// network on first run is a surprise, so a missing Chrome is an error that
// names the flag instead.
func findChrome() (string, error) {
	if runtime.GOOS == "darwin" {
		p := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, ok := launcher.LookPath(); ok {
		return p, nil
	}
	return "", errors.New("no Chrome found; pass -chrome /path/to/chrome")
}

// startServer builds pbstudy and runs it against an empty data directory
// under tmp, on a free localhost port.
//
// The environment is the caller's minus every PBSTUDY_ setting and the AI
// key. An inherited PBSTUDY_SYNC_DIR would make this throwaway server import
// from the real sync folder and export its test notes into it. An inherited
// PBSTUDY_BIND could open it to the network.
func startServer(repo, tmp string) (base string, stop func(), err error) {
	bin := filepath.Join(tmp, "pbstudy")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("build pbstudy: %v\n%s", err, out)
	}

	port, err := freePort()
	if err != nil {
		return "", nil, err
	}
	dataDir := filepath.Join(tmp, "data")
	logPath := filepath.Join(tmp, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return "", nil, err
	}

	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PBSTUDY_") || strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "PBSTUDY_DATA_DIR="+dataDir, fmt.Sprintf("PBSTUDY_PORT=%d", port))

	srv := exec.Command(bin, "serve")
	srv.Env = env
	srv.Stdout, srv.Stderr = logFile, logFile
	if err := srv.Start(); err != nil {
		logFile.Close()
		return "", nil, fmt.Errorf("start pbstudy: %w", err)
	}

	// Interrupt first, so the server closes its databases the way it does on
	// Ctrl+C. Kill only if it has not exited within a few seconds.
	stop = func() {
		_ = srv.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = srv.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = srv.Process.Kill()
			<-done
		}
		logFile.Close()
	}

	base = fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := waitReady(base+"/notes/new", 15*time.Second); err != nil {
		stop()
		log, _ := os.ReadFile(logPath)
		return "", nil, fmt.Errorf("%w\nserver log:\n%s", err, log)
	}
	return base, stop, nil
}

// freePort asks the OS for an unused port. Another process could take it
// between this Close and the server's Listen. That is unlikely on a
// workstation, and if it happens waitReady fails with the server's log.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func waitReady(url string, d time.Duration) error {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("pbstudy did not answer %s within %s", url, d)
}
