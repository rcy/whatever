package commands

import (
	"time"

	"github.com/google/uuid"
)

type CreateNote struct {
	Owner       string
	NoteID      uuid.UUID
	Text        string
	Category    string
	Subcategory string
	CreatedAt   time.Time
}

func (c CreateNote) AggregateID() uuid.UUID { return c.NoteID }

type DeleteNote struct {
	NoteID uuid.UUID
}

func (c DeleteNote) AggregateID() uuid.UUID { return c.NoteID }

type UndeleteNote struct {
	NoteID uuid.UUID
}

func (c UndeleteNote) AggregateID() uuid.UUID { return c.NoteID }

type UpdateNoteText struct {
	NoteID uuid.UUID
	Text   string
}

func (c UpdateNoteText) AggregateID() uuid.UUID { return c.NoteID }

type SetNoteOwner struct {
	NoteID uuid.UUID
	Owner  string
}

func (c SetNoteOwner) AggregateID() uuid.UUID { return c.NoteID }

type SetNoteCategory struct {
	NoteID   uuid.UUID
	Category string
	Actor    string // "user" or "ai"
}

func (c SetNoteCategory) AggregateID() uuid.UUID { return c.NoteID }

type ClassifyNote struct {
	NoteID uuid.UUID
}

func (c ClassifyNote) AggregateID() uuid.UUID { return c.NoteID }

type TransitionNoteSubcategory struct {
	NoteID          uuid.UUID
	TransitionEvent string
}

func (c TransitionNoteSubcategory) AggregateID() uuid.UUID { return c.NoteID }

type SetNoteDue struct {
	NoteID uuid.UUID
	Due    time.Time
}

func (c SetNoteDue) AggregateID() uuid.UUID { return c.NoteID }

type ClearNoteDue struct {
	NoteID uuid.UUID
	Due    time.Time
}

func (c ClearNoteDue) AggregateID() uuid.UUID { return c.NoteID }

type CompleteNoteEnrichment struct {
	NoteID      uuid.UUID
	CompletedAt time.Time
	Title       string
	Thumb       string
}

func (c CompleteNoteEnrichment) AggregateID() uuid.UUID { return c.NoteID }

type FailNoteEnrichment struct {
	NoteID   uuid.UUID
	FailedAt time.Time
}

func (c FailNoteEnrichment) AggregateID() uuid.UUID { return c.NoteID }

type StarNote struct {
	NoteID uuid.UUID
}

func (c StarNote) AggregateID() uuid.UUID { return c.NoteID }

type UnstarNote struct {
	NoteID uuid.UUID
}

func (c UnstarNote) AggregateID() uuid.UUID { return c.NoteID }

type AddNoteTag struct {
	NoteID uuid.UUID
	Tag    string
}

func (c AddNoteTag) AggregateID() uuid.UUID { return c.NoteID }

type RemoveNoteTag struct {
	NoteID uuid.UUID
	Tag    string
}

func (c RemoveNoteTag) AggregateID() uuid.UUID { return c.NoteID }

type AttachNoteFile struct {
	NoteID      uuid.UUID
	FileID      uuid.UUID
	Name        string
	ContentType string
	Size        int64
}

func (c AttachNoteFile) AggregateID() uuid.UUID { return c.NoteID }

type AddNoteReference struct {
	NoteID   uuid.UUID
	TargetID uuid.UUID
	Kind     string
}

func (c AddNoteReference) AggregateID() uuid.UUID { return c.NoteID }

type RemoveNoteReference struct {
	NoteID   uuid.UUID
	TargetID uuid.UUID
	Kind     string
}

func (c RemoveNoteReference) AggregateID() uuid.UUID { return c.NoteID }

type AddNoteDependency struct {
	NoteID       uuid.UUID
	DependencyID uuid.UUID
}

func (c AddNoteDependency) AggregateID() uuid.UUID { return c.NoteID }

type RemoveNoteDependency struct {
	NoteID       uuid.UUID
	DependencyID uuid.UUID
}

func (c RemoveNoteDependency) AggregateID() uuid.UUID { return c.NoteID }

type ReceiveWebhook struct {
	WebhookID uuid.UUID
	Owner     string
	Path      string
	Fields    map[string]string
}

func (c ReceiveWebhook) AggregateID() uuid.UUID { return c.WebhookID }
