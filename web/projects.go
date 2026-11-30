package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/projections/note"
	g "maragu.dev/gomponents"
	h "maragu.dev/gomponents/html"
)

type projectNode struct {
	Note note.Note
	Deps []projectNode
}

func (s *webservice) buildProjectTree(noteID string, visited map[string]bool) ([]projectNode, error) {
	deps, err := s.app.Notes.FindDependencies(noteID)
	if err != nil {
		return nil, err
	}
	var nodes []projectNode
	for _, dep := range deps {
		id := dep.ID.String()
		if visited[id] {
			continue
		}
		visited[id] = true
		children, err := s.buildProjectTree(id, visited)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, projectNode{Note: dep, Deps: children})
	}
	return nodes, nil
}

type goalRef struct {
	ID   string
	Name string
}

type actionableItem struct {
	Note       note.Note
	Goals      []goalRef
	ExcludeIDs map[string]bool
}

func buildActionableList(projects []projectNode) []actionableItem {
	seen := map[string]*actionableItem{}
	var order []string
	for _, p := range projects {
		ancestors := map[string]bool{p.Note.ID.String(): true}
		root := goalRef{ID: p.Note.ID.String(), Name: p.Note.Text}
		collectActionable(p.Deps, root, ancestors, seen, &order)
		id := p.Note.ID.String()
		if p.Note.Subcategory != "done" && !hasUndoneDeps(p) {
			if _, ok := seen[id]; !ok {
				seen[id] = &actionableItem{Note: p.Note, ExcludeIDs: map[string]bool{id: true}}
				order = append(order, id)
			}
		}
	}
	result := make([]actionableItem, 0, len(order))
	for _, id := range order {
		result = append(result, *seen[id])
	}
	return result
}

func collectActionable(nodes []projectNode, root goalRef, ancestors map[string]bool, seen map[string]*actionableItem, order *[]string) {
	for _, n := range nodes {
		if n.Note.Subcategory == "done" {
			continue
		}
		id := n.Note.ID.String()
		childAncestors := make(map[string]bool, len(ancestors)+1)
		for k := range ancestors {
			childAncestors[k] = true
		}
		childAncestors[id] = true

		if hasUndoneDeps(n) {
			collectActionable(n.Deps, root, childAncestors, seen, order)
		} else if item, ok := seen[id]; ok {
			for k := range ancestors {
				item.ExcludeIDs[k] = true
			}
			hasGoal := false
			for _, gr := range item.Goals {
				if gr.ID == root.ID {
					hasGoal = true
					break
				}
			}
			if !hasGoal && root.ID != "" {
				item.Goals = append(item.Goals, root)
			}
		} else {
			excludes := make(map[string]bool, len(childAncestors))
			for k := range childAncestors {
				excludes[k] = true
			}
			item := &actionableItem{Note: n.Note, ExcludeIDs: excludes}
			if root.ID != "" {
				item.Goals = []goalRef{root}
			}
			seen[id] = item
			*order = append(*order, id)
		}
	}
}

func (s *webservice) captureProjectsIndex(w http.ResponseWriter, r *http.Request) {
	owner := getUserInfo(r).Id

	tasks, err := s.app.Notes.FindTopLevelTasks(owner)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var projects []projectNode
	for _, t := range tasks {
		visited := map[string]bool{t.ID.String(): true}
		deps, err := s.buildProjectTree(t.ID.String(), visited)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		projects = append(projects, projectNode{Note: t, Deps: deps})
	}

	items := buildActionableList(projects)

	allTasks, err := s.app.Notes.FindAllByCategoryAndSubcategoryNot(owner, "task", "done")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	capturePage(g.Group{
		captureNavWithRequest(r, "/capture/projects"),
		h.Div(h.Class("note-list"),
			g.Map(items, func(item actionableItem) g.Node {
				return h.Div(h.Class("note-item"), h.Style("display:flex; align-items:baseline; gap:0.5em"),
					h.Form(h.Method("POST"),
						h.Action(fmt.Sprintf("/capture/projects/deps/%s/done", item.Note.ID)),
						h.Style("display:inline"),
						h.Button(h.Type("submit"), h.Style("padding:0 0.25em"), g.Text("done")),
					),
					h.Span(linkifyNode(item.Note.Text)),
					g.If(len(item.Goals) > 0,
						h.Span(h.Style("color:#aaa; font-size:0.85em"),
							g.Text(" / "),
							g.Map(item.Goals, func(gr goalRef) g.Node {
								return g.Group{
									h.A(h.Href(fmt.Sprintf("/capture/projects/tree/%s", gr.ID)),
										h.Style("color:#aaa"),
										g.Text(gr.Name),
									),
									g.Text(" "),
								}
							}),
						),
					),
					inlineAddDependencyForm(item.Note, allTasks, item.ExcludeIDs),
				)
			}),
		),
	}).Render(w)
}


func (s *webservice) captureProjectTree(w http.ResponseWriter, r *http.Request) {
	owner := getUserInfo(r).Id
	noteID := chi.URLParam(r, "noteID")
	root, err := s.app.Notes.FindOne(noteID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	visited := map[string]bool{noteID: true}
	deps, err := s.buildProjectTree(noteID, visited)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tree := projectNode{Note: root, Deps: deps}

	allTasks, err := s.app.Notes.FindAllByCategoryAndSubcategoryNot(owner, "task", "done")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	treeIDs := collectTreeIDs(tree)

	capturePage(g.Group{
		captureNavWithRequest(r, "/capture/projects"),
		h.P(h.A(h.Href("/capture/projects"), g.Text("back"))),
		h.Div(h.Class("note-list"),
			renderTreeNode(tree, 0, allTasks, treeIDs),
		),
	}).Render(w)
}

func collectTreeIDs(node projectNode) map[string]bool {
	ids := map[string]bool{node.Note.ID.String(): true}
	for _, child := range node.Deps {
		for k := range collectTreeIDs(child) {
			ids[k] = true
		}
	}
	return ids
}

func renderTreeNode(node projectNode, depth int, allTasks []note.Note, treeIDs map[string]bool) g.Node {
	done := node.Note.Subcategory == "done"
	return h.Div(
		h.Style(fmt.Sprintf("margin-left:%dem", depth*2)),
		h.Div(h.Class("note-item"), h.Style("display:flex; align-items:baseline; gap:0.5em"),
			g.If(!done,
				h.Form(h.Method("POST"),
					h.Action(fmt.Sprintf("/capture/projects/deps/%s/done", node.Note.ID)),
					h.Style("display:inline"),
					h.Button(h.Type("submit"), h.Style("padding:0 0.25em"), g.Text("done")),
				),
			),
			g.If(done,
				h.Span(h.Style("text-decoration:line-through; color:#aaa"), g.Text(node.Note.Text)),
			),
			g.If(!done,
				h.Span(g.Text(node.Note.Text)),
			),
			g.If(!done,
				inlineAddDependencyForm(node.Note, allTasks, treeIDs),
			),
		),
		g.Group(g.Map(node.Deps, func(child projectNode) g.Node {
			return renderTreeNode(child, depth+1, allTasks, treeIDs)
		})),
	)
}

func (s *webservice) postCaptureProject(w http.ResponseWriter, r *http.Request) {
	userInfo := getUserInfo(r)
	if body := r.FormValue("body"); body != "" {
		err := s.app.Commander.Send(commands.CreateNote{
			Owner:       userInfo.Id,
			NoteID:      uuid.New(),
			Text:        body,
			Category:    notesmeta.Task.Slug,
			Subcategory: notesmeta.Task.Inbox().Slug,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	projectsRedirect(w, r)
}

func (s *webservice) postAddDependency(w http.ResponseWriter, r *http.Request) {
	userInfo := getUserInfo(r)
	parentID, err := uuid.Parse(chi.URLParam(r, "noteID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	body := strings.TrimSpace(r.FormValue("body"))
	if body == "" {
		projectsRedirect(w, r)
		return
	}

	existing, found, err := s.app.Notes.FindTaskByText(userInfo.Id, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var depID uuid.UUID
	if found {
		depID = existing.ID
		if depID == parentID {
			http.Error(w, "a task cannot depend on itself", http.StatusBadRequest)
			return
		}
		circular, err := s.app.Notes.IsAncestor(parentID.String(), depID.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if circular {
			http.Error(w, "circular dependency", http.StatusBadRequest)
			return
		}
	} else {
		depID = uuid.New()
		err = s.app.Commander.Send(commands.CreateNote{
			Owner:       userInfo.Id,
			NoteID:      depID,
			Text:        body,
			Category:    notesmeta.Task.Slug,
			Subcategory: notesmeta.Task.Inbox().Slug,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	err = s.app.Commander.Send(commands.AddNoteDependency{
		NoteID:       parentID,
		DependencyID: depID,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	projectsRedirect(w, r)
}

func (s *webservice) postRemoveDependency(w http.ResponseWriter, r *http.Request) {
	parentID, err := uuid.Parse(chi.URLParam(r, "noteID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	depID, err := uuid.Parse(chi.URLParam(r, "depID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = s.app.Commander.Send(commands.RemoveNoteDependency{
		NoteID:       parentID,
		DependencyID: depID,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	projectsRedirect(w, r)
}

func projectsRedirect(w http.ResponseWriter, r *http.Request) {
	ref := r.Referer()
	if ref == "" {
		ref = "/capture/projects"
	}
	http.Redirect(w, r, ref, http.StatusSeeOther)
}

func (s *webservice) postDependencyDone(w http.ResponseWriter, r *http.Request) {
	depID, err := uuid.Parse(chi.URLParam(r, "depID"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = s.app.Commander.Send(commands.TransitionNoteSubcategory{
		NoteID:          depID,
		TransitionEvent: "done",
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	projectsRedirect(w, r)
}

func hasUndoneDeps(node projectNode) bool {
	for _, d := range node.Deps {
		if d.Note.Subcategory != "done" {
			return true
		}
	}
	return false
}

func inlineAddDependencyForm(task note.Note, allTasks []note.Note, excludeIDs map[string]bool) g.Node {
	listID := "dl-" + task.ID.String()
	return g.Group{
		g.El("datalist", h.ID(listID),
			g.Map(allTasks, func(t note.Note) g.Node {
				if excludeIDs[t.ID.String()] {
					return nil
				}
				return h.Option(h.Value(t.Text))
			}),
		),
		h.Form(
			h.Method("POST"),
			h.Action(fmt.Sprintf("/capture/projects/%s/deps", task.ID)),
			h.Style("display:inline"),
			h.Input(
				h.Name("body"),
				g.Attr("list", listID),
				h.Style("font-size:16px"),
				h.Placeholder("add dep..."),
			),
		),
	}
}
