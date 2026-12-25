package catalog

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// GitHub answers questions about repositories. It is used without a login.
type GitHub struct {
	API     string // https://api.github.com
	Raw     string // https://raw.githubusercontent.com
	Archive string // https://codeload.github.com
	Client  *http.Client
}

// errMissing is the answer 404. Everything else that is not 200 means that the
// question was not answered.
var errMissing = errors.New("not there")

func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	return ask(ctx, client, http.MethodGet, url)
}

func ask(ctx context.Context, client *http.Client, method, url string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "oak-cli")
	answer, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if answer.StatusCode == http.StatusOK {
		return answer.Body, nil
	}
	answer.Body.Close()
	switch answer.StatusCode {
	case http.StatusNotFound:
		return nil, fmt.Errorf("%s is %w", url, errMissing)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, fmt.Errorf("%s: %s, probably too many questions in this hour", url, answer.Status)
	}
	return nil, fmt.Errorf("%s: %s", url, answer.Status)
}

// Problems asks about every entry: is there a public repository with this name,
// a README, and a licence if it is said to work? The error means that nothing is
// known, not that something is wrong.
func (g GitHub) Problems(ctx context.Context, entries []Entry) ([]string, error) {
	public, err := g.public(ctx)
	if err != nil {
		return nil, err
	}
	var found []string
	var here []Entry
	for _, e := range entries {
		if public[e.Name] {
			here = append(here, e)
		} else {
			found = append(found, e.Name+": there is no public repository with this name")
		}
	}

	missing, errs := make([][]string, len(here)), make([]error, len(here))
	var wait sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, e := range here {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			missing[i], errs[i] = g.missingFiles(ctx, e)
		}()
	}
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, m := range missing {
		found = append(found, m...)
	}
	return found, nil
}

func (g GitHub) missingFiles(ctx context.Context, e Entry) ([]string, error) {
	files := []string{"README.md"}
	if e.Works() {
		files = append(files, "LICENSE")
	}
	var missing []string
	for _, file := range files {
		body, err := ask(ctx, g.Client, http.MethodHead, fmt.Sprintf("%s/%s/%s/HEAD/%s", g.Raw, Owner, e.Name, file))
		switch {
		case errors.Is(err, errMissing):
			missing = append(missing, fmt.Sprintf("%s: has no file %s", e.Name, file))
		case err != nil:
			return nil, err
		default:
			body.Close()
		}
	}
	return missing, nil
}

// public reads one list instead of asking once per repository, because without
// a login GitHub answers only 60 questions an hour.
func (g GitHub) public(ctx context.Context) (map[string]bool, error) {
	names := map[string]bool{}
	for page := 1; ; page++ {
		body, err := get(ctx, g.Client, fmt.Sprintf("%s/users/%s/repos?per_page=100&page=%d", g.API, Owner, page))
		if err != nil {
			return nil, err
		}
		var batch []struct{ Name string }
		err = json.NewDecoder(body).Decode(&batch)
		body.Close()
		if err != nil {
			return nil, fmt.Errorf("GitHub sent something that is not a list of repositories: %w", err)
		}
		for _, repository := range batch {
			names[repository.Name] = true
		}
		if len(batch) < 100 {
			return names, nil
		}
	}
}

// Copied says what Copy has written.
type Copied struct {
	Files   int
	Licence bool
	Links   []string // symbolic links, which are left out
}

const maxCopy = 500 << 20 // bytes; far more than any repository of the collection has

// Copy writes the newest files of a repository, without its history, into a
// folder that does not exist yet. If it fails, the folder is gone again.
func (g GitHub) Copy(ctx context.Context, name, folder string) (result Copied, err error) {
	if _, err := os.Lstat(folder); err == nil {
		return result, fmt.Errorf("%s exists already, nothing was written", folder)
	}
	body, err := get(ctx, g.Client, fmt.Sprintf("%s/%s/%s/tar.gz/HEAD", g.Archive, Owner, name))
	if err != nil {
		return result, err
	}
	defer body.Close()

	// Mkdir fails if somebody else was faster, so whatever is removed below is ours.
	if err := os.Mkdir(folder, 0o755); err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(folder))
		}
	}()
	return unpack(body, folder)
}

func unpack(archive io.Reader, folder string) (result Copied, err error) {
	unzipped, err := gzip.NewReader(archive)
	if err != nil {
		return result, err
	}
	files := tar.NewReader(unzipped)
	for left := int64(maxCopy); ; {
		header, err := files.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return result, err
		}
		// GitHub puts everything into one folder, <name>-HEAD.
		_, name, _ := strings.Cut(header.Name, "/")
		if name == "" || header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return result, fmt.Errorf("the archive has a file outside its folder: %q", header.Name)
		}
		target := filepath.Join(folder, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return result, err
			}
		case tar.TypeSymlink, tar.TypeLink:
			// Never written, so no later file can be sent through a link to another place.
			result.Links = append(result.Links, name)
		case tar.TypeReg:
			if left -= header.Size; left < 0 {
				return result, errors.New("the archive is too large")
			}
			if err := write(target, files, header.FileInfo().Mode()); err != nil {
				return result, err
			}
			result.Files++
			result.Licence = result.Licence || name == "LICENSE"
		default:
			return result, fmt.Errorf("the archive has something that is not a file: %q", header.Name)
		}
	}
	if result.Files == 0 {
		return result, errors.New("the archive is empty")
	}
	// Read to the end: only then the checksum is compared.
	_, err = io.Copy(io.Discard, unzipped)
	return result, err
}

func write(target string, content io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	permission := fs.FileMode(0o644)
	if mode&0o100 != 0 {
		permission = 0o755
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permission)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return errors.Join(err, file.Close())
}
