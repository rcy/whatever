package aggregates

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/events"
)

var location = func() *time.Location {
	loc, err := time.LoadLocation("America/Creston")
	if err != nil {
		panic(err)
	}
	return loc
}()

type noteAggregate struct {
	id           uuid.UUID
	owner        string
	deleted      bool
	text         string
	category     string
	subcategory  string
	due          *time.Time
	starred      bool
	tags         []string
	dependencies []uuid.UUID
	references   []noteRef
}

type noteRef struct {
	target uuid.UUID
	kind   string
}

func NewNoteAggregate(id uuid.UUID) *noteAggregate {
	return &noteAggregate{id: id}
}

func (a *noteAggregate) HandleCommand(cmd evoke.Command) ([]evoke.Event, error) {
	aggregateID := cmd.AggregateID()
	if aggregateID == uuid.Nil {
		return nil, fmt.Errorf("no aggregateID: %v", cmd)
	}

	if a.id != aggregateID {
		panic("id mismatch")
	}

	switch c := cmd.(type) {
	case commands.CreateNote:
		if c.Owner == "" {
			return nil, fmt.Errorf("owner cannot be empty")
		}

		text := strings.TrimSpace(c.Text)
		if text == "" {
			return nil, fmt.Errorf("text cannot be empty")
		}

		if c.Category == "" {
			return nil, fmt.Errorf("category cannot be empty")
		}

		if c.Subcategory == "" {
			return nil, fmt.Errorf("subcategory cannot be empty")
		}

		createdAt := c.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now()
		}

		eventList := []evoke.Event{
			events.NoteCreated{
				Owner:       c.Owner,
				NoteID:      aggregateID,
				CreatedAt:   createdAt,
				Text:        text,
				Category:    c.Category,
				Subcategory: c.Subcategory,
			},
		}

		// TODO: better matching here
		if strings.HasPrefix(text, "http") {
			eventList = append(eventList, events.NoteEnrichmentRequested{
				NoteID:      aggregateID,
				RequestedAt: time.Now(),
				Text:        text,
			})
		}

		return eventList, nil
	case commands.DeleteNote:
		if a.deleted {
			return nil, fmt.Errorf("note already deleted")
		}
		return []evoke.Event{events.NoteDeleted{
			NoteID: aggregateID,
		}}, nil
	case commands.UndeleteNote:
		if !a.deleted {
			return nil, fmt.Errorf("note not deleted: %s %s %v", a.id, a.text, a.deleted)
		}
		return []evoke.Event{events.NoteUndeleted{
			NoteID: aggregateID,
		}}, nil
	case commands.UpdateNoteText:
		text := strings.TrimSpace(c.Text)
		if text == "" {
			return nil, fmt.Errorf("text cannot be empty")
		}

		eventList := []evoke.Event{events.NoteTextUpdated{
			NoteID: aggregateID,
			Text:   c.Text,
		}}

		// TODO: better matching here
		if strings.HasPrefix(text, "http") {
			eventList = append(eventList, events.NoteEnrichmentRequested{
				NoteID:      aggregateID,
				RequestedAt: time.Now(),
				Text:        text,
			})
		}

		return eventList, nil
	case commands.SetNoteOwner:
		return []evoke.Event{
			events.NoteOwnerSet{
				NoteID: c.NoteID,
				Owner:  c.Owner,
			},
		}, nil
	case commands.SetNoteCategory:
		categoryName := strings.TrimSpace(c.Category)
		if a.category == categoryName {
			return nil, fmt.Errorf("note already set to category: %s", categoryName)
		}

		subcategory := notesmeta.Categories.Get(categoryName).Inbox()

		return []evoke.Event{
			events.NoteCategoryChanged{
				NoteID:      aggregateID,
				Category:    categoryName,
				Subcategory: string(subcategory.Slug),
				Actor:       c.Actor,
			},
		}, nil
	case commands.TransitionNoteSubcategory:
		transitionEvent := strings.TrimSpace(c.TransitionEvent)
		subcategory := notesmeta.Categories.Get(a.category).Subcategories.Get(a.subcategory)
		ok, transition := subcategory.Transitions.Get(transitionEvent)
		if !ok {
			return nil, fmt.Errorf("invalid transition event %s", c.TransitionEvent)
		}

		if a.subcategory == transition.TargetSlug {
			return nil, fmt.Errorf("note already set to subcategory: %s", a.subcategory)
		}
		eventList := []evoke.Event{events.NoteSubcategoryChanged{
			NoteID:      aggregateID,
			Subcategory: transition.TargetSlug,
		}}

		if transition.DaysUntilDue != nil {
			now := time.Now().In(location)
			due := notesmeta.Midnight(now).AddDate(0, 0, transition.DaysUntilDue(now))
			eventList = append(eventList, events.NoteDueChanged{NoteID: aggregateID, Due: due})
		} else if a.due != nil {
			eventList = append(eventList, events.NoteDueCleared{NoteID: aggregateID})
		}

		return eventList, nil
	case commands.SetNoteDue:
		return []evoke.Event{events.NoteDueChanged{
			NoteID: aggregateID,
			Due:    c.Due,
		}}, nil
	case commands.ClearNoteDue:
		return []evoke.Event{events.NoteDueCleared{
			NoteID: aggregateID,
		}}, nil
	case commands.CompleteNoteEnrichment:
		return []evoke.Event{events.NoteEnriched{
			NoteID: aggregateID,
			Title:  c.Title,
		}}, nil
	case commands.FailNoteEnrichment:
		return []evoke.Event{events.NoteEnrichmentFailed{
			NoteID: aggregateID,
		}}, nil
	case commands.StarNote:
		if a.starred {
			return nil, fmt.Errorf("note already starred")
		}
		return []evoke.Event{events.NoteStarred{NoteID: aggregateID}}, nil
	case commands.UnstarNote:
		if !a.starred {
			return nil, fmt.Errorf("note not starred")
		}
		return []evoke.Event{events.NoteUnstarred{NoteID: aggregateID}}, nil
	case commands.AddNoteTag:
		tag := strings.TrimSpace(c.Tag)
		if tag == "" {
			return nil, fmt.Errorf("tag cannot be empty")
		}
		for _, t := range a.tags {
			if t == tag {
				return nil, fmt.Errorf("tag already exists: %s", tag)
			}
		}
		return []evoke.Event{events.NoteTagAdded{NoteID: aggregateID, Tag: tag}}, nil
	case commands.RemoveNoteTag:
		for _, t := range a.tags {
			if t == c.Tag {
				return []evoke.Event{events.NoteTagRemoved{NoteID: aggregateID, Tag: c.Tag}}, nil
			}
		}
		return nil, fmt.Errorf("tag not found: %s", c.Tag)
	case commands.AttachNoteFile:
		if a.owner == "" {
			return nil, fmt.Errorf("note does not exist")
		}
		if a.deleted {
			return nil, fmt.Errorf("note is deleted")
		}
		if c.FileID == uuid.Nil {
			return nil, fmt.Errorf("file id cannot be empty")
		}
		return []evoke.Event{events.NoteFileAttached{
			NoteID:      aggregateID,
			FileID:      c.FileID,
			Name:        c.Name,
			ContentType: c.ContentType,
			Size:        c.Size,
			AttachedAt:  time.Now(),
		}}, nil
	case commands.AddNoteReference:
		if a.owner == "" {
			return nil, fmt.Errorf("note does not exist")
		}
		if c.TargetID == uuid.Nil {
			return nil, fmt.Errorf("target id cannot be empty")
		}
		if c.TargetID == aggregateID {
			return nil, fmt.Errorf("note cannot reference itself")
		}
		if c.Kind == "" {
			return nil, fmt.Errorf("reference kind cannot be empty")
		}
		if slices.Contains(a.references, noteRef{c.TargetID, c.Kind}) {
			return nil, fmt.Errorf("reference already exists")
		}
		return []evoke.Event{events.NoteReferenceAdded{NoteID: aggregateID, TargetID: c.TargetID, Kind: c.Kind}}, nil
	case commands.RemoveNoteReference:
		if !slices.Contains(a.references, noteRef{c.TargetID, c.Kind}) {
			return nil, fmt.Errorf("reference not found")
		}
		return []evoke.Event{events.NoteReferenceRemoved{NoteID: aggregateID, TargetID: c.TargetID, Kind: c.Kind}}, nil
	case commands.AddNoteDependency:
		for _, d := range a.dependencies {
			if d == c.DependencyID {
				return nil, fmt.Errorf("dependency already exists")
			}
		}
		return []evoke.Event{events.NoteDependencyAdded{NoteID: aggregateID, DependencyID: c.DependencyID}}, nil
	case commands.RemoveNoteDependency:
		found := false
		for _, d := range a.dependencies {
			if d == c.DependencyID {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("dependency not found")
		}
		return []evoke.Event{events.NoteDependencyRemoved{NoteID: aggregateID, DependencyID: c.DependencyID}}, nil
	}

	return nil, fmt.Errorf("unhandled")
}

func (a *noteAggregate) Apply(e evoke.Event) error {
	switch evt := e.(type) {
	case events.NoteCreated:
		a.id = evt.NoteID // should already be set?
		a.owner = evt.Owner
		a.text = evt.Text
		a.category = evt.Category
		a.subcategory = evt.Subcategory
	case events.NoteOwnerSet:
		a.owner = evt.Owner
	case events.NoteDeleted:
		a.deleted = true
	case events.NoteUndeleted:
		a.deleted = false
	case events.NoteTextUpdated:
		a.text = evt.Text
	case events.NoteCategoryChanged:
		a.category = evt.Category
		a.subcategory = evt.Subcategory
	case events.NoteSubcategoryChanged:
		a.subcategory = evt.Subcategory
	case events.NoteDueChanged:
		a.due = &evt.Due
	case events.NoteDueCleared:
		a.due = nil
	case events.NoteEnrichmentRequested:
	case events.NoteEnriched:
	case events.NoteEnrichmentFailed:
	case events.NoteStarred:
		a.starred = true
	case events.NoteUnstarred:
		a.starred = false
	case events.NoteTagAdded:
		a.tags = append(a.tags, evt.Tag)
	case events.NoteTagRemoved:
		filtered := a.tags[:0]
		for _, t := range a.tags {
			if t != evt.Tag {
				filtered = append(filtered, t)
			}
		}
		a.tags = filtered
	case events.NoteFileAttached:
	case events.NoteReferenceAdded:
		a.references = append(a.references, noteRef{evt.TargetID, evt.Kind})
	case events.NoteReferenceRemoved:
		a.references = slices.DeleteFunc(a.references, func(r noteRef) bool {
			return r == noteRef{evt.TargetID, evt.Kind}
		})
	case events.NoteDependencyAdded:
		a.dependencies = append(a.dependencies, evt.DependencyID)
	case events.NoteDependencyRemoved:
		filtered := a.dependencies[:0]
		for _, d := range a.dependencies {
			if d != evt.DependencyID {
				filtered = append(filtered, d)
			}
		}
		a.dependencies = filtered
	default:
		return fmt.Errorf("not handled")
	}
	return nil
}
