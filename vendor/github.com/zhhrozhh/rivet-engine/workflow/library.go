// Package workflow reads Plexum workflow definitions from a plugin filesystem.
package workflow

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// ReadLibrary uses the directory name as the canonical ID for nested flow.md
// files. Nested definitions take precedence over legacy flat Markdown files.
func ReadLibrary(fsys fs.FS, dir string) ([]*Workflow, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			file := path.Join(dir, name, "flow.md")
			if _, err := fs.Stat(fsys, file); err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					return nil, err
				}
				continue
			}
			paths[name] = file
		} else if strings.HasSuffix(name, ".md") {
			id := strings.TrimSuffix(name, ".md")
			if _, ok := paths[id]; !ok {
				paths[id] = path.Join(dir, name)
			}
		}
	}
	var ids []string
	for id := range paths {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var docs []*Workflow
	for _, id := range ids {
		b, err := fs.ReadFile(fsys, paths[id])
		if err != nil {
			return nil, err
		}
		w, err := Parse(id, b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", paths[id], err)
		}
		w.Name = id
		if err = w.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", paths[id], err)
		}
		docs = append(docs, w)
	}
	return docs, nil
}
func (w *Workflow) validate() error {
	if len(w.Parsed.Steps) == 0 {
		return fmt.Errorf("missing numbered Procedure steps")
	}
	ids := map[string]bool{}
	for _, s := range w.Parsed.Steps {
		if ids[s.ID] {
			return fmt.Errorf("duplicate step %s", s.ID)
		}
		ids[s.ID] = true
	}
	for _, r := range w.Parsed.Rules {
		if !ids[r.From] || !ids[r.To] {
			return fmt.Errorf("undefined Rule endpoint %s -> %s", r.From, r.To)
		}
	}
	for _, s := range w.Parsed.Steps {
		if a := s.Auto; a != nil {
			if a.ParseError != "" {
				return fmt.Errorf("step %s: %s", s.ID, a.ParseError)
			}
			targets := []string{a.Default, a.Err}
			for _, p := range a.Paths {
				for _, c := range p.Cases {
					targets = append(targets, c.Target)
				}
			}
			for _, id := range targets {
				if id != "" && id != "-1" && id != "-2" && id != "-3" && !ids[id] {
					return fmt.Errorf("step %s: undefined auto target %s", s.ID, id)
				}
			}
		}
	}
	return nil
}
