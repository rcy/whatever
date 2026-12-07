package rsssync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/events"
	"github.com/rcy/whatever/projections/note"
	"github.com/riverqueue/river"
)

type fakeSender struct {
	sent []evoke.Command
}

func (f *fakeSender) Send(cmd evoke.Command) error { f.sent = append(f.sent, cmd); return nil }
func (f *fakeSender) MustSend(cmd evoke.Command)   { f.sent = append(f.sent, cmd) }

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

	// First sync: capped, oldest first.
	if err := w.Work(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	got := sender.created()
	if len(got) != maxFirstSync {
		t.Fatalf("first sync created %d notes, want %d", len(got), maxFirstSync)
	}
	if got[0].Text != "https://example.com/6" || got[len(got)-1].Text != "https://example.com/15" {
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
	if len(got) != 2 || got[0].Text != "https://example.com/16" || got[1].Text != "https://example.com/17" {
		t.Fatalf("incremental sync got %+v", got)
	}
	for _, c := range sender.sent {
		if tag, ok := c.(commands.AddNoteTag); ok && tag.Tag != ItemTag {
			t.Errorf("item tagged %q, want %q", tag.Tag, ItemTag)
		}
	}
}

func mustHandle(t *testing.T, p *note.Projection, e evoke.Event) {
	t.Helper()
	if err := p.Handle(e, false); err != nil {
		t.Fatal(err)
	}
}
