package web

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/commands"
	"github.com/rcy/whatever/files"
	"github.com/rcy/whatever/projections/note"
	g "maragu.dev/gomponents"
	h "maragu.dev/gomponents/html"
)

// maxFileBytes is the per-file upload limit; a whole multi-file upload
// request is limited to maxFilesPerRequest times that. A variable so tests
// can lower it.
var maxFileBytes int64 = 50 << 20

const (
	maxFilesPerRequest = 10
	maxFileNameLen     = 200
)

// inlineTypes are content types served for display in the browser. Anything
// else, notably HTML and SVG, is served as a download so an uploaded file
// can't run script in the app's origin.
var inlineTypes = map[string]bool{
	"image/png":       true,
	"image/jpeg":      true,
	"image/gif":       true,
	"image/webp":      true,
	"image/avif":      true,
	"application/pdf": true,
	"text/plain":      true,
}

func servedInline(contentType string) bool {
	if inlineTypes[contentType] {
		return true
	}
	return strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "video/")
}

func isInlineImage(contentType string) bool {
	return servedInline(contentType) && strings.HasPrefix(contentType, "image/")
}

// postCaptureReferenceFiles creates one reference note per uploaded file.
// The request is multipart with one or more "files" parts. Responds 204.
func (s *webservice) postCaptureReferenceFiles(w http.ResponseWriter, r *http.Request) {
	owner := getUserInfo(r).Id
	r.Body = http.MaxBytesReader(w, r.Body, maxFilesPerRequest*maxFileBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	created := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			uploadError(w, "", err)
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			part.Close()
			continue
		}
		err = s.createFileNote(r.Context(), owner, part)
		part.Close()
		if err != nil {
			uploadError(w, part.FileName(), err)
			return
		}
		created++
	}
	if created == 0 {
		http.Error(w, "no files in upload", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func uploadError(w http.ResponseWriter, name string, err error) {
	prefix := ""
	if name != "" {
		prefix = name + ": "
	}
	var maxBytesErr *http.MaxBytesError
	switch {
	case errors.Is(err, files.ErrTooLarge):
		http.Error(w, fmt.Sprintf("%sfile is larger than %s", prefix, humanSize(maxFileBytes)), http.StatusRequestEntityTooLarge)
	case errors.As(err, &maxBytesErr):
		http.Error(w, fmt.Sprintf("%supload is larger than %s", prefix, humanSize(maxFilesPerRequest*maxFileBytes)), http.StatusRequestEntityTooLarge)
	default:
		http.Error(w, prefix+err.Error(), http.StatusInternalServerError)
	}
}

func (s *webservice) createFileNote(ctx context.Context, owner string, part *multipart.Part) error {
	name := cleanFileName(part.FileName())
	fileID := uuid.New()
	size, err := s.app.Files.Put(ctx, fileID, part, maxFileBytes)
	if err != nil {
		return err
	}

	noteID := uuid.New()
	err = s.app.Commander.Send(commands.CreateNote{
		Owner:       owner,
		NoteID:      noteID,
		Text:        name,
		Category:    notesmeta.Note.Slug,
		Subcategory: notesmeta.Note.Inbox().Slug,
	})
	if err != nil {
		return err
	}
	return s.app.Commander.Send(commands.AttachNoteFile{
		NoteID:      noteID,
		FileID:      fileID,
		Name:        name,
		ContentType: uploadContentType(name, part.Header.Get("Content-Type")),
		Size:        size,
	})
}

// cleanFileName makes a client-supplied file name safe to store and show:
// no directories or control characters, bounded length, never empty.
func cleanFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxFileNameLen {
		name = string(r[:maxFileNameLen])
	}
	if name == "" || name == "." || name == "/" {
		return "file"
	}
	return name
}

// uploadContentType picks the stored media type: the browser's declared
// type, or a guess from the extension when the browser didn't say.
// Parameters are dropped; servedInline decides how it is served.
func uploadContentType(name, declared string) string {
	mediaType, _, err := mime.ParseMediaType(declared)
	if err != nil || mediaType == "" || mediaType == "application/octet-stream" {
		mediaType, _, err = mime.ParseMediaType(mime.TypeByExtension(path.Ext(name)))
		if err != nil || mediaType == "" {
			return "application/octet-stream"
		}
	}
	return strings.ToLower(mediaType)
}

// getFile serves an uploaded file to the owner of the note it belongs to.
func (s *webservice) getFile(w http.ResponseWriter, r *http.Request) {
	fileID, err := uuid.Parse(chi.URLParam(r, "fileID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := s.app.Notes.FindFile(fileID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && f.Owner != getUserInfo(r).Id) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data, modTime, err := s.app.Files.Get(r.Context(), fileID)
	if errors.Is(err, files.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	contentType, disposition := "application/octet-stream", "attachment"
	if servedInline(f.ContentType) {
		contentType, disposition = f.ContentType, "inline"
		if contentType == "text/plain" {
			contentType += "; charset=utf-8"
		}
	}
	hdr := w.Header()
	hdr.Set("Content-Type", contentType)
	hdr.Set("X-Content-Type-Options", "nosniff")
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}); cd != "" {
		hdr.Set("Content-Disposition", cd)
	} else {
		hdr.Set("Content-Disposition", disposition)
	}
	// Belt and braces in case a file is ever rendered as a document: no
	// script, no requests. Chrome's PDF viewer doesn't work under a CSP
	// sandbox, so PDFs rely on nosniff and their fixed type instead.
	if f.ContentType != "application/pdf" {
		hdr.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	}
	// File contents never change for a given id.
	hdr.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", modTime, bytes.NewReader(data))
}

func fileURL(f note.NoteFile) string {
	return "/files/" + f.ID.String()
}

// noteFilesEl shows a note's files: images as thumbnails, other files as a
// download link with their size.
func noteFilesEl(fs []note.NoteFile) g.Node {
	if len(fs) == 0 {
		return nil
	}
	return h.Div(h.Style("display:flex; flex-wrap:wrap; gap:0.5em; margin:0.25em 0 0 1.5em"),
		g.Map(fs, func(f note.NoteFile) g.Node {
			if isInlineImage(f.ContentType) {
				return h.A(h.Href(fileURL(f)), h.Target("_blank"), h.Rel("noopener"),
					h.Img(
						h.Src(fileURL(f)),
						h.Alt(f.Name),
						g.Attr("loading", "lazy"),
						h.Style("display:block; max-height:8em; max-width:min(16em, 100%); border:1px solid #ddd"),
					),
				)
			}
			return h.A(h.Href(fileURL(f)), h.Target("_blank"), h.Rel("noopener"),
				h.Style("color:#555; font-size:0.85em"),
				g.Text("📎 "+humanSize(f.Size)),
			)
		}),
	)
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// uploadNav is the 📎 file picker and upload status shown in the capture nav
// on the reference page.
func uploadNav() g.Node {
	return h.Span(h.Style("display:flex; align-items:center; gap:0.5em"),
		h.Span(h.ID("upload-status"), h.Style("color:gray; font-size:0.85em")),
		h.Label(h.Title("upload files (or paste / drop them anywhere)"), h.Style("cursor:pointer"),
			g.Text("📎"),
			h.Input(h.ID("file-input"), h.Type("file"), g.Attr("multiple"), h.Style("display:none")),
		),
	)
}

// uploadOverlay is the drop target overlay plus the script that uploads
// pasted, dropped and picked files to /capture/reference/files.
func uploadOverlay() g.Node {
	return g.Group{
		h.Div(
			h.ID("drop-overlay"),
			g.Attr("hidden"),
			h.Style("position:fixed; inset:0; z-index:10; background:rgba(255,255,255,0.85); border:4px dashed #888; display:flex; align-items:center; justify-content:center; font-size:1.5em; pointer-events:none"),
			g.Text("drop to upload"),
		),
		h.StyleEl(g.Raw(`#drop-overlay[hidden] { display: none !important; }`)),
		h.Script(g.Raw(uploadScript)),
	}
}

const uploadScript = `
(() => {
  const status = document.getElementById('upload-status');
  const overlay = document.getElementById('drop-overlay');
  const input = document.getElementById('file-input');
  let busy = false;

  // Screenshots pasted from the clipboard arrive as "image.png"; give them
  // a name that says what they are and when.
  const pad = n => String(n).padStart(2, '0');
  function named(file) {
    const m = /^image\.(\w+)$/.exec(file.name || 'image.png');
    if (!m) return file;
    const d = new Date();
    const stamp = d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) +
      ' ' + pad(d.getHours()) + '.' + pad(d.getMinutes()) + '.' + pad(d.getSeconds());
    return new File([file], 'pasted image ' + stamp + '.' + m[1], { type: file.type });
  }

  async function upload(files) {
    if (!files.length || busy) return;
    busy = true;
    const body = new FormData();
    for (const f of files) body.append('files', f, f.name);
    status.textContent = 'uploading ' + files.length + (files.length === 1 ? ' file…' : ' files…');
    try {
      const res = await fetch('/capture/reference/files', { method: 'POST', body });
      if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
      location.reload();
    } catch (e) {
      status.textContent = 'upload failed: ' + e.message;
      busy = false;
    }
  }

  document.addEventListener('paste', e => {
    const files = [...(e.clipboardData?.files || [])];
    if (!files.length) return; // plain text pastes behave normally
    e.preventDefault();
    upload(files.map(named));
  });

  const hasFiles = e => [...(e.dataTransfer?.types || [])].includes('Files');
  let depth = 0;
  document.addEventListener('dragenter', e => {
    if (!hasFiles(e)) return;
    depth++;
    overlay.hidden = false;
  });
  document.addEventListener('dragleave', e => {
    if (!hasFiles(e)) return;
    if (--depth <= 0) { depth = 0; overlay.hidden = true; }
  });
  document.addEventListener('dragover', e => {
    if (hasFiles(e)) e.preventDefault();
  });
  document.addEventListener('drop', e => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    depth = 0;
    overlay.hidden = true;
    upload([...e.dataTransfer.files]);
  });

  input.addEventListener('change', () => {
    upload([...input.files]);
    input.value = '';
  });
})();
`
