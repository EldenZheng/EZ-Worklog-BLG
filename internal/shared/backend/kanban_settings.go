package backend

import (
	"fmt"
	"net/url"
	"strings"
)

type KanbanSource struct {
	URL    string `json:"url"`
	Filter string `json:"filter"`
}

func KanbanSources(cfg Config) []KanbanSource {
	if cfg.KanbanBoards != nil {
		return cfg.KanbanBoards
	}
	var out []KanbanSource
	for _, u := range ProjectURLs(cfg) {
		out = append(out, KanbanSource{URL: u, Filter: SprintProjectFilter})
	}
	return out
}

// DefaultKanbanNextSprints and MaxKanbanNextSprints bound how many sprints
// after the current one Kanban's sidebar lists before Show More.
const (
	DefaultKanbanNextSprints = 6
	MaxKanbanNextSprints     = 52
)

// KanbanNextSprints is how many sprints after the current one Kanban's
// sidebar lists before Show More.
func KanbanNextSprints(cfg Config) int {
	if cfg.KanbanNextSprints < 1 {
		return DefaultKanbanNextSprints
	}
	return min(cfg.KanbanNextSprints, MaxKanbanNextSprints)
}

func ValidateKanbanSources(sources []KanbanSource) error {
	for i, s := range sources {
		u, e := url.Parse(s.URL)
		_, err := ParseProjectRef(s.URL)
		if e != nil || err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
			return fmt.Errorf("Kanban board %d: enter a GitHub project URL", i+1)
		}
		for j := 0; j < i; j++ {
			if SameSprintProject(s.URL, sources[j].URL) {
				return fmt.Errorf("Kanban board %d duplicates another project", i+1)
			}
		}
	}
	return nil
}
