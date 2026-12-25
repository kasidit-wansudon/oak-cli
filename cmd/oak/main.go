// Command oak finds the repositories of the OakStack collection and starts new
// projects from them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/kasidit-wansudon/oak-cli/internal/catalog"
)

const usage = `oak finds the repositories of the OakStack collection and starts new projects from them.

  oak list                      all repositories
  oak search WORD...            those that contain all the words
  oak show NAME                 everything the list says about one
  oak open NAME                 its page in the browser
  oak new NAME [FOLDER]         copy its files, without the git history, into a new folder
  oak check [FILE]              check the list, or a repos.json of yours, and ask GitHub about each entry
  oak version

  -area AREA, -kind KIND        for list and search, for example: oak list -area go -kind library
  -offline                      do not use the network (not for new)
  -refresh                      ask GitHub for the list, even if the copy on disk is from today

The list comes from https://github.com/kasidit-wansudon/oakstack
`

// Exit codes: 1 is a "no" (nothing found, a problem, a failure), 2 means that the
// question was wrong or that check got no answer from GitHub.
const (
	ok     = 0
	no     = 1
	failed = 2
)

// program holds what the tests replace.
type program struct {
	out, err io.Writer
	source   catalog.Source
	github   catalog.GitHub
	browser  func(url string) error
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 20 * time.Second
	client := &http.Client{Transport: transport}

	cache := ""
	if folder, err := os.UserCacheDir(); err == nil {
		cache = filepath.Join(folder, "oak-cli", "repos.json")
	}
	p := program{
		out: os.Stdout,
		err: os.Stderr,
		source: catalog.Source{
			URL:    "https://raw.githubusercontent.com/" + catalog.Owner + "/oakstack/HEAD/repos.json",
			Cache:  cache,
			MaxAge: 24 * time.Hour,
			Client: client,
		},
		github: catalog.GitHub{
			API:     "https://api.github.com",
			Raw:     "https://raw.githubusercontent.com",
			Archive: "https://codeload.github.com",
			Client:  client,
		},
		browser: openBrowser,
	}
	code := p.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

type options struct {
	area, kind       string
	offline, refresh bool
}

func (p program) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(p.err, usage)
		return failed
	}
	command, args := args[0], args[1:]
	var opt options
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&opt.area, "area", "", "")
	flags.StringVar(&opt.kind, "kind", "", "")
	flags.BoolVar(&opt.offline, "offline", false, "")
	flags.BoolVar(&opt.refresh, "refresh", false, "")

	// Package flag stops at the first word; here options may stand anywhere.
	var words []string
	for {
		if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
			command = "help"
			break
		} else if err != nil {
			return p.wrong(err.Error())
		}
		if flags.NArg() == 0 {
			break
		}
		words = append(words, flags.Arg(0))
		args = flags.Args()[1:]
	}

	if opt.offline && opt.refresh {
		return p.wrong("-offline and -refresh exclude each other")
	}
	if command != "list" && command != "search" && opt.area+opt.kind != "" {
		return p.wrong("-area and -kind are for list and search")
	}
	count := func(least, most int) bool { return len(words) >= least && len(words) <= most }
	switch command {
	case "help", "-h", "-help", "--help":
		fmt.Fprint(p.out, usage)
		return ok
	case "version", "-version", "--version":
		fmt.Fprintln(p.out, "oak", version())
		return ok
	case "list":
		if !count(0, 0) {
			return p.wrong("list takes no words, did you mean: oak search " + strings.Join(words, " "))
		}
		return p.search(ctx, opt, nil)
	case "search":
		if len(words) == 0 {
			return p.wrong("search needs a word")
		}
		return p.search(ctx, opt, words)
	case "show":
		if !count(1, 1) {
			return p.wrong("show needs one name")
		}
		return p.show(ctx, opt, words[0])
	case "open":
		if !count(1, 1) {
			return p.wrong("open needs one name")
		}
		return p.open(ctx, opt, words[0])
	case "new":
		if !count(1, 2) {
			return p.wrong("new needs a name and, if you like, a folder")
		}
		if opt.offline {
			return p.wrong("new has to fetch the files, it does not work with -offline")
		}
		return p.new(ctx, opt, words)
	case "check":
		if !count(0, 1) {
			return p.wrong("check takes one file")
		}
		return p.check(ctx, opt, words)
	}
	return p.wrong(fmt.Sprintf("there is no command %q", command))
}

func (p program) wrong(message string) int {
	fmt.Fprintf(p.err, "oak: %s\nTry: oak help\n", message)
	return failed
}

func (p program) no(format string, values ...any) int {
	fmt.Fprintf(p.err, "oak: "+format+"\n", values...)
	return no
}

func (p program) load(ctx context.Context, opt options) (catalog.List, []byte) {
	mode := catalog.Normal
	if opt.offline {
		mode = catalog.Offline
	} else if opt.refresh {
		mode = catalog.Refresh
	}
	list, data, err := p.source.Load(ctx, mode)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(p.err, "oak: using the list of %s, a newer one could not be fetched: %v\n", list.Updated, err)
	}
	return list, data
}

func (p program) search(ctx context.Context, opt options, words []string) int {
	list, _ := p.load(ctx, opt)
	for _, field := range []struct {
		name, value string
		of          func(catalog.Entry) string
	}{
		{"area", opt.area, func(e catalog.Entry) string { return e.Area }},
		{"kind", opt.kind, func(e catalog.Entry) string { return e.Kind }},
	} {
		values := list.Values(field.of)
		if field.value != "" && !containsFold(values, field.value) {
			return p.wrong(fmt.Sprintf("there is no %s %q, only: %s", field.name, field.value, strings.Join(values, ", ")))
		}
	}
	found := list.Search(opt.area, opt.kind, words)
	if len(found) == 0 {
		return p.no("nothing found")
	}
	for _, e := range found {
		mark := ""
		if !e.Works() {
			mark = ", " + e.State
		}
		fmt.Fprintf(p.out, "%s (%s, %s%s)\n    %s\n", e.Name, e.Area, e.Kind, mark, e.What)
	}
	return ok
}

func containsFold(values []string, value string) bool {
	for _, v := range values {
		if strings.EqualFold(v, value) {
			return true
		}
	}
	return false
}

// find also explains what to do when the name is not in the list.
func (p program) find(ctx context.Context, opt options, name string) (catalog.Entry, bool) {
	list, _ := p.load(ctx, opt)
	e, found := list.Find(name)
	if found {
		return e, true
	}
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == ' ' })
	var similar []string
	for _, e := range list.Search("", "", words) {
		similar = append(similar, e.Name)
	}
	switch {
	case len(similar) == 0, len(words) == 0:
		p.no("there is no %q in the list, see: oak list", name)
	case len(similar) <= 5:
		p.no("there is no %q in the list, did you mean: %s", name, strings.Join(similar, ", "))
	default:
		p.no("there is no %q in the list, but %d entries mention it, see: oak search %s", name, len(similar), strings.Join(words, " "))
	}
	return e, false
}

func (p program) show(ctx context.Context, opt options, name string) int {
	e, found := p.find(ctx, opt, name)
	if !found {
		return no
	}
	for _, line := range [][2]string{
		{"Name", e.Name}, {"Area", e.Area}, {"Kind", e.Kind}, {"What", e.What}, {"State", e.State},
		{"Checked", e.Checked}, {"Limits", e.Limits}, {"Page", e.URL()},
	} {
		if line[1] != "" {
			fmt.Fprintf(p.out, "%-8s %s\n", line[0], line[1])
		}
	}
	return ok
}

func (p program) open(ctx context.Context, opt options, name string) int {
	e, found := p.find(ctx, opt, name)
	if !found {
		return no
	}
	fmt.Fprintln(p.out, e.URL())
	if err := p.browser(e.URL()); err != nil {
		return p.no("no browser could be started: %v", err)
	}
	return ok
}

func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Run()
	}
	return exec.Command("xdg-open", url).Run()
}

func (p program) new(ctx context.Context, opt options, words []string) int {
	e, found := p.find(ctx, opt, words[0])
	if !found {
		return no
	}
	folder := e.Name
	if len(words) == 2 {
		folder = words[1]
	}
	if folder == "" {
		return p.wrong("the name of the folder is empty")
	}
	copied, err := p.github.Copy(ctx, e.Name, folder)
	if err != nil {
		return p.no("%s was not copied: %v", e.Name, err)
	}
	fmt.Fprintf(p.out, "Copied %s into %s, files: %d. The steps are in its README.md.\n", e.Name, folder, copied.Files)
	if copied.Licence {
		fmt.Fprintln(p.out, "Keep the file LICENSE, it is the condition for using the code.")
	} else {
		fmt.Fprintf(p.err, "oak: it has no file LICENSE, so ask before you use the code: %s/issues\n", e.URL())
	}
	if !e.Works() {
		fmt.Fprintf(p.err, "oak: %s is still in work, expect it to be incomplete\n", e.Name)
	}
	if len(copied.Links) > 0 {
		fmt.Fprintf(p.err, "oak: symbolic links were left out: %s\n", strings.Join(copied.Links, ", "))
	}
	return ok
}

func (p program) check(ctx context.Context, opt options, files []string) int {
	var data []byte
	if len(files) == 1 {
		var err error
		if data, err = os.ReadFile(files[0]); err != nil {
			fmt.Fprintf(p.err, "oak: %v\n", err)
			return failed
		}
	} else {
		opt.refresh = !opt.offline
		_, data = p.load(ctx, opt)
	}
	problems := catalog.Problems(data)
	if len(problems) == 0 && !opt.offline {
		list, err := catalog.Parse(data)
		if err == nil {
			problems, err = p.github.Problems(ctx, list.Repositories)
		}
		if err != nil {
			fmt.Fprintf(p.err, "oak: GitHub could not be asked: %v\n", err)
			return failed
		}
	}
	for _, problem := range problems {
		fmt.Fprintln(p.out, problem)
	}
	if len(problems) > 0 {
		return no
	}
	fmt.Fprintln(p.out, "no problem found")
	return ok
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(unknown)"
}
