package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kasidit-wansudon/oak-cli/internal/catalog"
)

const testList = `{"updated": "2099-01-01", "repositories": [
  {"name": "backup-tool", "area": "Operations", "kind": "command", "what": "Saves databases.", "state": "works", "checked": "Go tests.", "limits": "Not on Windows."},
  {"name": "go-cache", "area": "Go", "kind": "library", "what": "Keeps values.", "state": "works", "checked": "Go tests.", "limits": ""},
  {"name": "go-new", "area": "Go", "kind": "library", "what": "Is a plan.", "state": "in work", "checked": "Nothing yet.", "limits": ""}
]}`

type setup struct {
	program
	stdout, stderr bytes.Buffer
	opened         string
	missing        string // a path that answers 404
	down           bool
	asked          atomic.Int64
}

func start(t *testing.T) *setup {
	s := &setup{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.asked.Add(1)
		name := strings.Split(strings.TrimPrefix(r.URL.Path, "/"+catalog.Owner+"/"), "/")[0]
		switch {
		case s.down:
			w.WriteHeader(http.StatusServiceUnavailable)
		case s.missing != "" && strings.HasSuffix(r.URL.Path, s.missing):
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/list":
			w.Write([]byte(testList))
		case strings.HasPrefix(r.URL.Path, "/users/"):
			w.Write([]byte(`[{"name": "backup-tool"}, {"name": "go-cache"}, {"name": "go-new"}]`))
		case strings.HasSuffix(r.URL.Path, "/tar.gz/HEAD"):
			zipped := gzip.NewWriter(w)
			archive := tar.NewWriter(zipped)
			files := []string{"README.md", "LICENSE"}
			if name == "go-new" {
				files = []string{"README.md", "vendor/LICENSE"} // that of somebody else
				archive.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name + "-HEAD/shortcut", Linkname: "README.md"})
			}
			for _, file := range files {
				archive.WriteHeader(&tar.Header{Name: name + "-HEAD/" + file, Mode: 0o644})
			}
			archive.Close()
			zipped.Close()
		}
	}))
	t.Cleanup(server.Close)
	t.Chdir(t.TempDir())
	s.program = program{
		out:     &s.stdout,
		err:     &s.stderr,
		source:  catalog.Source{URL: server.URL + "/list", Client: server.Client()},
		github:  catalog.GitHub{API: server.URL, Raw: server.URL, Archive: server.URL, Client: server.Client()},
		browser: func(url string) error { s.opened = url; return nil },
	}
	return s
}

func (s *setup) oak(t *testing.T, code int, args ...string) (stdout, stderr string) {
	t.Helper()
	s.stdout.Reset()
	s.stderr.Reset()
	if got := s.run(context.Background(), args); got != code {
		t.Errorf("oak %s: exit code %d, want %d\n%s%s", strings.Join(args, " "), got, code, &s.stdout, &s.stderr)
	}
	return s.stdout.String(), s.stderr.String()
}

func TestListAndSearch(t *testing.T) {
	s := start(t)
	const (
		backup = "backup-tool (Operations, command)\n    Saves databases.\n"
		cache  = "go-cache (Go, library)\n    Keeps values.\n"
		plan   = "go-new (Go, library, in work)\n    Is a plan.\n"
	)
	for args, want := range map[string]string{
		"list":                             backup + cache + plan,
		"list -area go":                    cache + plan,
		"list --kind=command":              backup,
		"search database":                  backup,
		"search go -kind library keeps":    cache,
		"search -area GO -kind LIBRARY go": cache + plan,
	} {
		if out, errs := s.oak(t, ok, strings.Fields(args)...); out != want || errs != "" {
			t.Errorf("oak %s:\n%s%s", args, out, errs)
		}
	}
	if out, errs := s.oak(t, no, "search", "blockchain"); out != "" || errs != "oak: nothing found\n" {
		t.Errorf("%q %q", out, errs)
	}
	if _, errs := s.oak(t, failed, "list", "-area", "rust"); !strings.Contains(errs, "only: Go, Operations") {
		t.Error(errs)
	}
}

func TestShow(t *testing.T) {
	s := start(t)
	want := `Name     backup-tool
Area     Operations
Kind     command
What     Saves databases.
State    works
Checked  Go tests.
Limits   Not on Windows.
Page     https://github.com/kasidit-wansudon/backup-tool
`
	if out, _ := s.oak(t, ok, "show", "backup-tool"); out != want {
		t.Error(out)
	}
	if out, _ := s.oak(t, ok, "show", "go-cache"); strings.Contains(out, "Limits") {
		t.Error("an empty line for the limits:", out)
	}
	if _, errs := s.oak(t, no, "show", "cache"); !strings.Contains(errs, "did you mean: go-cache") {
		t.Error(errs)
	}
	if _, errs := s.oak(t, no, "show", "go"); !strings.Contains(errs, "did you mean: go-cache, go-new") {
		t.Error(errs)
	}
	if _, errs := s.oak(t, no, "show", "blockchain"); !strings.Contains(errs, "see: oak list") {
		t.Error(errs)
	}
	s.down = true // so the built-in list is used, which has many of these
	for _, name := range []string{"laravel-blockchain", "", "-"} {
		if _, errs := s.oak(t, no, "show", name); !strings.Contains(errs, "in the list, see: oak list") {
			t.Error(errs)
		}
	}
	if _, errs := s.oak(t, no, "show", "laravel-library"); !strings.Contains(errs, "entries mention it, see: oak search laravel library") {
		t.Error(errs)
	}
}

func TestOpen(t *testing.T) {
	s := start(t)
	const page = "https://github.com/kasidit-wansudon/go-cache"
	if out, _ := s.oak(t, ok, "open", "go-cache"); out != page+"\n" || s.opened != page {
		t.Errorf("printed %q, opened %q", out, s.opened)
	}
	s.browser = func(string) error { return errors.New("no display") }
	if out, errs := s.oak(t, no, "open", "go-cache"); out != page+"\n" || !strings.Contains(errs, "no display") {
		t.Errorf("%q %q", out, errs)
	}
}

func TestNew(t *testing.T) {
	s := start(t)
	out, errs := s.oak(t, ok, "new", "go-cache")
	if !strings.Contains(out, "into go-cache, files: 2") || !strings.Contains(out, "Keep the file LICENSE") || errs != "" {
		t.Errorf("%s%s", out, errs)
	}
	if _, err := os.Stat(filepath.Join("go-cache", "README.md")); err != nil {
		t.Error(err)
	}
	if _, errs := s.oak(t, no, "new", "go-cache"); !strings.Contains(errs, "exists already") {
		t.Error(errs)
	}
	s.oak(t, ok, "new", "go-cache", "mine")
	if _, err := os.Stat(filepath.Join("mine", "LICENSE")); err != nil {
		t.Error(err)
	}
	out, errs = s.oak(t, ok, "new", "go-new")
	if strings.Contains(out, "LICENSE") || !strings.Contains(errs, "has no file LICENSE") || !strings.Contains(errs, "still in work") || !strings.Contains(errs, "left out: shortcut") {
		t.Errorf("%s%s", out, errs)
	}
	asked := s.asked.Load()
	s.oak(t, no, "new", "../go-cache")
	if s.asked.Load() != asked+1 { // the list, nothing else
		t.Error("asked GitHub for a repository that is not in the list")
	}
}

func TestCheck(t *testing.T) {
	s := start(t)
	if out, _ := s.oak(t, ok, "check"); out != "no problem found\n" {
		t.Error(out)
	}
	s.missing = "/go-cache/HEAD/LICENSE"
	if out, _ := s.oak(t, no, "check"); out != "go-cache: has no file LICENSE\n" {
		t.Error(out)
	}
	s.missing = ""
	s.source.Cache, s.source.MaxAge = "repos.json", time.Hour
	s.oak(t, ok, "list")
	asked := s.asked.Load()
	s.oak(t, ok, "list")
	s.oak(t, ok, "check", "-offline")
	if s.asked.Load() != asked {
		t.Error("the copy on disk was not used")
	}
	s.oak(t, ok, "check")
	// The list, the repositories, three times README.md and twice LICENSE.
	if s.asked.Load() != asked+7 {
		t.Error("check did not fetch the list again")
	}
	if err := os.WriteFile("bad.json", []byte(strings.Replace(testList, "Keeps values.", "keeps", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.oak(t, no, "check", "bad.json"); out != "go-cache: what must be one sentence, from a capital letter to a full stop\n" {
		t.Error(out)
	}
	s.oak(t, failed, "check", "nothing.json")
	s.down = true
	if _, errs := s.oak(t, failed, "check"); !strings.Contains(errs, "GitHub could not be asked") {
		t.Error(errs)
	}
}

func TestWithoutNetwork(t *testing.T) {
	s := start(t)
	s.down = true
	out, errs := s.oak(t, ok, "list")
	if !strings.Contains(errs, "a newer one could not be fetched") || !strings.Contains(out, "\n") {
		t.Errorf("%q %q", out, errs)
	}
	asked := s.asked.Load()
	again, errs := s.oak(t, ok, "list", "-offline")
	if again != out || errs != "" {
		t.Errorf("not the built-in list, or a complaint: %q", errs)
	}
	s.oak(t, ok, "check", "-offline")
	if s.asked.Load() != asked {
		t.Error("the network was used")
	}
}

func TestWrongCalls(t *testing.T) {
	s := start(t)
	for _, args := range []string{
		"", "bogus", "list words", "search", "search -kind", "search -color red x", "show", "show a b", "open",
		"new", "new a b c", "new go-cache -offline", "check a b", "show go-cache -area go", "list -offline -refresh",
	} {
		if out, errs := s.oak(t, failed, strings.Fields(args)...); out != "" || errs == "" {
			t.Errorf("oak %s: %q %q", args, out, errs)
		}
	}
	s.oak(t, failed, "new", "go-cache", "")
	if s.asked.Load() > 1 {
		t.Error("a wrong call used the network")
	}
	for _, args := range []string{"help", "-h", "--help", "list -h", "version"} {
		if out, errs := s.oak(t, ok, strings.Fields(args)...); out == "" || errs != "" {
			t.Errorf("oak %s: %q %q", args, out, errs)
		}
	}
}

// The answers printed in README.md are those of the built-in list.
func TestReadme(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	s := start(t)
	checked := 0
	for i, block := range strings.Split(string(readme), "```") {
		text, console := strings.CutPrefix(block, "console\n")
		if i%2 == 0 || !console {
			continue
		}
		for _, example := range strings.Split(strings.TrimPrefix(text, "$ oak "), "\n$ oak ") {
			command, want, _ := strings.Cut(example, "\n")
			if strings.HasPrefix(command, "new ") {
				continue // the number of files changes with the repository
			}
			got, _ := s.oak(t, ok, append(strings.Fields(command), "-offline")...)
			if strings.TrimSpace(got) != strings.TrimSpace(want) {
				t.Errorf("oak %s:\n%s", command, got)
			}
			checked++
		}
	}
	if checked < 3 {
		t.Errorf("only %d examples found", checked)
	}
}
