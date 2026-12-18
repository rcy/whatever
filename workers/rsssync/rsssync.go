// Package rsssync polls RSS/Atom feeds referenced by notes tagged "rss" and
// creates a reference note for each new feed entry.
package rsssync

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mmcdole/gofeed"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/events"
	"github.com/rcy/whatever/projections/note"
	"github.com/riverqueue/river"
	"mvdan.cc/xurls/v2"
)

const (
	// FeedTag marks a reference note whose URL is a feed to subscribe to.
	FeedTag = "rss"
	// ItemTag marks notes created from feed entries. It must differ from
	// FeedTag so entries are not themselves treated as feeds.
	ItemTag = "rss-item"
)

type JobArgs struct {
	// NoteID limits the sync to a single feed note. Empty syncs all feeds.
	NoteID string `json:"note_id,omitempty"`
	// Restore also repairs entries imported earlier: deleted entry notes are
	// undeleted, a missing rss-item tag is re-added, and bare-link notes get
	// the feed title, and entries skipped by the old 10-entry first-sync cap
	// are imported. Set when a feed is (re)tagged, not on periodic runs, so
	// deleting an entry sticks until the feed is explicitly retagged.
	Restore bool `json:"restore,omitempty"`
}

func (JobArgs) Kind() string { return "rss_sync" }

type JobWorker struct {
	river.WorkerDefaults[JobArgs]
	cmdSender evoke.CommandSender
	notes     *note.Projection
	dataDir   string
	parser    *gofeed.Parser
}

func NewJobWorker(cmdSender evoke.CommandSender, notes *note.Projection, dataDir string) *JobWorker {
	parser := gofeed.NewParser()
	parser.UserAgent = "whatever-rss/1.0"
	return &JobWorker{cmdSender: cmdSender, notes: notes, dataDir: dataDir, parser: parser}
}

func (w *JobWorker) Work(ctx context.Context, job *river.Job[JobArgs]) error {
	feeds, err := w.notes.FindAllByCategoryAndTagAnyOwner(notesmeta.Note.Slug, FeedTag)
	if err != nil {
		return fmt.Errorf("find feed notes: %w", err)
	}

	for _, f := range feeds {
		if job.Args.NoteID != "" && f.ID.String() != job.Args.NoteID {
			continue
		}
		// A failing feed shouldn't block the others or cause the whole job
		// to retry; it'll be tried again on the next periodic run.
		if err := w.syncFeed(ctx, f, job.Args.Restore); err != nil {
			slog.Error("rss sync failed", "note_id", f.ID, "err", err)
		}
	}
	return nil
}

func (w *JobWorker) syncFeed(ctx context.Context, feedNote note.Note, restore bool) error {
	feedURL := xurls.Strict().FindString(feedNote.Text)
	if feedURL == "" {
		return fmt.Errorf("no url in note text %q", feedNote.Text)
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	feed, err := w.parser.ParseURLWithContext(feedURL, fetchCtx)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", feedURL, err)
	}

	seen, err := loadSeen(w.dataDir, feedNote.ID)
	if err != nil {
		return fmt.Errorf("load seen: %w", err)
	}
	var newItems []*gofeed.Item
	for _, item := range feed.Items {
		if item.Link == "" {
			continue
		}
		if seen[itemKey(item)] {
			if restore {
				found, err := w.restoreItem(feedNote.Owner, item)
				if err != nil {
					return fmt.Errorf("restore %s: %w", item.Link, err)
				}
				if !found {
					// Seen but no note exists, not even a deleted one:
					// skipped by the old first-sync cap, so import it now.
					newItems = append(newItems, item)
					continue
				}
			}
			// Backfills the feed link for entries imported before links existed.
			if err := w.linkExistingItem(feedNote, item); err != nil {
				return fmt.Errorf("link %s: %w", item.Link, err)
			}
			continue
		}
		newItems = append(newItems, item)
	}

	// Oldest first so note timestamps order correctly.
	slices.SortStableFunc(newItems, func(a, b *gofeed.Item) int {
		return itemTime(a).Compare(itemTime(b))
	})
	var createErr error
	for _, item := range newItems {
		if err := w.createItemNote(feedNote, item); err != nil {
			createErr = fmt.Errorf("create note for %s: %w", item.Link, err)
			break
		}
		seen[itemKey(item)] = true
	}

	if err := saveSeen(w.dataDir, feedNote.ID, seen); err != nil {
		return fmt.Errorf("save seen: %w", err)
	}
	return createErr
}

func (w *JobWorker) createItemNote(feedNote note.Note, item *gofeed.Item) error {
	owner := feedNote.Owner
	noteID := uuid.New()
	createdAt := itemTime(item)
	if createdAt.IsZero() {
		createdAt = time.Now()
	}

	err := w.cmdSender.Send(commands.CreateNote{
		Owner:       owner,
		NoteID:      noteID,
		Text:        itemText(item),
		Category:    notesmeta.Note.Slug,
		Subcategory: notesmeta.Note.Inbox().Slug,
		CreatedAt:   createdAt,
	})
	if err != nil {
		return err
	}
	if err := w.cmdSender.Send(commands.AddNoteTag{NoteID: noteID, Tag: ItemTag}); err != nil {
		return err
	}
	return w.cmdSender.Send(commands.AddNoteReference{NoteID: noteID, TargetID: feedNote.ID, Kind: events.RefRSSFeed})
}

// linkExistingItem adds an rss-feed reference from the note previously
// created for item to the feed, unless it already references a feed. An entry that appears in several
// feeds stays with the first one, rather than flipping on every sync.
func (w *JobWorker) linkExistingItem(feedNote note.Note, item *gofeed.Item) error {
	matches, err := w.notes.FindByOwnerAndURL(feedNote.Owner, item.Link)
	if err != nil || len(matches) == 0 {
		return err
	}
	m := matches[0]
	if m.ID == feedNote.ID {
		return nil
	}
	feeds, err := w.notes.FindReferences(m.ID, events.RefRSSFeed)
	if err != nil || len(feeds) > 0 {
		return err
	}
	return w.cmdSender.Send(commands.AddNoteReference{NoteID: m.ID, TargetID: feedNote.ID, Kind: events.RefRSSFeed})
}

// itemText returns "Title link" using the feed's own title, matching the
// shape enrichment produces. Because the text doesn't start with the URL,
// enrichment is skipped, so sites that block fetchers still get titles.
// Falls back to the bare link (which does get enriched) when untitled.
func itemText(item *gofeed.Item) string {
	title := strings.Join(strings.Fields(item.Title), " ")
	if title == "" {
		return item.Link
	}
	return title + " " + item.Link
}

// restoreItem repairs the note previously created for item, and reports
// whether one exists (live or deleted).
func (w *JobWorker) restoreItem(owner string, item *gofeed.Item) (found bool, err error) {
	matches, err := w.notes.FindByOwnerAndURL(owner, item.Link)
	if err != nil {
		return false, err
	}
	if len(matches) == 0 {
		return false, nil
	}
	// Live notes sort first, so a deleted one is only picked when no live one exists.
	m := matches[0]
	if m.Deleted {
		if err := w.cmdSender.Send(commands.UndeleteNote{NoteID: m.ID}); err != nil {
			return true, fmt.Errorf("undelete: %w", err)
		}
	}

	tags, err := w.notes.FindTagsForNote(m.ID)
	if err != nil {
		return true, err
	}
	if !slices.Contains(tags, ItemTag) {
		if err := w.cmdSender.Send(commands.AddNoteTag{NoteID: m.ID, Tag: ItemTag}); err != nil {
			return true, fmt.Errorf("tag: %w", err)
		}
	}

	// Only replace text that is exactly the bare link, so user edits and
	// successful enrichments are kept.
	if text := itemText(item); strings.TrimSpace(m.Text) == item.Link && text != item.Link {
		if err := w.cmdSender.Send(commands.UpdateNoteText{NoteID: m.ID, Text: text}); err != nil {
			return true, fmt.Errorf("update text: %w", err)
		}
	}
	return true, nil
}

func itemKey(item *gofeed.Item) string {
	if item.GUID != "" {
		return item.GUID
	}
	return item.Link
}

func itemTime(item *gofeed.Item) time.Time {
	if item.PublishedParsed != nil {
		return *item.PublishedParsed
	}
	if item.UpdatedParsed != nil {
		return *item.UpdatedParsed
	}
	return time.Time{}
}

func seenPath(dataDir string, feedNoteID uuid.UUID) string {
	return filepath.Join(dataDir, "rss_sync", feedNoteID.String()+".txt")
}

func loadSeen(dataDir string, feedNoteID uuid.UUID) (map[string]bool, error) {
	data, err := os.ReadFile(seenPath(dataDir, feedNoteID))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			seen[line] = true
		}
	}
	return seen, nil
}

func saveSeen(dataDir string, feedNoteID uuid.UUID, seen map[string]bool) error {
	if len(seen) == 0 {
		return nil
	}
	dir := filepath.Join(dataDir, "rss_sync")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lines := make([]string, 0, len(seen))
	for key := range seen {
		lines = append(lines, key)
	}
	slices.Sort(lines)
	return os.WriteFile(seenPath(dataDir, feedNoteID), []byte(strings.Join(lines, "\n")+"\n"), 0600)
}
