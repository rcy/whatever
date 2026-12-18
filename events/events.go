package events

import (
	"time"

	"github.com/google/uuid"
)

type RealmCreated struct { // deprecated
	RealmID   uuid.UUID
	CreatedAt time.Time
	Name      string
}

type NoteCreated struct {
	NoteID      uuid.UUID
	Owner       string
	CreatedAt   time.Time
	Text        string
	Category    string
	Subcategory string
}

type NoteOwnerSet struct {
	NoteID uuid.UUID
	Owner  string
}

type NoteEnrichmentRequested struct {
	NoteID      uuid.UUID
	RequestedAt time.Time
	Text        string
}

type NoteTextUpdated struct {
	NoteID uuid.UUID
	Text   string
}

type NoteDeleted struct {
	NoteID uuid.UUID
}

type NoteUndeleted struct {
	NoteID uuid.UUID
}

type NoteCategoryChanged struct {
	NoteID      uuid.UUID
	Category    string
	Subcategory string
	Actor       string // "user" or "ai"
}

type NoteSubcategoryChanged struct {
	NoteID      uuid.UUID
	Subcategory string
}

type NoteDueChanged struct {
	NoteID uuid.UUID
	Due    time.Time
}

type NoteDueCleared struct {
	NoteID uuid.UUID
}

type NoteTaskCompleted struct {
	NoteID uuid.UUID
}

type NoteTaskDeferred struct {
	NoteID uuid.UUID
}

type NoteTaskReopened struct {
	NoteID uuid.UUID
}

type NoteEnriched struct {
	NoteID uuid.UUID
	Title  string
}

type NoteEnrichmentFailed struct {
	NoteID uuid.UUID
}

type NoteStarred struct {
	NoteID uuid.UUID
}

type NoteUnstarred struct {
	NoteID uuid.UUID
}

type NoteTagAdded struct {
	NoteID uuid.UUID
	Tag    string
}

type NoteTagRemoved struct {
	NoteID uuid.UUID
	Tag    string
}

// NoteFileAttached records a file stored in the files object store under
// FileID. The bytes live in the object store, not in the event.
type NoteFileAttached struct {
	NoteID      uuid.UUID
	FileID      uuid.UUID
	Name        string
	ContentType string
	Size        int64
	AttachedAt  time.Time
}

// Reference kinds for NoteReferenceAdded/Removed.
const (
	// RefRSSFeed: the note is an entry of the RSS feed note it references.
	RefRSSFeed = "rss-feed"
)

// NoteReferenceAdded records that NoteID refers to TargetID. Kind says what
// the reference means (see the Ref* constants). A reference is identified by
// (NoteID, TargetID, Kind); a note can hold any number of them.
type NoteReferenceAdded struct {
	NoteID   uuid.UUID
	TargetID uuid.UUID
	Kind     string
}

type NoteReferenceRemoved struct {
	NoteID   uuid.UUID
	TargetID uuid.UUID
	Kind     string
}

type NoteDependencyAdded struct {
	NoteID       uuid.UUID
	DependencyID uuid.UUID
}

type NoteDependencyRemoved struct {
	NoteID       uuid.UUID
	DependencyID uuid.UUID
}

type WebhookReceived struct {
	WebhookID  uuid.UUID
	Owner      string
	ReceivedAt time.Time
	Path       string
	Fields     map[string]string
}
