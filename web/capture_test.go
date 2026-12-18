package web

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rcy/whatever/app"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
)

func createTaggedNote(t *testing.T, a *app.App, owner, text string, tags ...string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	a.Commander.MustSend(commands.CreateNote{Owner: owner, NoteID: id, Text: text,
		Category: notesmeta.Note.Slug, Subcategory: notesmeta.Note.Inbox().Slug})
	for _, tag := range tags {
		a.Commander.MustSend(commands.AddNoteTag{NoteID: id, Tag: tag})
	}
	return id
}

func TestDeleteTaggedNotes(t *testing.T) {
	ts, a := newTestServer(t)

	item1 := createTaggedNote(t, a, "alice", "one", "rss-item")
	item2 := createTaggedNote(t, a, "alice", "two", "rss-item", "keep")
	other := createTaggedNote(t, a, "alice", "three", "keep")
	bobs := createTaggedNote(t, a, "bob", "bob's", "rss-item")

	// The button shows on the tag's page with the count, but not on "all".
	resp := getAs(t, ts.URL+"/capture/reference?tag=rss-item", "alice")
	page, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(page), "Delete all 2 #rss-item notes") {
		t.Error("no delete-all button on tag page")
	}
	resp = getAs(t, ts.URL+"/capture/reference", "alice")
	page, _ = io.ReadAll(resp.Body)
	if strings.Contains(string(page), "Delete all") {
		t.Error("delete-all button on the unfiltered page")
	}

	req, _ := http.NewRequest("POST", ts.URL+"/capture/reference/tags/rss-item/delete-all", nil)
	req.AddCookie(sessionCookie(t, "alice"))
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status %d", resp.StatusCode)
	}

	for id, wantLive := range map[uuid.UUID]bool{item1: false, item2: false, other: true, bobs: true} {
		_, err := a.Notes.FindOne(id.String())
		if live := err == nil; live != wantLive {
			t.Errorf("note %s live=%v, want %v", id, live, wantLive)
		}
	}
}
