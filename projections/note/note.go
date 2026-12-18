package note

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/rcy/evoke"
	"github.com/rcy/whatever/events"
	_ "modernc.org/sqlite"
)

type Note struct {
	ID          uuid.UUID `db:"id"`
	Owner       string    `db:"owner"`
	Ts          int64     `db:"ts"`
	Text        string    `db:"text"`
	Category    string    `db:"category"`
	Subcategory string    `db:"subcategory"`
	Due         *int64    `db:"due"`
	State       string    `db:"state"`
	Status      string    `db:"status"`
	Starred     bool      `db:"starred"`
}

type Person struct {
	Handle string `db:"handle"`
}

type Projection struct {
	db *sqlx.DB
}

func New() (*Projection, error) {
	db, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`create table notes(id text primary key, owner text not null, ts integer not null, text text not null, category text not null, subcategory text not null, due integer, state text not null, status text not null, starred integer not null default 0) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table notes: %w", err)
	}
	_, err = db.Exec(`create table deleted_notes(id text primary key, owner text not null, ts integer not null, text text not null, category text not null, subcategory text not null, due integer, state text not null, status text not null, starred integer not null default 0) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table deleted_notes: %w", err)
	}

	_, err = db.Exec(`create table note_people(handle text, note_id text) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table note_people: %w", err)
	}

	_, err = db.Exec(`create table note_tags(note_id text not null, tag text not null) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table note_tags: %w", err)
	}

	_, err = db.Exec(`create table note_files(id text primary key, note_id text not null, name text not null, content_type text not null, size integer not null, ts integer not null) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table note_files: %w", err)
	}

	// Rows are kept when a note is deleted, so an undeleted note keeps its references.
	_, err = db.Exec(`create table note_references(note_id text not null, target_id text not null, kind text not null, primary key(note_id, target_id, kind)) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table note_references: %w", err)
	}

	_, err = db.Exec(`create table note_dependencies(note_id text not null, dependency_id text not null, primary key(note_id, dependency_id)) strict`)
	if err != nil {
		return nil, fmt.Errorf("create table note_dependencies: %w", err)
	}

	return &Projection{db: db}, nil
}

func (p *Projection) Handle(evt evoke.Event, replaying bool) error {
	switch e := evt.(type) {
	case events.NoteCreated:
		q := `insert into notes(id, owner, ts, text, category, subcategory, due, state, status) values(?,?,?,?,?,?,?,?,?)`
		_, err := p.db.Exec(q, e.NoteID, e.Owner, e.CreatedAt.UTC().Unix(), e.Text, e.Category, e.Subcategory, nil, "open", "")
		if err != nil {
			return fmt.Errorf("Exec: %w", err)
		}

		for _, mention := range extractMentions(e.Text) {
			_, err = p.db.Exec(`insert into note_people(note_id, handle) values(?,?)`, e.NoteID, mention)
			if err != nil {
				return err
			}
		}
	case events.NoteOwnerSet:
		_, err := p.db.Exec(`update notes set owner = ? where id = ?`, e.Owner, e.NoteID)
		if err != nil {
			return err
		}
	case events.NoteDeleted:
		q := `insert into deleted_notes(id, owner, ts, text, category, subcategory, due, state, status) select id, owner, ts, text, category, subcategory, due, state, status from notes where id = ?`
		_, err := p.db.Exec(q, e.NoteID)
		if err != nil {
			return err
		}

		_, err = p.db.Exec(`delete from notes where id = ?`, e.NoteID)
		if err != nil {
			return err
		}

		_, err = p.db.Exec(`delete from note_dependencies where note_id = ? or dependency_id = ?`, e.NoteID, e.NoteID)
		if err != nil {
			return err
		}

		return nil
	case events.NoteUndeleted:
		q := `insert into notes(id, owner, ts, text, category, subcategory, due, state, status) select id, owner, ts, text, category, subcategory, due, state, status from deleted_notes where id = ?`
		_, err := p.db.Exec(q, e.NoteID)
		if err != nil {
			return err
		}

		_, err = p.db.Exec(`delete from deleted_notes where id = ?`, e.NoteID)
		return err
	case events.NoteTextUpdated:
		_, err := p.db.Exec(`update notes set text = ? where id = ?`, e.Text, e.NoteID)
		return err
	case events.NoteCategoryChanged:
		_, err := p.db.Exec(`update notes set category = ?, subcategory = ? where id = ?`, e.Category, e.Subcategory, e.NoteID)
		return err
	case events.NoteSubcategoryChanged:
		_, err := p.db.Exec(`update notes set subcategory = ? where id = ?`, e.Subcategory, e.NoteID)
		return err
	case events.NoteDueChanged:
		_, err := p.db.Exec(`update notes set due = ? where id = ?`, e.Due.UTC().Unix(), e.NoteID)
		return err
	case events.NoteDueCleared:
		_, err := p.db.Exec(`update notes set due = null where id = ?`, e.NoteID)
		return err
	case events.NoteEnrichmentRequested:
		_, err := p.db.Exec(`update notes set status = 'enriching' where id = ?`, e.NoteID)
		return err
	case events.NoteEnriched:
		_, err := p.db.Exec(`update notes set status = '', text = ? || ' ' || text where id = ?`, e.Title, e.NoteID)
		return err
	case events.NoteEnrichmentFailed:
		_, err := p.db.Exec(`update notes set status = 'failure' where id = ?`, e.NoteID)
		return err
	case events.NoteStarred:
		_, err := p.db.Exec(`update notes set starred = 1 where id = ?`, e.NoteID)
		return err
	case events.NoteUnstarred:
		_, err := p.db.Exec(`update notes set starred = 0 where id = ?`, e.NoteID)
		return err
	case events.NoteTagAdded:
		_, err := p.db.Exec(`insert into note_tags(note_id, tag) values(?,?)`, e.NoteID, e.Tag)
		return err
	case events.NoteTagRemoved:
		_, err := p.db.Exec(`delete from note_tags where note_id = ? and tag = ?`, e.NoteID, e.Tag)
		return err
	case events.NoteFileAttached:
		_, err := p.db.Exec(`insert into note_files(id, note_id, name, content_type, size, ts) values(?,?,?,?,?,?)`,
			e.FileID, e.NoteID, e.Name, e.ContentType, e.Size, e.AttachedAt.UTC().Unix())
		return err
	case events.NoteReferenceAdded:
		_, err := p.db.Exec(`insert or ignore into note_references(note_id, target_id, kind) values(?,?,?)`, e.NoteID, e.TargetID, e.Kind)
		return err
	case events.NoteReferenceRemoved:
		_, err := p.db.Exec(`delete from note_references where note_id = ? and target_id = ? and kind = ?`, e.NoteID, e.TargetID, e.Kind)
		return err
	case events.NoteDependencyAdded:
		_, err := p.db.Exec(`insert into note_dependencies(note_id, dependency_id) values(?,?)`, e.NoteID, e.DependencyID)
		return err
	case events.NoteDependencyRemoved:
		_, err := p.db.Exec(`delete from note_dependencies where note_id = ? and dependency_id = ?`, e.NoteID, e.DependencyID)
		return err
	default:
		return fmt.Errorf("note projection event not handled: %T", evt)
	}
	return nil
}

func (p *Projection) FindOne(id string) (Note, error) {
	var note Note
	err := p.db.Get(&note, `select * from notes where id = ?`, id)
	if err != nil {
		return Note{}, err
	}
	return note, nil
}

func (p *Projection) FindAllPeople(owner string) ([]string, error) {
	var handles []string
	err := p.db.Select(&handles, `select distinct handle from note_people join notes on note_people.note_id = notes.id where owner = ?`, owner)
	if err != nil {
		return nil, fmt.Errorf("Select notes 1: %w", err)
	}
	return handles, nil
}

func (p *Projection) FindAll(owner string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select * from notes where owner = ? order by ts asc`, owner)
	if err != nil {
		return nil, fmt.Errorf("Select notes 2: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllByPerson(owner string, handle string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select notes.* from notes join note_people on note_people.note_id = notes.id where owner = ? and handle = ? order by ts asc`, owner, handle)
	if err != nil {
		return nil, fmt.Errorf("Select notes 3: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllWithMention(owner string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select distinct notes.* from notes join note_people on note_people.note_id = notes.id where owner = ? order by ts asc`, owner)
	if err != nil {
		return nil, fmt.Errorf("Select notes 4: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllByCategory(owner string, category string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select * from notes where owner = ? and category = ? order by ts asc`, owner, category)
	if err != nil {
		return nil, fmt.Errorf("Select notes 5: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllByCategoryAndSubcategoryNot(owner string, category string, subcategory string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select * from notes where owner = ? and category = ? and subcategory != ? order by ts asc`, owner, category, subcategory)
	if err != nil {
		return nil, fmt.Errorf("Select notes 6: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllByCategoryAndSubcategory(owner string, category string, subcategory string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select * from notes where owner = ? and category = ? and subcategory = ? order by ts asc`, owner, category, subcategory)
	if err != nil {
		return nil, fmt.Errorf("Select notes 6: %w", err)
	}
	return noteList, nil
}

func (p *Projection) FindAllDeleted(owner string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList, `select * from deleted_notes where owner = ? order by ts asc`, owner)
	if err != nil {
		return nil, fmt.Errorf("Select deleted notes: %w", err)
	}
	return noteList, nil
}

type CategoryCount struct {
	Category string
	Count    int `db:"count"`
}

func (p *Projection) CategoryCounts(owner string) ([]CategoryCount, error) {
	var categories []CategoryCount
	err := p.db.Select(&categories, `select count(*) count, category from notes where owner = ? group by category`, owner)
	if err != nil {
		return nil, fmt.Errorf("select categories: %w", err)
	}
	return categories, nil
}

type NoteTag struct {
	NoteID string `db:"note_id"`
	Tag    string `db:"tag"`
}

func (p *Projection) FindUntaggedByCategory(owner, category string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList,
		`select * from notes
		 where owner = ? and category = ?
		 and id not in (select distinct note_id from note_tags)
		 order by ts desc`, owner, category)
	return noteList, err
}

func (p *Projection) FindAllByCategoryAndTag(owner, category, tag string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList,
		`select distinct notes.* from notes
		 join note_tags on note_tags.note_id = notes.id
		 where notes.owner = ? and notes.category = ? and note_tags.tag = ?
		 order by notes.ts desc`, owner, category, tag)
	return noteList, err
}

// FindAllByCategoryAndTagAnyOwner returns notes across all owners in the
// given category that carry the given tag.
func (p *Projection) FindAllByCategoryAndTagAnyOwner(category, tag string) ([]Note, error) {
	var noteList []Note
	err := p.db.Select(&noteList,
		`select distinct notes.* from notes
		 join note_tags on note_tags.note_id = notes.id
		 where notes.category = ? and note_tags.tag = ?
		 order by notes.ts`, category, tag)
	return noteList, err
}

// NoteFile is a file attached to a note. Owner is the owning note's owner.
type NoteFile struct {
	ID          uuid.UUID `db:"id"`
	NoteID      uuid.UUID `db:"note_id"`
	Name        string    `db:"name"`
	ContentType string    `db:"content_type"`
	Size        int64     `db:"size"`
	Ts          int64     `db:"ts"`
	Owner       string    `db:"owner"`
}

// FindFile returns a file attached to a live (not deleted) note.
func (p *Projection) FindFile(fileID uuid.UUID) (NoteFile, error) {
	var f NoteFile
	err := p.db.Get(&f,
		`select note_files.*, notes.owner from note_files
		 join notes on notes.id = note_files.note_id
		 where note_files.id = ?`, fileID)
	return f, err
}

// FindFilesForNote returns the files attached to a note, oldest first.
func (p *Projection) FindFilesForNote(noteID uuid.UUID) ([]NoteFile, error) {
	var files []NoteFile
	err := p.db.Select(&files,
		`select note_files.*, notes.owner from note_files
		 join notes on notes.id = note_files.note_id
		 where note_files.note_id = ? order by note_files.ts`, noteID)
	return files, err
}

// FindFilesByOwnerAndCategory returns files on the owner's live notes in a
// category, oldest first.
func (p *Projection) FindFilesByOwnerAndCategory(owner, category string) ([]NoteFile, error) {
	var files []NoteFile
	err := p.db.Select(&files,
		`select note_files.*, notes.owner from note_files
		 join notes on notes.id = note_files.note_id
		 where notes.owner = ? and notes.category = ? order by note_files.ts`, owner, category)
	return files, err
}

// NoteMatch is a note found by FindByOwnerAndURL, live or deleted.
type NoteMatch struct {
	Note
	Deleted bool `db:"deleted"`
}

// FindByOwnerAndURL returns the owner's notes, including deleted ones, whose
// text contains url as a whitespace-separated word. Live notes come first.
func (p *Projection) FindByOwnerAndURL(owner, url string) ([]NoteMatch, error) {
	var candidates []NoteMatch
	err := p.db.Select(&candidates,
		`select *, 0 as deleted from notes where owner = ? and instr(text, ?) > 0
		 union all
		 select *, 1 as deleted from deleted_notes where owner = ? and instr(text, ?) > 0
		 order by deleted, ts desc`, owner, url, owner, url)
	if err != nil {
		return nil, err
	}
	// instr also matches prefixes (example.com/1 in example.com/15); keep exact words only.
	var matches []NoteMatch
	for _, c := range candidates {
		if slices.Contains(strings.Fields(c.Text), url) {
			matches = append(matches, c)
		}
	}
	return matches, nil
}

func (p *Projection) FindAllTagsForOwner(owner string) ([]string, error) {
	var tags []string
	err := p.db.Select(&tags,
		`select distinct tag from note_tags
		 join notes on note_tags.note_id = notes.id
		 where notes.owner = ?
		 order by tag`, owner)
	return tags, err
}

func (p *Projection) FindTagsForNote(noteID uuid.UUID) ([]string, error) {
	var tags []string
	err := p.db.Select(&tags, `select tag from note_tags where note_id = ? order by tag`, noteID)
	return tags, err
}

// FindReferences returns the notes that noteID references with the given
// kind, including deleted ones.
func (p *Projection) FindReferences(noteID uuid.UUID, kind string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := p.db.Select(&ids, `select target_id from note_references where note_id = ? and kind = ? order by target_id`, noteID, kind)
	return ids, err
}

// FindReferrers returns the notes that reference targetID with the given
// kind, including deleted ones.
func (p *Projection) FindReferrers(targetID uuid.UUID, kind string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := p.db.Select(&ids, `select note_id from note_references where target_id = ? and kind = ? order by note_id`, targetID, kind)
	return ids, err
}

func (p *Projection) FindTagsByOwnerAndCategory(owner, category string) ([]NoteTag, error) {
	var tags []NoteTag
	err := p.db.Select(&tags,
		`select nt.note_id, nt.tag from note_tags nt
		 join notes n on nt.note_id = n.id
		 where n.owner = ? and n.category = ?
		 order by nt.tag`, owner, category)
	return tags, err
}

func (p *Projection) FindDependencies(noteID string) ([]Note, error) {
	var notes []Note
	err := p.db.Select(&notes, `select n.* from notes n join note_dependencies d on n.id = d.dependency_id where d.note_id = ? order by n.ts asc`, noteID)
	return notes, err
}

func (p *Projection) FindTaskByText(owner, text string) (Note, bool, error) {
	var n Note
	err := p.db.Get(&n, `select * from notes where owner = ? and text = ? and category = 'task' and subcategory != 'done' limit 1`, owner, text)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return Note{}, false, nil
		}
		return Note{}, false, err
	}
	return n, true, nil
}

func (p *Projection) IsAncestor(noteID, candidateAncestorID string) (bool, error) {
	visited := map[string]bool{}
	return p.isAncestorWalk(noteID, candidateAncestorID, visited)
}

func (p *Projection) isAncestorWalk(noteID, target string, visited map[string]bool) (bool, error) {
	if visited[noteID] {
		return false, nil
	}
	visited[noteID] = true
	var parentIDs []string
	err := p.db.Select(&parentIDs, `select note_id from note_dependencies where dependency_id = ?`, noteID)
	if err != nil {
		return false, err
	}
	for _, pid := range parentIDs {
		if pid == target {
			return true, nil
		}
		found, err := p.isAncestorWalk(pid, target, visited)
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

func (p *Projection) FindTopLevelTasks(owner string) ([]Note, error) {
	var notes []Note
	err := p.db.Select(&notes, `select * from notes where owner = ? and category = 'task' and subcategory != 'done' and id not in (select dependency_id from note_dependencies) order by ts desc`, owner)
	return notes, err
}

type SubcategoryCount struct {
	Subcategory string
	Count       int `db:"count"`
}

func (p *Projection) SubcategoryCounts(owner string, category string) ([]SubcategoryCount, error) {
	var categories []SubcategoryCount
	err := p.db.Select(&categories, `select count(*) count, subcategory from notes where owner = ? and category = ? group by subcategory`, owner, category)
	if err != nil {
		return nil, fmt.Errorf("select subcategories: %w", err)
	}
	return categories, nil
}
