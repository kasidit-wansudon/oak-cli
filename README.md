# oak-cli

`oak` finds the repositories of the [OakStack](https://github.com/kasidit-wansudon/oakstack) collection and starts new
projects from them. The collection is a set of small building blocks: Go libraries, Laravel packages, Vue and React
components, mobile kits, tools for servers. One Go program, standard library only.

## Install

Go 1.24 or newer.

```bash
go install github.com/kasidit-wansudon/oak-cli/cmd/oak@latest
```

## Find something

```console
$ oak search mysql schema
mysql-schema-diff (Operations, command)
    Compares the structure of two MySQL databases and writes the SQL that makes the second like the first.

$ oak list -area react
react-dashboard-kit (React, templates)
    Admin site to start from in React 19: a session that survives several tabs, a users table and a chart.
react-kanban-board (React, library)
    Kanban board for React 18 and 19: mouse, touch and keyboard, WIP limits, saving in the background.

$ oak show deploy-kit
Name     deploy-kit
Area     Operations
Kind     command
What     Deploys a git branch to your servers over ssh and takes it back when a health check fails.
State    works
Checked  Go tests that run the real scripts with git and a local ssh server.
Limits   Not yet run on a Linux server; no containers and no Windows.
Page     https://github.com/kasidit-wansudon/deploy-kit
```

`oak open deploy-kit` opens that page in the browser. The kinds are library, command, service, app and templates;
`oak help` lists all commands.

`oak` does not deploy, migrate or rotate anything itself. Tools of the collection do, and it finds them:
`oak search deploy`, `oak search migrations`, `oak search secret`, `oak search backup`.

## Start a project

```console
$ oak new laravel-api-scaffold my-api
Copied laravel-api-scaffold into my-api, files: 75. The steps are in its README.md.
Keep the file LICENSE, it is the condition for using the code.
```

This is the newest state of the default branch without the git history. The folder must not exist yet: `oak` never
writes into one that does, and a copy that fails or is interrupted leaves nothing behind. Names inside the files, such
as the module path in `go.mod`, stay as they are; change them yourself.

## Check the list

```bash
oak check                 # the list on GitHub
oak check repos.json      # a file of yours
```

This applies the rules of the list, then asks GitHub whether every repository is public and has a `README.md` and, if
it is said to work, a `LICENSE`. No login is needed, but GitHub limits how often a network may ask in an hour. The exit
code is 1 for a problem and 2 when GitHub gave no answer.

## Where the list comes from

From [repos.json](https://github.com/kasidit-wansudon/oakstack/blob/main/repos.json) in the repository oakstack. A copy
stays on disk for a day (in `~/Library/Caches/oak-cli` on macOS, `~/.cache/oak-cli` on Linux). `-refresh` fetches it
again, `-offline` asks nobody. Without a network and without a copy, `oak` uses the list it was built with.

## Limits

- It knows this one collection. There is no setting for another account.
- Symbolic links in a repository are left out of a copy, with a note. No repository of the collection has one today.
- Used on macOS. For Linux and Windows it has only been compiled.

## Tests

```bash
go test -race ./...
```

They use a local server in place of GitHub, with broken archives, missing answers and an interrupted download. The
rules of the list exist twice, here in Go and as a Python script in oakstack;
[cases.json](internal/catalog/testdata/cases.json) is a copy of the cases there, and both have to give the same answers.

To update the built-in list:

```bash
curl -fsSL -o internal/catalog/repos.json https://raw.githubusercontent.com/kasidit-wansudon/oakstack/HEAD/repos.json
```

MIT, see [LICENSE](LICENSE).
