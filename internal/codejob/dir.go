package codejob

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// suggested is how many projects an error about a folder names at most.
const suggested = 5

// Dir finds the repository a job's dir means, for Start and the code_job tool. Input: an absolute path, "~", a path from the home folder in any letter case, or the name of a project in Projects. Output: the absolute folder, or an ErrBadRequest that names the projects it could be.
func (r *Runner) Dir(ctx context.Context, dir string) (string, error) {
	home, _ := os.UserHomeDir()
	top := func(folder string) string {
		out, err := git(ctx, folder, "rev-parse", "--show-toplevel")
		repo := filepath.FromSlash(out)
		if err != nil || repo == home {
			return "" // A home folder that is itself a repository is no project.
		}
		return repo
	}
	// A review starts from a copy June keeps with her jobs, which she names by its full path.
	if filepath.IsAbs(dir) && top(dir) != "" {
		return dir, nil
	}
	mine := func(repo string) bool { return strings.HasPrefix(repo, r.dir+string(filepath.Separator)) }
	var known []string
	if r.Projects != nil {
		for _, p := range r.Projects() {
			if repo := top(p); repo != "" && !slices.Contains(known, repo) && !mine(repo) {
				known = append(known, repo)
			}
		}
	}
	var found []string
	add := func(repo string) {
		if repo != "" && !slices.Contains(found, repo) && !mine(repo) {
			found = append(found, repo)
		}
	}
	rel, tilde := strings.CutPrefix(dir, "~")
	tilde = tilde && (rel == "" || os.IsPathSeparator(rel[0]))
	switch {
	case filepath.IsAbs(dir):
	case tilde:
		rel = filepath.Clean("." + rel)
	default:
		rel = filepath.Clean(dir)
		for _, repo := range known {
			if strings.EqualFold(filepath.Base(repo), dir) {
				add(repo)
			}
		}
	}
	// "." alone is refused, because it would mean the daemon's own folder or the whole home folder.
	if home != "" && !filepath.IsAbs(dir) && filepath.IsLocal(rel) && (tilde || rel != ".") {
		for _, folder := range folders(home, rel) {
			add(top(folder))
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return "", fmt.Errorf("%w: %q could be any of these, so ask them which: %s", ErrBadRequest, dir, strings.Join(found[:min(len(found), suggested)], ", "))
	}
	// Projects whose name is like the one asked for go first.
	like := func(repo string) int {
		if strings.Contains(strings.ToLower(filepath.Base(repo)), strings.ToLower(filepath.Base(dir))) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(known, func(a, b string) int { return like(a) - like(b) })
	hint := ""
	if len(known) > 0 {
		hint = "; projects it could be: " + strings.Join(known[:min(len(known), suggested)], ", ")
	}
	return "", fmt.Errorf("%w: %q is not a git repository%s", ErrBadRequest, dir, hint)
}

// folders follows a relative path down from base without regard to letter case, where an exact name wins. Output: every folder it can mean.
func folders(base, rel string) []string {
	at := []string{base}
	if rel == "." {
		return at
	}
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		var next []string
		for _, folder := range at {
			entries, _ := os.ReadDir(folder)
			var same []string
			for _, e := range entries {
				if e.Name() == name {
					same = []string{filepath.Join(folder, name)}
					break
				}
				if strings.EqualFold(e.Name(), name) {
					same = append(same, filepath.Join(folder, e.Name()))
				}
			}
			next = append(next, same...)
		}
		at = next
	}
	return at
}
