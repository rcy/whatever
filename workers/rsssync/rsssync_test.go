package rsssync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mmcdole/gofeed"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/events"
	"github.com/rcy/whatever/projections/note"
	"github.com/riverqueue/river"
)

// fakeSender records commands and, when proj is set, applies the ones the
// worker sends to the projection as the real aggregate's events would.
type fakeSender struct {
	sent []evoke.Command
	proj *note.Projection
}

func (f *fakeSender) Send(cmd evoke.Command) error {
	f.sent = append(f.sent, cmd)
	if f.proj == nil {
		return nil
	}
	var evt evoke.Event
	switch c := cmd.(type) {
	case commands.CreateNote:
		evt = events.NoteCreated{NoteID: c.NoteID, Owner: c.Owner, Text: c.Text, Category: c.Category, Subcategory: c.Subcategory, CreatedAt: c.CreatedAt}
	case commands.AddNoteTag:
		evt = events.NoteTagAdded{NoteID: c.NoteID, Tag: c.Tag}
	case commands.UndeleteNote:
		evt = events.NoteUndeleted{NoteID: c.NoteID}
	case commands.UpdateNoteText:
		evt = events.NoteTextUpdated{NoteID: c.NoteID, Text: c.Text}
	case commands.AddNoteReference:
		evt = events.NoteReferenceAdded{NoteID: c.NoteID, TargetID: c.TargetID, Kind: c.Kind}
	default:
		return nil
	}
	return f.proj.Handle(evt, false)
}
func (f *fakeSender) MustSend(cmd evoke.Command) { _ = f.Send(cmd) }

func (f *fakeSender) created() []commands.CreateNote {
	var out []commands.CreateNote
	for _, c := range f.sent {
		if cn, ok := c.(commands.CreateNote); ok {
			out = append(out, cn)
		}
	}
	return out
}

func rssFeed(n int) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>`)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// newest first, as feeds usually are
	for i := n; i >= 1; i-- {
		fmt.Fprintf(&b, `<item><title>Post %d</title><link>https://example.com/%d</link><guid>g%d</guid><pubDate>%s</pubDate></item>`,
			i, i, i, base.AddDate(0, 0, i).Format(time.RFC1123Z))
	}
	b.WriteString(`</channel></rss>`)
	return b.String()
}

func TestSync(t *testing.T) {
	itemCount := 15
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(rssFeed(itemCount)))
	}))
	defer srv.Close()

	proj, err := note.New()
	if err != nil {
		t.Fatal(err)
	}
	feedID := uuid.New()
	mustHandle(t, proj, events.NoteCreated{NoteID: feedID, Owner: "u1", Text: "My Blog " + srv.URL + "/feed.xml",
		Category: notesmeta.Note.Slug, Subcategory: "bookmark", CreatedAt: time.Now()})
	mustHandle(t, proj, events.NoteTagAdded{NoteID: feedID, Tag: FeedTag})

	// A tagged note in another category must be ignored.
	otherID := uuid.New()
	mustHandle(t, proj, events.NoteCreated{NoteID: otherID, Owner: "u1", Text: srv.URL,
		Category: notesmeta.Task.Slug, Subcategory: "notnow", CreatedAt: time.Now()})
	mustHandle(t, proj, events.NoteTagAdded{NoteID: otherID, Tag: FeedTag})

	sender := &fakeSender{}
	w := NewJobWorker(sender, proj, t.TempDir())
	job := &river.Job[JobArgs]{}

	// First sync: everything in the feed, oldest first.
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	got := sender.created()
	if len(got) != itemCount {
		t.Fatalf("first sync created %d notes, want %d", len(got), itemCount)
	}
	if got[0].Text != "Post 1 https://example.com/1" || got[len(got)-1].Text != "Post 15 https://example.com/15" {
		t.Errorf("unexpected order: first=%s last=%s", got[0].Text, got[len(got)-1].Text)
	}
	for _, c := range got {
		if c.Owner != "u1" || c.Category != notesmeta.Note.Slug {
			t.Errorf("bad note: %+v", c)
		}
	}

	// Second sync with no new items: nothing created.
	sender.sent = nil
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if n := len(sender.created()); n != 0 {
		t.Fatalf("resync created %d notes, want 0", n)
	}

	// New items appear: only those are created, tagged as items.
	itemCount = 17
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	got = sender.created()
	if len(got) != 2 || got[0].Text != "Post 16 https://example.com/16" || got[1].Text != "Post 17 https://example.com/17" {
		t.Fatalf("incremental sync got %+v", got)
	}
	for _, c := range sender.sent {
		if tag, ok := c.(commands.AddNoteTag); ok && tag.Tag != ItemTag {
			t.Errorf("item tagged %q, want %q", tag.Tag, ItemTag)
		}
	}
}

func TestItemText(t *testing.T) {
	feed, err := gofeed.NewParser().ParseString(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>
		<item><title>World&#039;s most
		  expensive joke</title><link>https://example.com/a</link></item>
		<item><link>https://example.com/b</link></item>
	</channel></rss>`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := itemText(feed.Items[0]), "World's most expensive joke https://example.com/a"; got != want {
		t.Errorf("titled: got %q, want %q", got, want)
	}
	if got, want := itemText(feed.Items[1]), "https://example.com/b"; got != want {
		t.Errorf("untitled: got %q, want %q", got, want)
	}
}

func TestRestore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(rssFeed(3)))
	}))
	defer srv.Close()

	proj, err := note.New()
	if err != nil {
		t.Fatal(err)
	}
	feedID := uuid.New()
	mustHandle(t, proj, events.NoteCreated{NoteID: feedID, Owner: "u1", Text: srv.URL,
		Category: notesmeta.Note.Slug, Subcategory: "bookmark", CreatedAt: time.Now()})
	mustHandle(t, proj, events.NoteTagAdded{NoteID: feedID, Tag: FeedTag})

	sender := &fakeSender{proj: proj}
	w := NewJobWorker(sender, proj, t.TempDir())
	if err := w.Work(context.Background(), &river.Job[JobArgs]{}); err != nil {
		t.Fatal(err)
	}
	items, err := proj.FindAllByCategoryAndTag("u1", notesmeta.Note.Slug, ItemTag)
	if err != nil || len(items) != 3 {
		t.Fatalf("want 3 items, got %d (%v)", len(items), err)
	}
	byText := map[string]note.Note{}
	for _, n := range items {
		byText[n.Text] = n
	}
	deleted := byText["Post 1 https://example.com/1"]
	untagged := byText["Post 2 https://example.com/2"]
	bare := byText["Post 3 https://example.com/3"]

	// Simulate: one deleted, one lost its tag, one left as a bare link.
	mustHandle(t, proj, events.NoteDeleted{NoteID: deleted.ID})
	mustHandle(t, proj, events.NoteTagRemoved{NoteID: untagged.ID, Tag: ItemTag})
	mustHandle(t, proj, events.NoteTextUpdated{NoteID: bare.ID, Text: "https://example.com/3"})

	// A periodic run must not bring anything back.
	sender.sent = nil
	if err := w.Work(context.Background(), &river.Job[JobArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("periodic run sent %d commands, want 0", len(sender.sent))
	}

	// Retagging restores all three, without creating duplicates.
	job := &river.Job[JobArgs]{Args: JobArgs{NoteID: feedID.String(), Restore: true}}
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if n := len(sender.created()); n != 0 {
		t.Fatalf("restore created %d notes, want 0", n)
	}
	items, _ = proj.FindAllByCategoryAndTag("u1", notesmeta.Note.Slug, ItemTag)
	var texts []string
	for _, n := range items {
		texts = append(texts, n.Text)
	}
	slices.Sort(texts)
	want := []string{"Post 1 https://example.com/1", "Post 2 https://example.com/2", "Post 3 https://example.com/3"}
	if !slices.Equal(texts, want) {
		t.Fatalf("after restore got %q, want %q", texts, want)
	}
	if got, _ := proj.FindAllDeleted("u1"); len(got) != 0 {
		t.Fatalf("still %d deleted notes", len(got))
	}

	// Restoring again is a no-op.
	sender.sent = nil
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("second restore sent %+v", sender.sent)
	}
}

// Feeds synced before the first-sync cap was removed have older entries
// marked seen but never imported; retagging imports them.
func TestRestoreImportsEntriesSkippedByOldCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(rssFeed(4)))
	}))
	defer srv.Close()

	proj, err := note.New()
	if err != nil {
		t.Fatal(err)
	}
	feedID := uuid.New()
	mustHandle(t, proj, events.NoteCreated{NoteID: feedID, Owner: "u1", Text: srv.URL,
		Category: notesmeta.Note.Slug, Subcategory: "bookmark", CreatedAt: time.Now()})
	mustHandle(t, proj, events.NoteTagAdded{NoteID: feedID, Tag: FeedTag})

	// State left by the old cap: all 4 seen, only 3 and 4 imported.
	dataDir := t.TempDir()
	seen := map[string]bool{"g1": true, "g2": true, "g3": true, "g4": true}
	if err := saveSeen(dataDir, feedID, seen); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{3, 4} {
		id := uuid.New()
		mustHandle(t, proj, events.NoteCreated{NoteID: id, Owner: "u1", Text: fmt.Sprintf("Post %d https://example.com/%d", i, i),
			Category: notesmeta.Note.Slug, Subcategory: "process", CreatedAt: time.Now()})
		mustHandle(t, proj, events.NoteTagAdded{NoteID: id, Tag: ItemTag})
	}

	sender := &fakeSender{proj: proj}
	w := NewJobWorker(sender, proj, dataDir)

	// Periodic runs leave them alone.
	if err := w.Work(context.Background(), &river.Job[JobArgs]{}); err != nil {
		t.Fatal(err)
	}
	if n := len(sender.created()); n != 0 {
		t.Fatalf("periodic run created %d notes, want 0", n)
	}

	// Retagging imports the two skipped entries, and nothing else.
	job := &river.Job[JobArgs]{Args: JobArgs{NoteID: feedID.String(), Restore: true}}
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, c := range sender.created() {
		texts = append(texts, c.Text)
	}
	want := []string{"Post 1 https://example.com/1", "Post 2 https://example.com/2"}
	if !slices.Equal(texts, want) {
		t.Fatalf("got %q, want %q", texts, want)
	}
}

func mustHandle(t *testing.T, p *note.Projection, e evoke.Event) {
	t.Helper()
	if err := p.Handle(e, false); err != nil {
		t.Fatal(err)
	}
}

func TestFeedLinks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(rssFeed(3)))
	}))
	defer srv.Close()

	proj, err := note.New()
	if err != nil {
		t.Fatal(err)
	}
	feedID := uuid.New()
	mustHandle(t, proj, events.NoteCreated{NoteID: feedID, Owner: "u1", Text: srv.URL + "/feed.xml",
		Category: notesmeta.Note.Slug, Subcategory: "bookmark", CreatedAt: time.Now()})
	mustHandle(t, proj, events.NoteTagAdded{NoteID: feedID, Tag: FeedTag})

	// Entries 1 and 2 were imported before feed links existed. Entry 2 is
	// already linked to another feed, so it must stay there.
	dataDir := t.TempDir()
	if err := saveSeen(dataDir, feedID, map[string]bool{"g1": true, "g2": true}); err != nil {
		t.Fatal(err)
	}
	old1, old2, otherFeed := uuid.New(), uuid.New(), uuid.New()
	for id, link := range map[uuid.UUID]string{old1: "https://example.com/1", old2: "https://example.com/2"} {
		mustHandle(t, proj, events.NoteCreated{NoteID: id, Owner: "u1", Text: link,
			Category: notesmeta.Note.Slug, Subcategory: "process", CreatedAt: time.Now()})
	}
	mustHandle(t, proj, events.NoteReferenceAdded{NoteID: old2, TargetID: otherFeed, Kind: events.RefRSSFeed})

	sender := &fakeSender{proj: proj}
	w := NewJobWorker(sender, proj, dataDir)
	if err := w.Work(context.Background(), &river.Job[JobArgs]{}); err != nil {
		t.Fatal(err)
	}

	created := sender.created()
	if len(created) != 1 {
		t.Fatalf("created %d notes, want 1", len(created))
	}
	for id, want := range map[uuid.UUID]uuid.UUID{
		old1:              feedID,    // backfilled
		old2:              otherFeed, // left alone
		created[0].NoteID: feedID,    // linked on creation
	} {
		got, err := proj.FindReferences(id, events.RefRSSFeed)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("note %s references %v, want %s", id, got, want)
		}
	}

	// A second sync sends no more links.
	sender.sent = nil
	if err := w.Work(context.Background(), &river.Job[JobArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Errorf("resync sent %+v", sender.sent)
	}

	ids, err := proj.FindReferrers(feedID, events.RefRSSFeed)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Errorf("feed has %d linked notes, want 2", len(ids))
	}
}
