package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rohanthewiz/pbstudy/bible"
	"github.com/rohanthewiz/pbstudy/study"
)

// BenchmarkFirstImport measures the one sync pass a person waits on: a new
// machine pointed at a folder that already holds everything, importing it all
// before the first page is served (N-032).
//
// The folder is written directly with writeRecord rather than produced by a
// second host's export. Building it through CreateNote would cost a commit per
// note in setup, which is the very cost being measured, and what the importer
// reads is the files either way. The shape matches the 2026-11-18 survey: every
// note has two anchors and two tags, drawn from a small pool so the tag links
// resolve to rows the tag pass also imports.
//
// Each iteration opens a fresh store, because the second import into the same
// database is all skips and measures nothing. Run with -benchtime=1x for the
// 2000-note case; one iteration is the whole story.
func BenchmarkFirstImport(b *testing.B) {
	for _, n := range []int{500, 2000} {
		b.Run(strconv.Itoa(n)+"notes", func(b *testing.B) {
			syncDir := b.TempDir()
			writeImportFixture(b, syncDir, n)

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				h := newHost(b, "B", syncDir)
				b.StartTimer()

				rep, err := h.sync.ImportAll()
				if err != nil {
					b.Fatalf("ImportAll() error: %v", err)
				}

				b.StopTimer()
				if got := rep.Entities[0].Imported; got != n {
					b.Fatalf("imported %d notes, want %d (problems: %v)",
						got, n, rep.Entities[0].Problems)
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N*n)/1000, "ms/note")
		})
	}
}

// writeImportFixture fills syncDir with n note files and the tag files their
// tag names point at.
func writeImportFixture(tb testing.TB, syncDir string, n int) {
	tb.Helper()

	const tagPool = 20
	stamp := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	tagDir := filepath.Join(syncDir, "tags")
	noteDir := filepath.Join(syncDir, "notes")
	for _, d := range []string{tagDir, noteDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			tb.Fatal(err)
		}
	}

	for i := 0; i < tagPool; i++ {
		rec := study.TagRecord{Kind: study.SyncKindTag, V: study.SyncVersion,
			ID: fmt.Sprintf("tag-%04d", i), Name: fmt.Sprintf("Topic %d", i),
			UpdatedAt: stamp}
		if err := writeRecord(tagDir, rec); err != nil {
			tb.Fatal(err)
		}
	}

	for i := 0; i < n; i++ {
		rec := study.NoteRecord{Kind: study.SyncKindNote, V: study.SyncVersion,
			ID:     fmt.Sprintf("note-%06d", i),
			Title:  fmt.Sprintf("Note %d", i),
			BodyMD: "God **showed** his love.\n\nSee [[G26]].",
			Refs: []bible.Ref{
				{BookNum: 43, Chapter: 3, VerseStart: 16, VerseEnd: 18},
				{BookNum: 45, Chapter: 5, VerseStart: 8, VerseEnd: 8},
			},
			Tags: []string{
				fmt.Sprintf("Topic %d", i%tagPool),
				fmt.Sprintf("Topic %d", (i+1)%tagPool),
			},
			CreatedAt: stamp,
			UpdatedAt: stamp.Add(time.Duration(i) * time.Second),
		}
		if err := writeRecord(noteDir, rec); err != nil {
			tb.Fatal(err)
		}
	}
}
