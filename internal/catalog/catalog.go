// Package catalog knows the list of the OakStack repositories: where to get it,
// what is allowed in it, and how to ask GitHub about the entries.
package catalog

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Owner is the GitHub account of all repositories.
const Owner = "kasidit-wansudon"

// BuiltIn is the list as it was when this program was built.
//
//go:embed repos.json
var BuiltIn []byte

// Entry is one repository.
type Entry struct {
	Name    string `json:"name"`
	Area    string `json:"area"`
	Kind    string `json:"kind"`
	What    string `json:"what"`
	State   string `json:"state"`
	Checked string `json:"checked"`
	Limits  string `json:"limits"`
}

// Works says whether the repository is ready to be used.
func (e Entry) Works() bool { return e.State == "works" }

// URL is the page of the repository.
func (e Entry) URL() string { return "https://github.com/" + Owner + "/" + e.Name }

// List is the content of a repos.json.
type List struct {
	Updated      string  `json:"updated"`
	Repositories []Entry `json:"repositories"`
}

// Parse reads a list that is good enough to work with. It is less strict than
// Problems, so that an old program can still read a list with a new area. What it
// insists on is safety: names become addresses, and texts go to a terminal.
func Parse(data []byte) (List, error) {
	var list List
	if err := json.Unmarshal(data, &list); err != nil {
		return List{}, err
	}
	if len(list.Repositories) == 0 {
		return List{}, errors.New("no repositories in it")
	}
	for _, e := range list.Repositories {
		if !validName.MatchString(e.Name) {
			return List{}, fmt.Errorf("%q is not the name of a repository", e.Name)
		}
		if strings.ContainsFunc(e.Area+e.Kind+e.What+e.State+e.Checked+e.Limits+list.Updated, unicode.IsControl) {
			return List{}, fmt.Errorf("control characters in the text of %s", e.Name)
		}
	}
	return list, nil
}

// Find returns the entry with this name.
func (l List) Find(name string) (Entry, bool) {
	i := slices.IndexFunc(l.Repositories, func(e Entry) bool { return strings.EqualFold(e.Name, name) })
	if i < 0 {
		return Entry{}, false
	}
	return l.Repositories[i], true
}

// Search returns the entries that contain all words, in any order and in small
// or capital letters. Area and kind have to be equal; empty ones are ignored.
func (l List) Search(area, kind string, words []string) []Entry {
	var found []Entry
	for _, e := range l.Repositories {
		text := strings.ToLower(strings.Join([]string{e.Name, e.Area, e.Kind, e.What}, "\n"))
		if (area == "" || strings.EqualFold(area, e.Area)) && (kind == "" || strings.EqualFold(kind, e.Kind)) &&
			!slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, strings.ToLower(w)) }) {
			found = append(found, e)
		}
	}
	return found
}

// Values returns the different values of a field, for example all areas.
func (l List) Values(field func(Entry) string) []string {
	var values []string
	for _, e := range l.Repositories {
		values = append(values, field(e))
	}
	slices.Sort(values)
	return slices.Compact(values)
}

// Source gets the newest list: from GitHub, from a copy on disk that is not
// older than MaxAge, or from the program itself.
type Source struct {
	URL    string
	Cache  string // file; empty means that nothing is stored
	MaxAge time.Duration
	Client *http.Client
}

// Mode says how Load treats the network.
type Mode int

const (
	Normal  Mode = iota // ask GitHub when the copy on disk is old
	Offline             // never ask
	Refresh             // always ask
)

// Load always returns a list, together with its text. The error says why the
// list is not a fresh one; it is nil when nobody has to worry.
func (s Source) Load(ctx context.Context, mode Mode) (List, []byte, error) {
	data := BuiltIn
	list, err := Parse(BuiltIn)
	if err != nil {
		panic("the built-in list is broken: " + err.Error()) // a test makes sure that it is not
	}
	age := s.MaxAge
	if s.Cache != "" {
		if cached, err := os.ReadFile(s.Cache); err == nil {
			// The copy may be older than the program, after an update of the program.
			if l, err := Parse(cached); err == nil && l.Updated >= list.Updated {
				data, list = cached, l
				if info, err := os.Stat(s.Cache); err == nil {
					age = time.Since(info.ModTime())
				}
			}
		}
	}
	// A time in the future comes from a wrong clock and says nothing about the age.
	if mode == Offline || mode == Normal && age >= 0 && age < s.MaxAge {
		return list, data, nil
	}

	fresh, err := s.download(ctx)
	if err != nil {
		return list, data, err
	}
	l, err := Parse(fresh)
	if err != nil {
		return list, data, fmt.Errorf("the list on GitHub cannot be read: %w", err)
	}
	s.store(fresh)
	return l, fresh, nil
}

func (s Source) download(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := get(ctx, s.Client, s.URL)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err == nil && len(data) > limit {
		err = errors.New("the list on GitHub is too long")
	}
	return data, err
}

// store writes the copy in one step, so that another oak never reads half of
// it. Without a copy the next call asks GitHub again, which is no reason to fail.
func (s Source) store(data []byte) {
	if s.Cache == "" || os.MkdirAll(filepath.Dir(s.Cache), 0o755) != nil {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(s.Cache), "repos-*.tmp")
	if err != nil {
		return
	}
	_, err = file.Write(data)
	if errors.Join(err, file.Close()) != nil || os.Rename(file.Name(), s.Cache) != nil {
		os.Remove(file.Name())
	}
}
