package patch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pathTransitionPlan removes only manifest-authorized files and directories
// that must become files. It is also used in reverse for compensation.
type pathTransitionPlan struct {
	files []string
	dirs  []string
}

func planPathTransitions(root *os.Root, files []PatchFile, reverse bool) (pathTransitionPlan, error) {
	var plan pathTransitionPlan
	if err := checkPortablePathAliases(root, files); err != nil {
		return plan, err
	}
	deleted := map[string]bool{}
	var added []string
	for _, file := range files {
		status := file.Status
		if reverse {
			if status == "A" {
				status = "D"
			} else if status == "D" {
				status = "A"
			}
		}
		switch status {
		case "D":
			deleted[file.Path] = true
			plan.files = append(plan.files, filepath.FromSlash(file.Path))
		case "A":
			added = append(added, file.Path)
		}
	}
	for _, name := range added {
		// A deleted ancestor file can become a directory. Inspect ancestors
		// first so ENOTDIR cannot be mistaken for an arbitrary missing file.
		parts := strings.Split(name, "/")
		blocked := false
		for i := 1; i < len(parts); i++ {
			parent := strings.Join(parts[:i], "/")
			info, err := root.Lstat(filepath.FromSlash(parent))
			if os.IsNotExist(err) {
				blocked = true
				break
			}
			if err != nil {
				return plan, err
			}
			if info.IsDir() {
				continue
			}
			if !info.Mode().IsRegular() || !deleted[parent] {
				return plan, fmt.Errorf("unapproved parent conflict: %q", parent)
			}
			blocked = true
			break
		}
		if blocked {
			continue
		}
		info, err := root.Lstat(filepath.FromSlash(name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return plan, err
		}
		if !info.IsDir() {
			return plan, fmt.Errorf("added file already exists: %q", name)
		}
		// Never RemoveAll. Every leaf must be a declared deletion; even
		// unknown empty directories are rejected rather than silently lost.
		var directories []string
		occupied := map[string]bool{}
		count := 0
		err = fs.WalkDir(root.FS(), name, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			count++
			if count > maxBackupSnapshotFiles {
				return fmt.Errorf("transition entry limit exceeded")
			}
			if entry.IsDir() {
				directories = append(directories, p)
				return nil
			}
			if !entry.Type().IsRegular() || !deleted[p] {
				return fmt.Errorf("untracked or protected transition entry: %q", p)
			}
			for parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(p))); parent != "."; parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent))) {
				occupied[parent] = true
				if parent == name {
					break
				}
			}
			return nil
		})
		if err != nil {
			return plan, err
		}
		for _, directory := range directories {
			if !occupied[directory] {
				return plan, fmt.Errorf("untracked empty transition directory: %q", directory)
			}
			plan.dirs = append(plan.dirs, filepath.FromSlash(directory))
		}
	}
	sort.Slice(plan.dirs, func(i, j int) bool { return len(plan.dirs[i]) > len(plan.dirs[j]) })
	return plan, nil
}

func (p pathTransitionPlan) remove(root *os.Root) error {
	for _, path := range p.files {
		if err := root.Remove(path); err != nil {
			return fmt.Errorf("delete %q: %w", path, err)
		}
	}
	for _, path := range p.dirs {
		if err := root.Remove(path); err != nil {
			return fmt.Errorf("remove empty transition directory %q: %w", path, err)
		}
	}
	return nil
}

// syncRemovedPathParents makes transition deletions durable without assuming
// that every removed path's original parent still exists. Directory-to-file
// transitions can remove the whole parent chain, so sync the nearest retained
// directory and all of its ancestors instead.
func syncRemovedPathParents(root *os.Root, paths []string) error {
	synced := map[string]bool{}
	for _, name := range paths {
		parent := filepath.Dir(name)
		for {
			info, err := root.Lstat(parent)
			if err == nil {
				if !info.IsDir() {
					return fmt.Errorf("transition parent is not a directory: %q", parent)
				}
				break
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("inspect transition parent %q: %w", parent, err)
			}
			next := filepath.Dir(parent)
			if next == parent {
				parent = "."
				break
			}
			parent = next
		}
		if synced[parent] {
			continue
		}
		if err := syncRootAncestors(root, parent); err != nil {
			return err
		}
		synced[parent] = true
	}
	return nil
}

// Validate that each side of the diff describes a possible file tree.
func validateManifestPathTrees(files []PatchFile) error {
	source, target := map[string]bool{}, map[string]bool{}
	for _, file := range files {
		name := strings.ToLower(file.Path)
		if file.Status != "A" {
			source[name] = true
		}
		if file.Status != "D" {
			target[name] = true
		}
	}
	for _, tree := range []map[string]bool{source, target} {
		for name := range tree {
			for i := strings.LastIndex(name, "/"); i >= 0; i = strings.LastIndex(name, "/") {
				name = name[:i]
				if tree[name] {
					return fmt.Errorf("conflicting parent file %q", name)
				}
			}
		}
	}
	return nil
}

// The manifest is portable across filesystems. Refuse an existing sibling
// whose actual spelling differs only by case instead of silently mutating an
// alias (Windows) or creating a second ambiguous tree (Linux).
func checkPortablePathAliases(root *os.Root, files []PatchFile) error {
	type child struct {
		name      string
		directory bool
	}
	cache := map[string]map[string]child{}
	for _, file := range files {
		parent := "."
		for _, part := range strings.Split(file.Path, "/") {
			children, ok := cache[parent]
			if !ok {
				entries, err := fs.ReadDir(root.FS(), parent)
				if err != nil {
					return err
				}
				if len(entries) > maxBackupSnapshotFiles {
					return fmt.Errorf("directory entry limit exceeded")
				}
				children = map[string]child{}
				for _, entry := range entries {
					key := strings.ToLower(entry.Name())
					if _, exists := children[key]; exists {
						return fmt.Errorf("case-colliding existing directory entries in %q", parent)
					}
					children[key] = child{name: entry.Name(), directory: entry.IsDir()}
				}
				cache[parent] = children
			}
			actual, exists := children[strings.ToLower(part)]
			if !exists {
				break
			}
			if actual.name != part {
				return fmt.Errorf("existing path case collision: %q and %q", actual.name, part)
			}
			if !actual.directory {
				break
			}
			parent = filepath.ToSlash(filepath.Join(filepath.FromSlash(parent), part))
		}
	}
	return nil
}
