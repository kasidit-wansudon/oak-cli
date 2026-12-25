package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fake plays the three hosts of GitHub.
type fake struct {
	repositories []string
	files        map[string]bool // "name/README.md"
	archives     map[string][]byte
	failOn       string // part of a path that gets the status fails
	fails        int
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.failOn != "" && strings.Contains(r.URL.Path, f.failOn) {
		w.WriteHeader(f.fails)
		return
	}
	rest, _ := strings.CutPrefix(r.URL.Path, "/"+Owner+"/")
	name, archive := strings.CutSuffix(rest, "/tar.gz/HEAD")
	switch {
	case r.URL.Path == "/users/"+Owner+"/repos":
		var page int
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		batch := []map[string]string{}
		for i := (page - 1) * 100; i < min(page*100, len(f.repositories)); i++ {
			batch = append(batch, map[string]string{"name": f.repositories[i]})
		}
		json.NewEncoder(w).Encode(batch)
	case archive && f.archives[name] != nil:
		w.Write(f.archives[name])
	case r.Method == http.MethodHead && f.files[strings.Replace(rest, "/HEAD/", "/", 1)]:
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fake) start(t *testing.T) GitHub {
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	return GitHub{API: s.URL, Raw: s.URL, Archive: s.URL, Client: s.Client()}
}

func TestProblemsOnGitHub(t *testing.T) {
	f := &fake{files: map[string]bool{
		"good/README.md": true, "good/LICENSE": true,
		"bare/README.md": true,
		"mute/LICENSE":   true,
	}}
	for i := range 100 { // the interesting ones are on the second page
		f.repositories = append(f.repositories, fmt.Sprint("other-", i))
	}
	f.repositories = append(f.repositories, "good", "bare", "mute")
	entries := []Entry{
		{Name: "good", State: "works"}, {Name: "bare", State: "works"}, {Name: "mute", State: "works"},
		{Name: "gone", State: "works"}, {Name: "bare", State: "in work"},
	}
	got, err := f.start(t).Problems(context.Background(), entries)
	want := []string{"gone: there is no public repository with this name", "bare: has no file LICENSE", "mute: has no file README.md"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}

	// No answer must not look like a missing repository or file.
	for _, part := range []string{"/users/", "good/HEAD/LICENSE"} {
		for _, status := range []int{403, 429, 500} {
			f.failOn, f.fails = part, status
			if got, err := f.start(t).Problems(context.Background(), entries); err == nil || got != nil {
				t.Errorf("%s with status %d: got %q, %v", part, status, got, err)
			}
		}
	}
}

func pack(t *testing.T, headers ...tar.Header) []byte {
	var buffer bytes.Buffer
	zipped := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(zipped)
	for _, h := range headers {
		content := strings.Repeat("x", int(h.Size))
		if h.Typeflag == tar.TypeXGlobalHeader {
			h.PAXRecords = map[string]string{"comment": "commit"}
		}
		if err := archive.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		archive.Write([]byte(content))
	}
	if err := errors.Join(archive.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func file(name string, mode int64) tar.Header {
	return tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: 5}
}

func TestCopy(t *testing.T) {
	f := &fake{archives: map[string][]byte{"a": pack(t,
		tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header"},
		tar.Header{Typeflag: tar.TypeDir, Name: "a-HEAD/", Mode: 0o775},
		file("a-HEAD/LICENSE", 0o664),
		file("a-HEAD/deep/er/run.sh", 0o775),
		tar.Header{Typeflag: tar.TypeSymlink, Name: "a-HEAD/link", Linkname: "/etc/passwd"},
	)}}
	folder := filepath.Join(t.TempDir(), "mine")
	copied, err := f.start(t).Copy(context.Background(), "a", folder)
	if err != nil || copied.Files != 2 || !copied.Licence || !slices.Equal(copied.Links, []string{"link"}) {
		t.Fatalf("%+v, %v", copied, err)
	}
	for name, executable := range map[string]bool{"LICENSE": false, "deep/er/run.sh": true} {
		info, err := os.Stat(filepath.Join(folder, name))
		if err != nil || info.Size() != 5 || info.Mode()&0o100 != 0 != executable {
			t.Errorf("%s: %v, %v", name, info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(folder, "link")); err == nil {
		t.Error("the link was written")
	}
}

func TestCopyNeverTouchesWhatIsThere(t *testing.T) {
	f := &fake{archives: map[string][]byte{"a": pack(t, file("a-HEAD/b", 0o644))}}
	github := f.start(t)
	there := t.TempDir()
	mine := filepath.Join(there, "mine")
	if err := os.WriteFile(mine, []byte("my work"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	dangling := filepath.Join(there, "dangling")
	if err := os.Symlink(filepath.Join(there, "nothing"), dangling); err != nil {
		t.Skip(err)
	}
	for _, folder := range []string{there, empty, mine, dangling} {
		if _, err := github.Copy(context.Background(), "a", folder); err == nil || !strings.Contains(err.Error(), "exists already") {
			t.Errorf("%s: %v", folder, err)
		}
	}
	if text, err := os.ReadFile(mine); err != nil || string(text) != "my work" {
		t.Errorf("%q, %v", text, err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Error("something was written into the empty folder")
	}
	if entries, _ := os.ReadDir(there); len(entries) != 2 {
		t.Error("something was written beside my file")
	}
}

func TestFailedCopyLeavesNothing(t *testing.T) {
	whole := pack(t, file("a-HEAD/b", 0o644), file("a-HEAD/c", 0o644))
	wrongSum := bytes.Clone(whole)
	wrongSum[len(wrongSum)-6] ^= 1
	f := &fake{archives: map[string][]byte{
		"cut":     whole[:len(whole)-20],
		"sum":     wrongSum,
		"html":    []byte("<html>"),
		"empty":   pack(t, tar.Header{Typeflag: tar.TypeDir, Name: "a-HEAD/", Mode: 0o755}),
		"outside": pack(t, file("a-HEAD/b", 0o644), file("a-HEAD/x/../../../escaped", 0o644)),
		"up":      pack(t, file("a-HEAD/b", 0o644), file("../escaped", 0o644), file("a/../../escaped", 0o644)),
		"twice":   pack(t, file("a-HEAD/b", 0o644), file("a-HEAD/b", 0o644)),
		"device":  pack(t, file("a-HEAD/b", 0o644), tar.Header{Typeflag: tar.TypeFifo, Name: "a-HEAD/pipe"}),
	}}
	github := f.start(t)
	for _, name := range []string{"cut", "sum", "html", "empty", "outside", "up", "twice", "device", "unknown"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			_, err := github.Copy(context.Background(), name, filepath.Join(parent, "mine"))
			if err == nil {
				t.Error("no error")
			}
			if left, _ := os.ReadDir(parent); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestCopyHasALimit(t *testing.T) {
	var buffer bytes.Buffer
	zipped := gzip.NewWriter(&buffer)
	// The header alone is enough: nothing of such a file may be written.
	if err := tar.NewWriter(zipped).WriteHeader(&tar.Header{Name: "a-HEAD/b", Mode: 0o644, Size: maxCopy + 1}); err != nil {
		t.Fatal(err)
	}
	zipped.Close()
	f := &fake{archives: map[string][]byte{"a": buffer.Bytes()}}
	_, err := f.start(t).Copy(context.Background(), "a", filepath.Join(t.TempDir(), "mine"))
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("got %v", err)
	}
}

func TestInterruptedCopyLeavesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	whole := pack(t, file("a-HEAD/b", 0o644))
	parent := t.TempDir()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(whole[:20])
		w.(http.Flusher).Flush()
		cancel() // Ctrl-C in the middle of the download
		<-r.Context().Done()
	}))
	defer s.Close()
	_, err := GitHub{Archive: s.URL, Client: s.Client()}.Copy(ctx, "a", filepath.Join(parent, "mine"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if left, _ := os.ReadDir(parent); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
