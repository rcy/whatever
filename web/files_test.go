package web

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/rcy/whatever/app"
	"github.com/rcy/whatever/catalog/notesmeta"
	"github.com/rcy/whatever/projections/note"
)

type upload struct {
	name, contentType, body string
}

// postFiles uploads files as userID and returns the response.
func postFiles(t *testing.T, base, userID string, files ...upload) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range files {
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename=%q`, f.name))
		if f.contentType != "" {
			hdr.Set("Content-Type", f.contentType)
		}
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		pw.Write([]byte(f.body))
	}
	mw.Close()

	req, _ := http.NewRequest("POST", base+"/capture/reference/files", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(sessionCookie(t, userID))
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func getAs(t *testing.T, url, userID string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.AddCookie(sessionCookie(t, userID))
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// filesByName returns the user's reference-note files keyed by name.
func filesByName(t *testing.T, a *app.App, userID string) map[string]note.NoteFile {
	t.Helper()
	fs, err := a.Notes.FindFilesByOwnerAndCategory(userID, notesmeta.Note.Slug)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]note.NoteFile{}
	for _, f := range fs {
		m[f.Name] = f
	}
	return m
}

const pngBytes = "\x89PNG\r\n\x1a\n fake png"

func TestUploadCreatesNotes(t *testing.T) {
	ts, a := newTestServer(t)

	resp := postFiles(t, ts.URL, "alice",
		upload{"shot.png", "image/png", pngBytes},
		upload{"notes.txt", "", "hello"}, // no declared type: guessed from extension
	)
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload: %d %s", resp.StatusCode, b)
	}

	fs := filesByName(t, a, "alice")
	png, txt := fs["shot.png"], fs["notes.txt"]
	if png.ContentType != "image/png" || png.Size != int64(len(pngBytes)) {
		t.Errorf("png: %+v", png)
	}
	if txt.ContentType != "text/plain" {
		t.Errorf("txt content type %q", txt.ContentType)
	}

	n, err := a.Notes.FindOne(png.NoteID.String())
	if err != nil {
		t.Fatal(err)
	}
	if n.Text != "shot.png" || n.Category != notesmeta.Note.Slug || n.Subcategory != notesmeta.Note.Inbox().Slug {
		t.Errorf("note: %+v", n)
	}

	// The reference page shows the image as a thumbnail and the text file as a link.
	resp = getAs(t, ts.URL+"/capture/reference", "alice")
	page, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(page), `<img src="/files/`+png.ID.String()+`"`) {
		t.Error("page has no thumbnail for the png")
	}
	if !strings.Contains(string(page), `href="/files/`+txt.ID.String()+`"`) {
		t.Error("page has no link for the txt")
	}
	if !strings.Contains(string(page), `id="file-input"`) {
		t.Error("page has no upload control")
	}
}

func TestServeFile(t *testing.T) {
	ts, a := newTestServer(t)
	postFiles(t, ts.URL, "alice",
		upload{"shot.png", "image/png", pngBytes},
		upload{"evil.html", "text/html", "<script>alert(1)</script>"},
		upload{"evil.svg", "image/svg+xml", "<svg onload=alert(1)/>"},
		upload{"clip.mp4", "video/mp4", "0123456789"},
	)
	fs := filesByName(t, a, "alice")

	resp := getAs(t, ts.URL+fileURL(fs["shot.png"]), "alice")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != pngBytes {
		t.Fatalf("png: %d %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("png content type %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != `inline; filename=shot.png` {
		t.Errorf("png disposition %q", cd)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Error("missing CSP sandbox")
	}

	// HTML and SVG are downloads, never rendered.
	for _, name := range []string{"evil.html", "evil.svg"} {
		resp := getAs(t, ts.URL+fileURL(fs[name]), "alice")
		if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("%s content type %q", name, ct)
		}
		if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
			t.Errorf("%s disposition %q", name, cd)
		}
	}

	// Byte ranges work, so video can seek.
	req, _ := http.NewRequest("GET", ts.URL+fileURL(fs["clip.mp4"]), nil)
	req.AddCookie(sessionCookie(t, "alice"))
	req.Header.Set("Range", "bytes=2-4")
	resp, _ = http.DefaultClient.Do(req)
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "234" {
		t.Errorf("range: %d %q", resp.StatusCode, body)
	}

	// Other users get 404, as do unknown ids.
	if resp := getAs(t, ts.URL+fileURL(fs["shot.png"]), "bob"); resp.StatusCode != 404 {
		t.Errorf("other user: %d", resp.StatusCode)
	}
	if resp := getAs(t, ts.URL+"/files/00000000-0000-0000-0000-000000000000", "alice"); resp.StatusCode != 404 {
		t.Errorf("unknown id: %d", resp.StatusCode)
	}
	if resp := getAs(t, ts.URL+"/files/nope", "alice"); resp.StatusCode != 404 {
		t.Errorf("bad id: %d", resp.StatusCode)
	}
}

func TestUploadLimitsAndAuth(t *testing.T) {
	ts, a := newTestServer(t)

	old := maxFileBytes
	maxFileBytes = 1000
	t.Cleanup(func() { maxFileBytes = old })

	resp := postFiles(t, ts.URL, "alice", upload{"big.bin", "", strings.Repeat("x", 1001)})
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(body), "big.bin") {
		t.Errorf("too large: %d %q", resp.StatusCode, body)
	}
	if fs := filesByName(t, a, "alice"); len(fs) != 0 {
		t.Errorf("oversized upload created %d files", len(fs))
	}

	// No files at all.
	resp = postFiles(t, ts.URL, "alice")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty upload: %d", resp.StatusCode)
	}

	// Not logged in: redirected to auth, nothing stored.
	req, _ := http.NewRequest("POST", ts.URL+"/capture/reference/files", strings.NewReader(""))
	resp, _ = noRedirect.Do(req)
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("unauthenticated: %d", resp.StatusCode)
	}
}

func TestCleanFileName(t *testing.T) {
	for in, want := range map[string]string{
		"photo.jpg":              "photo.jpg",
		"../../etc/passwd":       "passwd",
		`C:\Users\me\doc.pdf`:    "doc.pdf",
		"bad\x00\nname.txt":      "badname.txt",
		"  spaced.txt  ":         "spaced.txt",
		"":                       "file",
		"..":                     "..",
		strings.Repeat("a", 300): strings.Repeat("a", maxFileNameLen),
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUploadContentType(t *testing.T) {
	for _, tc := range []struct{ name, declared, want string }{
		{"a.png", "image/png", "image/png"},
		{"a.png", "", "image/png"},
		{"a.png", "application/octet-stream", "image/png"},
		{"a.txt", "text/plain; charset=utf-8", "text/plain"},
		{"a.weird", "", "application/octet-stream"},
		{"a.JPG", "", "image/jpeg"},
	} {
		if got := uploadContentType(tc.name, tc.declared); got != tc.want {
			t.Errorf("uploadContentType(%q, %q) = %q, want %q", tc.name, tc.declared, got, tc.want)
		}
	}
}
