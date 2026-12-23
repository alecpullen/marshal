package app

import (
	"path/filepath"
)

// PlanningProject is one project a thread may read.
type PlanningProject struct {
	Name string // the folder's name, made unique with -2, -3…
	Root string
}

// planningProjects names the session's additional directories, in their order.
func planningProjects(roots []string) []PlanningProject {
	if len(roots) == 0 {
		return nil
	}
	used := map[string]int{}
	out := make([]PlanningProject, 0, len(roots))
	for _, root := range roots {
		root = filepath.Clean(root)
		name := filepath.Base(root)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = "project"
		}
		used[name]++
		if used[name] > 1 {
			name = name + "-" + itoa(used[name])
		}
		out = append(out, PlanningProject{Name: name, Root: root})
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
