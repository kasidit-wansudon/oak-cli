package catalog

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The rules of repos.json. The repository oakstack has the same ones in
// collection.py; testdata/cases.json comes from there and is run against both.
var (
	areas  = []string{"Go", "Laravel", "Vue", "React", "React Native", "Flutter", "iOS", "Android", "AI", "Operations", "Web"}
	kinds  = []string{"library", "command", "service", "app", "templates"}
	states = []string{"works", "in work"}
	keys   = []string{"name", "area", "kind", "what", "state", "checked", "limits"}

	validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	sentence  = regexp.MustCompile(`^[A-Z].*[^.!?]\.$`)
	twoOfThem = regexp.MustCompile(`[.!?] `)
	stale     = regexp.MustCompile(`(?i)[0-9] ?%|[0-9] (percent|tests?|stars?|downloads?)\b`)
)

// Problems returns everything that is wrong with the text of a repos.json.
func Problems(data []byte) []string {
	var anything any
	if json.Unmarshal(data, &anything) != nil {
		return []string{"the file is not valid JSON"}
	}
	top, _ := anything.(map[string]any)
	updated, hasUpdated := top["updated"]
	repositories, hasRepositories := top["repositories"]
	if !hasUpdated || !hasRepositories || len(top) != 2 {
		return []string{"the file must have exactly the keys updated and repositories"}
	}
	var found []string
	date, _ := updated.(string)
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		found = append(found, "updated must be a date like 2026-12-25")
	}
	entries, _ := repositories.([]any)
	if len(entries) == 0 {
		return append(found, "repositories must be a list with at least one entry")
	}

	seen, before := map[string]bool{}, ""
	for i, one := range entries {
		entry, ok := texts(one)
		if !ok {
			found = append(found, fmt.Sprintf("entry %d: must have exactly the keys %s, all of them texts", i+1, strings.Join(keys, ", ")))
			continue
		}
		name := entry["name"]
		if !validName.MatchString(name) {
			found = append(found, fmt.Sprintf("entry %d: the name may have only small letters, digits and single hyphens", i+1))
			continue
		}
		for _, problem := range entryProblems(entry) {
			found = append(found, name+": "+problem)
		}
		if seen[name] {
			found = append(found, name+": is in the list twice")
		} else if name < before {
			found = append(found, name+": must stand before "+before)
		}
		seen[name] = true
		before = max(before, name)
	}
	return found
}

// texts returns the entry if it has the right keys and only texts in them.
func texts(one any) (map[string]string, bool) {
	object, _ := one.(map[string]any)
	entry := map[string]string{}
	for _, key := range keys {
		text, ok := object[key].(string)
		if !ok {
			return nil, false
		}
		entry[key] = text
	}
	return entry, len(object) == len(keys)
}

func entryProblems(entry map[string]string) []string {
	var found []string
	for _, field := range []struct {
		key     string
		allowed []string
	}{{"area", areas}, {"kind", kinds}, {"state", states}} {
		if !slices.Contains(field.allowed, entry[field.key]) {
			found = append(found, field.key+" must be one of: "+strings.Join(field.allowed, ", "))
		}
	}
	for _, field := range []struct {
		key     string
		longest int
	}{{"what", 110}, {"checked", 120}, {"limits", 120}} {
		value := entry[field.key]
		if field.key == "limits" && value == "" {
			continue
		}
		switch length := utf8.RuneCountInString(value); {
		case length < 1 || length > field.longest:
			found = append(found, fmt.Sprintf("%s must have 1 to %d characters", field.key, field.longest))
		case strings.ContainsAny(value, "|<>`") || strings.ContainsFunc(value, unicode.IsControl):
			found = append(found, field.key+" has a character that breaks a table: a line break, |, <, > or `")
		case !sentence.MatchString(value) || twoOfThem.MatchString(value):
			found = append(found, field.key+" must be one sentence, from a capital letter to a full stop")
		case stale.MatchString(value):
			found = append(found, field.key+" has a number that will soon be wrong: a percentage or a count of tests, stars or downloads")
		}
	}
	return found
}
