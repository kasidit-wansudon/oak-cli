package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The same cases are run against the script in the repository oakstack.
func TestRules(t *testing.T) {
	text, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Case     string
		Document json.RawMessage
		Problems []string
	}
	if err := json.Unmarshal(text, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Case, func(t *testing.T) {
			document := []byte(c.Document)
			var text string
			if json.Unmarshal(document, &text) == nil {
				document = []byte(text)
			}
			if got := Problems(document); !slices.Equal(got, c.Problems) {
				t.Errorf("got  %q\nwant %q", got, c.Problems)
			}
		})
	}
}

func TestBuiltInList(t *testing.T) {
	if found := Problems(BuiltIn); len(found) > 0 {
		t.Error(strings.Join(found, "\n"))
	}
	if _, err := Parse(BuiltIn); err != nil {
		t.Error(err)
	}
}

func list(updated, name, what string) []byte {
	data, err := json.Marshal(List{Updated: updated, Repositories: []Entry{{Name: name, What: what, State: "works"}}})
	if err != nil {
		panic(err)
	}
	return data
}

func TestParseRefusesWhatIsDangerous(t *testing.T) {
	for name, data := range map[string][]byte{
		"not JSON":              []byte("<html>"),
		"empty":                 []byte(`{"updated":"2026-12-25","repositories":[]}`),
		"a path as a name":      list("2026-12-25", "../../x", ""),
		"a command as a name":   list("2026-12-25", "-x", ""),
		"escape code in a text": list("2026-12-25", "a", "\x1b]0;x\a"),
		"escape code in a date": list("\x1b[2J", "a", ""),
	} {
		if _, err := Parse(data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := Parse(list("2030-01-01", "a", "An area that this program does not know.")); err != nil {
		t.Error("a list of the future must be readable:", err)
	}
}

func TestSearch(t *testing.T) {
	l := List{Repositories: []Entry{
		{Name: "go-cache", Area: "Go", Kind: "library", What: "Memory and Redis."},
		{Name: "chart", Area: "React Native", Kind: "library", What: "Draws."},
		{Name: "board", Area: "React", Kind: "app", What: "Draws.", Limits: "Redis is not used."},
	}}
	for _, c := range []struct{ area, kind, words, want string }{
		{"", "", "", "go-cache chart board"},
		{"", "", "REDIS", "go-cache"},
		{"", "", "redis memory", "go-cache"},
		{"", "", "redis draws", ""},
		{"react", "", "", "board"},
		{"react native", "", "", "chart"},
		{"", "Library", "draws", "chart"},
		{"go", "app", "", ""},
	} {
		var got []string
		for _, e := range l.Search(c.area, c.kind, strings.Fields(c.words)) {
			got = append(got, e.Name)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

// server counts the questions and gives the same answer to all of them.
func server(t *testing.T, status int, body []byte) (url string, asked *int) {
	asked = new(int)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*asked++
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s.URL, asked
}

const future = "2099-01-01" // newer than the built-in list

func TestLoad(t *testing.T) {
	builtIn, _ := Parse(BuiltIn)
	first := builtIn.Repositories[0].Name
	cached := list(future, "cached", "")
	fresh := list("2099-01-02", "fresh", "")
	for _, c := range []struct {
		name   string
		cache  []byte
		age    time.Duration
		mode   Mode
		status int
		answer []byte
		want   string // name of the first repository
		asked  int
		fails  bool
	}{
		{name: "first call", status: 200, answer: fresh, want: "fresh", asked: 1},
		{name: "copy of today", cache: cached, age: time.Hour, status: 200, answer: fresh, want: "cached"},
		{name: "copy of yesterday", cache: cached, age: 25 * time.Hour, status: 200, answer: fresh, want: "fresh", asked: 1},
		{name: "copy from the future", cache: cached, age: -time.Hour, status: 200, answer: fresh, want: "fresh", asked: 1},
		{name: "refresh", cache: cached, age: time.Hour, mode: Refresh, status: 200, answer: fresh, want: "fresh", asked: 1},
		{name: "offline with an old copy", cache: cached, age: 999 * time.Hour, mode: Offline, status: 200, answer: fresh, want: "cached"},
		{name: "offline without a copy", mode: Offline, status: 200, answer: fresh, want: first},
		{name: "GitHub is down, old copy", cache: cached, age: 25 * time.Hour, status: 500, want: "cached", asked: 1, fails: true},
		{name: "GitHub is down, no copy", status: 500, want: first, asked: 1, fails: true},
		{name: "login page of a WiFi", status: 200, answer: []byte("<html>"), want: first, asked: 1, fails: true},
		{name: "endless list", status: 200, answer: append(fresh[:len(fresh):len(fresh)], bytes.Repeat([]byte(" "), 5<<20)...), want: first, asked: 1, fails: true},
		{name: "broken copy", cache: []byte(`{"upd`), status: 200, answer: fresh, want: "fresh", asked: 1},
		{name: "copy older than the program", cache: list("2020-01-01", "old", ""), status: 500, want: first, asked: 1, fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			url, asked := server(t, c.status, c.answer)
			file := filepath.Join(t.TempDir(), "new", "repos.json")
			if c.cache != nil {
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, c.cache, 0o644); err != nil {
					t.Fatal(err)
				}
				when := time.Now().Add(-c.age)
				if err := os.Chtimes(file, when, when); err != nil {
					t.Fatal(err)
				}
			}
			source := Source{URL: url, Cache: file, MaxAge: 24 * time.Hour, Client: http.DefaultClient}
			l, data, err := source.Load(context.Background(), c.mode)
			if l.Repositories[0].Name != c.want || *asked != c.asked || (err != nil) != c.fails {
				t.Errorf("got %s after %d questions, error %v", l.Repositories[0].Name, *asked, err)
			}
			if again, err := Parse(data); err != nil || again.Repositories[0] != l.Repositories[0] {
				t.Error("list and text differ")
			}
			// What was fetched is there for the next call, what failed has not replaced anything.
			after, _ := os.ReadFile(file)
			want := c.cache
			if c.want == "fresh" {
				want = fresh
			}
			if string(after) != string(want) {
				t.Errorf("copy on disk: %q", after)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), "*.tmp")); len(left) > 0 {
				t.Error("left behind:", left)
			}
		})
	}
}

func TestLoadWithoutPlaceForACopy(t *testing.T) {
	url, _ := server(t, 200, list(future, "fresh", ""))
	occupied := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(occupied, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	directory := filepath.Join(folder, "repos.json")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"", filepath.Join(occupied, "repos.json"), directory} {
		l, _, err := Source{URL: url, Cache: file, Client: http.DefaultClient}.Load(context.Background(), Normal)
		if err != nil || l.Repositories[0].Name != "fresh" {
			t.Errorf("cache %q: %v %v", file, l.Updated, err)
		}
	}
	if left, _ := os.ReadDir(folder); len(left) != 1 {
		t.Error("left behind:", left)
	}
}
