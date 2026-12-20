package cli

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/keelwright-hq/synapse/internal/index"
)

// indexStatsFile records the last index run of one graph beside it, so
// `feedback coverage` can report files that failed to parse and languages
// with no parser without indexing again.
const indexStatsFile = "index-stats.json"

// savedIndexStats is the content of indexStatsFile.
type savedIndexStats struct {
	Repo  string      `json:"repo"`
	Root  string      `json:"root"`
	Stats index.Stats `json:"stats"`
}

// saveIndexStats writes indexStatsFile under dir. A failure is not an index
// failure: only the coverage report loses its error section.
func saveIndexStats(dir, repo, root string, stats index.Stats) {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	data, err := json.MarshalIndent(savedIndexStats{Repo: repo, Root: root, Stats: stats}, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, indexStatsFile), append(data, '\n'), 0o644)
}

// loadIndexStats reads indexStatsFile under dir (ok false when missing).
func loadIndexStats(dir string) (savedIndexStats, bool) {
	data, err := os.ReadFile(filepath.Join(dir, indexStatsFile))
	if err != nil {
		return savedIndexStats{}, false
	}
	var s savedIndexStats
	if json.Unmarshal(data, &s) != nil {
		return savedIndexStats{}, false
	}
	return s, true
}
