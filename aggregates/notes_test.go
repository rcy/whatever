package aggregates

import (
	"testing"

	"github.com/google/uuid"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/events"
)

func TestNoteReferences(t *testing.T) {
	id, target := uuid.New(), uuid.New()
	a := NewNoteAggregate(id)
	ref := func(target uuid.UUID, kind string) commands.AddNoteReference {
		return commands.AddNoteReference{NoteID: id, TargetID: target, Kind: kind}
	}
	// handle runs a command that must succeed and applies its events.
	handle := func(cmd evoke.Command) []evoke.Event {
		t.Helper()
		evs, err := a.HandleCommand(cmd)
		if err != nil {
			t.Fatalf("%T: %v", cmd, err)
		}
		for _, e := range evs {
			if err := a.Apply(e); err != nil {
				t.Fatal(err)
			}
		}
		return evs
	}

	if _, err := a.HandleCommand(ref(target, events.RefRSSFeed)); err == nil {
		t.Error("referenced from a note that does not exist")
	}
	if err := a.Apply(events.NoteCreated{NoteID: id, Owner: "u1", Text: "x"}); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]commands.AddNoteReference{
		"nil target": ref(uuid.Nil, events.RefRSSFeed),
		"self":       ref(id, events.RefRSSFeed),
		"empty kind": ref(target, ""),
	} {
		if _, err := a.HandleCommand(c); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	evs := handle(ref(target, events.RefRSSFeed))
	want := events.NoteReferenceAdded{NoteID: id, TargetID: target, Kind: events.RefRSSFeed}
	if len(evs) != 1 || evs[0] != want {
		t.Fatalf("events %+v", evs)
	}
	if _, err := a.HandleCommand(ref(target, events.RefRSSFeed)); err == nil {
		t.Error("duplicate reference allowed")
	}
	// Same target with another kind, and another target with the same kind, are separate references.
	handle(ref(target, "related"))
	handle(ref(uuid.New(), events.RefRSSFeed))

	remove := commands.RemoveNoteReference{NoteID: id, TargetID: target, Kind: events.RefRSSFeed}
	evs = handle(remove)
	if len(evs) != 1 || evs[0] != (events.NoteReferenceRemoved{NoteID: id, TargetID: target, Kind: events.RefRSSFeed}) {
		t.Fatalf("remove events %+v", evs)
	}
	if _, err := a.HandleCommand(remove); err == nil {
		t.Error("removed a reference that does not exist")
	}
	// The other kind to the same target is untouched, and the removed one can be re-added.
	if _, err := a.HandleCommand(ref(target, "related")); err == nil {
		t.Error("related reference was removed too")
	}
	handle(ref(target, events.RefRSSFeed))
}
