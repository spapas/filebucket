package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type uploadPart struct {
	name    string
	content string
}

// multipartFiles builds a multipart/form-data body with one "file" part per
// entry, in order.
func multipartFiles(t *testing.T, parts ...uploadPart) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		fw, err := mw.CreateFormFile("file", p.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(p.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// createDirLink makes a directory link (symlink, or a Windows junction when a
// symlink privilege is not available). The test is skipped if neither works.
func createDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
		if err == nil {
			return
		}
		t.Skipf("cannot create directory link: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	t.Skip("cannot create directory link")
}

func writeTrashItem(t *testing.T, st *Store, id, targetPath, content string) {
	t.Helper()
	dir := filepath.Join(st.Root(), trashDirName, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(trashMeta{Path: targetPath, Deleted: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, trashMetaName), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, trashDataName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Finding 1: mutating handlers must not follow a directory link out of root.
func TestWritePathsRejectDirectoryLinkEscape(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	createDirLink(t, outside, link)

	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)
	httpDo := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Upload.
	body, ct := multipartFiles(t, uploadPart{"pwn.txt", "evil"})
	req := httptest.NewRequest("POST", "/api/upload?path=link", body)
	req.Header.Set("Content-Type", ct)
	if rec := httpDo(req); rec.Code != http.StatusBadRequest {
		t.Fatalf("upload through link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("upload escaped root: %v", err)
	}

	// Mkdir.
	if rec := httpDo(jsonReq("POST", "/api/mkdir", `{"path":"link/newdir"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("mkdir through link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "newdir")); !os.IsNotExist(err) {
		t.Fatalf("mkdir escaped root: %v", err)
	}

	// New file.
	if rec := httpDo(jsonReq("POST", "/api/newfile", `{"path":"link/new.txt"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("newfile through link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("newfile escaped root: %v", err)
	}

	// Rename destination.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := httpDo(jsonReq("POST", "/api/rename", `{"from":"a.txt","to":"link/renamed.txt"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("rename into link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("rename escaped root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("source file moved: %v", err)
	}

	// Restore from trash into a linked folder.
	writeTrashItem(t, st, "item-escape", "link/restored.txt", "evil")
	if rec := httpDo(jsonReq("POST", "/api/restore", `{"id":"item-escape"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("restore through link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "restored.txt")); !os.IsNotExist(err) {
		t.Fatalf("restore escaped root: %v", err)
	}

	// Extract a zip stored beyond the link.
	z := makeZipBytes(t, map[string]string{"x.txt": "evil"})
	if err := os.WriteFile(filepath.Join(outside, "evil.zip"), z, 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := httpDo(jsonReq("POST", "/api/extract", `{"path":"link/evil.zip"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("extract through link = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "evil")); !os.IsNotExist(err) {
		t.Fatalf("extract escaped root: %v", err)
	}
}

// Finding 1: a symlink (including a dangling one) as the final component must
// not be written through.
func TestFinalSymlinkRejected(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "data")
	outside := filepath.Join(base, "outside")
	os.MkdirAll(root, 0o755)
	os.MkdirAll(outside, 0o755)
	target := filepath.Join(outside, "target.txt")
	os.WriteFile(target, []byte("outside"), 0o644)
	if err := os.Symlink(target, filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlink not permitted: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "dangling.txt"), filepath.Join(root, "dangle.txt")); err != nil {
		t.Skipf("symlink not permitted: %v", err)
	}
	st, err := NewStore(root, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/text?path=leak.txt", strings.NewReader("overwritten")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("save through symlink = %d %s, want 400", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(target); string(b) != "outside" {
		t.Fatalf("outside file changed: %q", b)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/text?path=dangle.txt", strings.NewReader("created")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("save through dangling symlink = %d %s, want 400", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outside, "dangling.txt")); !os.IsNotExist(err) {
		t.Fatalf("dangling symlink target created: %v", err)
	}
}

// Finding 2: hidden .fb- checks must be case-insensitive so mixed-case names
// cannot alias internals on Windows or default macOS volumes.
func TestHiddenNamesCaseInsensitive(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), sharesFileName), []byte(`[{"token":"TOPSECRET"}]`), 0o644)

	for _, req := range []*http.Request{
		httptest.NewRequest("GET", "/api/text?path=.FB-SHARES.JSON", nil),
		httptest.NewRequest("GET", "/api/list?path=.FB-SHARES.JSON", nil),
		httptest.NewRequest("GET", "/files?path=.FB-SHARES.JSON", nil),
		httptest.NewRequest("GET", "/api/info?path=.FB-Activity.log", nil),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d %s, want 400", req.Method, req.URL, rec.Code, rec.Body)
		}
	}
	if rec := serveJSON(t, h, "POST", "/api/mkdir", `{"path":".FB-folder"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("mixed-case hidden mkdir = %d, want 400", rec.Code)
	}
	body, ct := multipartFiles(t, uploadPart{".FB-shares.json", "overwrite"})
	req := httptest.NewRequest("POST", "/api/upload", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("mixed-case hidden upload = %d, want 400", rec.Code)
	}
	if b, _ := os.ReadFile(filepath.Join(st.Root(), sharesFileName)); !strings.Contains(string(b), "TOPSECRET") {
		t.Fatalf("shares registry overwritten: %q", b)
	}
	if sanitizeName(".FB-Shares.JSON") != "" {
		t.Fatal("sanitizeName accepted mixed-case hidden name")
	}
	if _, err := st.ResolveExisting(".FB-SHARES.JSON"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("ResolveExisting mixed-case hidden = %v, want ErrBadPath", err)
	}
	z := makeZipBytes(t, map[string]string{"ok.txt": "x", ".FB-evil": "x"})
	os.WriteFile(filepath.Join(st.Root(), "mixed.zip"), z, 0o644)
	if err := st.ExtractZip("mixed.zip"); !errors.Is(err, ErrBadPath) {
		t.Fatalf("mixed-case hidden zip entry = %v, want ErrBadPath", err)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "mixed", ".FB-evil")); !os.IsNotExist(err) {
		t.Fatalf("hidden zip entry extracted: %v", err)
	}

	// Share subpath must not expose the registry with a different case.
	sh := newShareRouter(t, st)
	shareURL, _ := postShare(t, sh, "/")
	token := shareTokenFromURL(t, shareURL)
	for _, sub := range []string{".FB-SHARES.JSON", ".fb-shares.json", "sub/.FB-shares.json"} {
		rec := shareGET(t, sh, "http://share.test/s/"+token+"?path="+sub)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("share path %q = %d %s, want 404", sub, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "TOPSECRET") {
			t.Fatalf("share path %q leaked share registry", sub)
		}
	}
}

func serveJSON(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, jsonReq(method, target, body))
	return rec
}

// Finding 3: cross-site state-changing requests and non-JSON bodies are
// rejected; same-origin and non-browser clients still work.
func TestCSRFOriginAndContentType(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("keep"), 0o644)

	cross := []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		func(r *http.Request) { r.Header.Set("Origin", "http://example.com:8080") },
		func(r *http.Request) { r.Header.Set("Origin", "null") },
	}
	for i, set := range cross {
		req := jsonReq("POST", "/api/delete", `{"path":"a.txt"}`)
		set(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-site case %d = %d %s, want 403", i, rec.Code, rec.Body)
		}
		if _, err := os.Stat(filepath.Join(st.Root(), "a.txt")); err != nil {
			t.Fatalf("cross-site case %d deleted file: %v", i, err)
		}
	}

	// Cross-site form POST to a handler without a JSON body.
	req := httptest.NewRequest("POST", "/api/trash/empty", strings.NewReader(""))
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site empty trash = %d, want 403", rec.Code)
	}

	// JSON handlers refuse bodies sent as text/plain or form data.
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", ""} {
		req := httptest.NewRequest("POST", "/api/delete", strings.NewReader(`{"path":"a.txt"}`))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("content-type %q = %d %s, want 415", ct, rec.Code, rec.Body)
		}
		if _, err := os.Stat(filepath.Join(st.Root(), "a.txt")); err != nil {
			t.Fatalf("content-type %q deleted file: %v", ct, err)
		}
	}

	// Same-origin requests are accepted.
	req = jsonReq("POST", "/api/delete", `{"path":"a.txt"}`)
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin delete = %d %s, want 200", rec.Code, rec.Body)
	}
	// Same-origin form-style POST to empty trash keeps working (the UI sends
	// this request with no Content-Type).
	req = httptest.NewRequest("POST", "/api/trash/empty", nil)
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin empty trash = %d %s, want 200", rec.Code, rec.Body)
	}
	// Non-browser clients without Origin/Sec-Fetch-Site stay allowed.
	os.WriteFile(filepath.Join(st.Root(), "b.txt"), []byte("x"), 0o644)
	if rec := serveJSON(t, h, "POST", "/api/delete", `{"path":"b.txt"}`); rec.Code != http.StatusOK {
		t.Fatalf("non-browser delete = %d %s, want 200", rec.Code, rec.Body)
	}
}

// Finding 4: drop uploads never replace existing files and the drop page
// reports the outcome.
func TestDropUploadNeverOverwrites(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "drop"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "drop", "existing.txt"), []byte("original"), 0o644)
	h := newShareRouter(t, st)

	rec := serveJSON(t, h, "POST", "http://files.test/api/share", `{"path":"drop","drop":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("drop create = %d %s", rec.Code, rec.Body)
	}
	var created struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	token := shareTokenFromURL(t, created.URL)

	drop := func(name, content string) *httptest.ResponseRecorder {
		body, ct := multipartBody(t, "file", name, content)
		req := httptest.NewRequest("POST", "http://share.test/s/"+token, body)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := drop("existing.txt", "second"); rec.Code != http.StatusSeeOther {
		t.Fatalf("drop upload = %d %s", rec.Code, rec.Body)
	} else if loc := rec.Header().Get("Location"); !strings.Contains(loc, "ok=1") {
		t.Fatalf("drop redirect = %q", loc)
	}
	if b, _ := os.ReadFile(filepath.Join(st.Root(), "drop", "existing.txt")); string(b) != "original" {
		t.Fatalf("drop overwrote existing file: %q", b)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "drop", "existing (1).txt")); err != nil || string(b) != "second" {
		t.Fatalf("renamed drop file = %q, %v", b, err)
	}
	if rec := drop("existing.txt", "third"); rec.Code != http.StatusSeeOther {
		t.Fatalf("second drop upload = %d %s", rec.Code, rec.Body)
	}
	if b, err := os.ReadFile(filepath.Join(st.Root(), "drop", "existing (2).txt")); err != nil || string(b) != "third" {
		t.Fatalf("second renamed drop file = %q, %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(st.Root(), "drop", "existing.txt")); string(b) != "original" {
		t.Fatalf("existing changed again: %q", b)
	}

	// Multi-file drop commits every part after the whole request parsed.
	body, ct := multipartFiles(t, uploadPart{"one.txt", "1"}, uploadPart{"two.txt", "2"})
	req := httptest.NewRequest("POST", "http://share.test/s/"+token, body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("multi drop = %d %s", rec.Code, rec.Body)
	} else if loc := rec.Header().Get("Location"); !strings.Contains(loc, "ok=2") {
		t.Fatalf("multi drop redirect = %q", loc)
	}
	for _, n := range []string{"one.txt", "two.txt"} {
		if _, err := os.Stat(filepath.Join(st.Root(), "drop", n)); err != nil {
			t.Fatalf("multi drop missing %s: %v", n, err)
		}
	}

	page := shareGET(t, h, "http://share.test/s/"+token+"?ok=1")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "not overwritten") {
		t.Fatalf("drop page = %d %s", page.Code, page.Body)
	}
}

// Finding 5: compare-and-save and other conflict checks are serialized.
func TestConcurrentSaveWithSameETag(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "note.txt"), []byte("old"), 0o644)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/text?path=note.txt", nil))
	var got struct{ ETag string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.ETag == "" {
		t.Fatalf("etag = %q, %v", got.ETag, err)
	}

	const n = 8
	codes := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest("PUT", "/api/text?path=note.txt", strings.NewReader(strings.Repeat("x", i+1)))
			req.Header.Set("If-Match", got.ETag)
			r := httptest.NewRecorder()
			<-start
			h.ServeHTTP(r, req)
			codes[i] = r.Code
		}(i)
	}
	close(start)
	wg.Wait()
	ok, conflict := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		default:
			t.Fatalf("unexpected status %d (all=%v)", c, codes)
		}
	}
	if ok != 1 || conflict != n-1 {
		t.Fatalf("statuses = %v, want 1x200 and %dx409", codes, n-1)
	}
}

func TestConcurrentRenameToOneDestination(t *testing.T) {
	st, h := newTestServer(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(st.Root(), "b.txt"), []byte("b"), 0o644)

	codes := make([]int, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, from := range []string{"a.txt", "b.txt"} {
		wg.Add(1)
		go func(i int, from string) {
			defer wg.Done()
			r := httptest.NewRecorder()
			<-start
			h.ServeHTTP(r, jsonReq("POST", "/api/rename", `{"from":"`+from+`","to":"target.txt"}`))
			codes[i] = r.Code
		}(i, from)
	}
	close(start)
	wg.Wait()
	ok, conflict := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("rename statuses = %v, want one 200 and one 409", codes)
	}
	if _, err := os.Stat(filepath.Join(st.Root(), "target.txt")); err != nil {
		t.Fatalf("target missing: %v", err)
	}
}

func TestConcurrentRestoreSameOriginal(t *testing.T) {
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "x.txt"), []byte("one"), 0o644)
	if err := st.Delete("x.txt"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(st.Root(), "x.txt"), []byte("two"), 0o644)
	if err := st.Delete("x.txt"); err != nil {
		t.Fatal(err)
	}
	items, err := st.Trash()
	if err != nil || len(items) != 2 {
		t.Fatalf("trash = %+v, %v", items, err)
	}

	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			<-start
			errs[i] = st.Restore(id)
		}(i, it.ID)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("restore %d: %v", i, err)
		}
	}
	got := map[string]bool{}
	for _, name := range []string{"x.txt", "x (1).txt"} {
		b, err := os.ReadFile(filepath.Join(st.Root(), name))
		if err == nil {
			got[string(b)] = true
		}
	}
	if !got["one"] || !got["two"] {
		t.Fatalf("restored contents = %v, want both one and two", got)
	}
}

func TestConcurrentExtractOneDestination(t *testing.T) {
	st := newTestStore(t)
	z := makeZipBytes(t, map[string]string{"x.txt": "hello"})
	if err := os.WriteFile(filepath.Join(st.Root(), "pack.zip"), z, 0o644); err != nil {
		t.Fatal(err)
	}
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = st.ExtractZip("pack.zip")
		}(i)
	}
	close(start)
	wg.Wait()
	ok := 0
	exists := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrExists):
			exists++
		default:
			t.Fatalf("extract error = %v", err)
		}
	}
	if ok != 1 || exists != 1 {
		t.Fatalf("extract results = %v, want one success and one ErrExists", errs)
	}
}

// Finding 7: a failed multipart request commits none of its earlier parts.
func TestFailedMultipartCommitsNothing(t *testing.T) {
	root := t.TempDir()
	st, err := NewStore(root, 2048)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouterCfg(st, routerConfig{
		ShareSecret: "test-secret",
		ShareHost:   "share.test",
		ShareTTL:    time.Hour,
	})

	parts := []uploadPart{{"small.txt", strings.Repeat("a", 10)}, {"big.txt", strings.Repeat("b", 4000)}}

	body, ct := multipartFiles(t, parts...)
	req := httptest.NewRequest("POST", "/api/upload?path=uploads", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized multipart = %d %s, want 413", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "uploads", "small.txt")); !os.IsNotExist(err) {
		t.Fatalf("first part was committed despite 413: %v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(root, tmpPrefix+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("staging leftovers: %v", leftovers)
	}

	// Same for a share drop upload.
	os.MkdirAll(filepath.Join(root, "drop"), 0o755)
	rec = serveJSON(t, h, "POST", "http://files.test/api/share", `{"path":"drop","drop":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("drop create = %d %s", rec.Code, rec.Body)
	}
	var created struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	token := shareTokenFromURL(t, created.URL)
	body, ct = multipartFiles(t, parts...)
	req = httptest.NewRequest("POST", "http://share.test/s/"+token, body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized drop = %d %s, want 413", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "drop", "small.txt")); !os.IsNotExist(err) {
		t.Fatalf("drop first part was committed despite 413: %v", err)
	}

	// A request within the limit commits every part.
	small := []uploadPart{{"one.txt", "12345"}, {"two.txt", "67890"}}
	body, ct = multipartFiles(t, small...)
	req = httptest.NewRequest("POST", "/api/upload?path=uploads", body)
	req.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("small multipart = %d %s", rec.Code, rec.Body)
	}
	var saved struct {
		Saved []string `json:"saved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || len(saved.Saved) != 2 {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
}

// Finding 8: zip errors surface before headers and archives are complete.
func TestZipErrorsAndContentLength(t *testing.T) {
	root := t.TempDir()
	st, err := NewStore(root, 512)
	if err != nil {
		t.Fatal(err)
	}
	h := newRouter(st)
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "a.txt"), []byte("hello"), 0o644)
	// Incompressible content so the archive itself exceeds the limit.
	big := make([]byte, 4000)
	x := uint32(12345)
	for i := range big {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		big[i] = byte(x)
	}
	os.WriteFile(filepath.Join(root, "big.txt"), big, 0o644)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=missing.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("zip missing = %d %s, want 404", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Header().Get("Content-Type"), "zip") {
		t.Fatalf("missing zip sent zip headers: %v", rec.Header())
	}

	// The archive exceeds the store limit: must fail before any zip bytes.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=big.txt", nil))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized zip = %d %s, want 413", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Header().Get("Content-Type"), "zip") {
		t.Fatalf("oversized zip sent zip headers: %v", rec.Header())
	}

	// Success sets Content-Length matching the body.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/zip?path=docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("zip docs = %d %s", rec.Code, rec.Body)
	}
	if cl := rec.Header().Get("Content-Length"); cl == "" || cl != strconvItoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, body = %d", cl, rec.Body.Len())
	}

	// A file that vanishes after preparation aborts the build and cleans up.
	os.WriteFile(filepath.Join(root, "docs", "gone.txt"), []byte("bye"), 0o644)
	items, err := st.prepareZip([]string{"docs"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "docs", "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.zipToTemp(items); err == nil {
		t.Fatal("zipToTemp succeeded with a vanished file")
	}
	leftovers, _ := filepath.Glob(filepath.Join(root, tmpPrefix+"*"))
	if len(leftovers) != 0 {
		t.Fatalf("zip temp leftovers: %v", leftovers)
	}
}

func strconvItoa(n int) string {
	return strconv.Itoa(n)
}

// Finding 8 (share): share zip responses also carry Content-Length and
// no-store.
func TestShareZipContentLength(t *testing.T) {
	st := newTestStore(t)
	os.MkdirAll(filepath.Join(st.Root(), "docs"), 0o755)
	os.WriteFile(filepath.Join(st.Root(), "docs", "a.txt"), []byte("hello"), 0o644)
	h := newShareRouter(t, st)
	shareURL, _ := postShare(t, h, "docs")
	token := shareTokenFromURL(t, shareURL)
	rec := shareGET(t, h, "http://share.test/s/"+token+"?zip=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("share zip = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Content-Length") != strconvItoa(rec.Body.Len()) {
		t.Fatalf("share zip Content-Length = %q, body = %d", rec.Header().Get("Content-Length"), rec.Body.Len())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("share zip Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

// Finding 10: share tokens never reach request logs or the activity feed.
func TestLogRedactsShareTokens(t *testing.T) {
	cases := map[string]string{
		"/s/abc.def":     "/s/[redacted]",
		"/s/abc":         "/s/[redacted]",
		"/s/":            "/s/",
		"/api/list":      "/api/list",
		"/shares":        "/shares",
		"/s/a/b?x=token": "/s/[redacted]",
	}
	for in, want := range cases {
		if got := redactLogPath(in); got != want {
			t.Errorf("redactLogPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := redactLogPath("/S/SECRET"); strings.Contains(got, "SECRET") {
		t.Errorf("uppercase /S/ token not redacted: %q", got)
	}

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)

	hh := logReq(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	hh.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/s/SUPERSECRETTOKEN", nil))
	line := buf.String()
	if !strings.Contains(line, "POST /s/[redacted] 204") || strings.Contains(line, "SUPERSECRETTOKEN") {
		t.Fatalf("log line = %q", line)
	}

	// End-to-end: a real share request is logged without the token and the
	// activity feed never contains it either.
	buf.Reset()
	st := newTestStore(t)
	os.WriteFile(filepath.Join(st.Root(), "a.txt"), []byte("hi"), 0o644)
	h := newShareRouter(t, st)
	shareURL, _ := postShare(t, h, "a.txt")
	token := shareTokenFromURL(t, shareURL)
	if rec := shareGET(t, h, "http://share.test/s/"+token); rec.Code != http.StatusOK {
		t.Fatalf("share get = %d", rec.Code)
	}
	if strings.Contains(buf.String(), token) {
		t.Fatalf("request log contains token: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "/s/[redacted]") {
		t.Fatalf("request log missing redacted path: %q", buf.String())
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/activity", nil))
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("activity feed contains token: %s", rec.Body)
	}
}

// Finding 6: the service worker must not cache /s/ or no-store responses.
func TestServiceWorkerBypassesShares(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/sw.js", nil))
	body := rec.Body.String()
	for _, want := range []string{`url.pathname.startsWith("/s/")`, `no-store`, `res.type !== "basic"`, `filebucket-v5`} {
		if !strings.Contains(body, want) {
			t.Fatalf("sw.js missing %q:\n%s", want, body)
		}
	}
}
