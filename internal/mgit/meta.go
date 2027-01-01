package mgit

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type meta struct {
	Owner   string            `json:"owner"`
	Repo    string            `json:"repo"`
	Branch  string            `json:"branch"`
	BaseSHA *string           `json:"base_sha"`
	Files   map[string]string `json:"files"`
	// Modes records the git mode (100644/100755/...) of every file
	// in Files at the base commit, so a mode-only change (chmod +x)
	// is visible to status/diff/push/pull. Nil in checkouts written
	// by older mgit versions: base modes are then unknown and mode
	// differences are not reported until the next push/pull/clone
	// records them.
	Modes map[string]string `json:"modes,omitempty"`
}

// baseMode returns the recorded base mode for path, defaulting to
// 100644. Only meaningful when m.Modes != nil.
func (m *meta) baseMode(path string) string {
	if mode := m.Modes[path]; mode != "" {
		return mode
	}
	return "100644"
}

func (m *meta) baseShort() string {
	if m.BaseSHA == nil || *m.BaseSHA == "" {
		return "empty"
	}
	return short(*m.BaseSHA)
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// parseMeta decodes .mgit.json contents.
func parseMeta(data []byte) (*meta, error) {
	var m meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	return &m, nil
}

// marshalMeta encodes .mgit.json contents. Sorted map keys and a
// 2-space indent match the Python version's format; struct field
// order differs from Python's sort_keys but the file stays
// compatible both ways.
func marshalMeta(m *meta) ([]byte, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func loadMeta(dir string) *meta {
	data, err := os.ReadFile(filepath.Join(dir, metaName))
	if err != nil {
		fatal("no %s in %s - clone or init first", metaName, dir)
	}
	m, err := parseMeta(data)
	if err != nil {
		fatal("invalid %s in %s: %v", metaName, dir, err)
	}
	return m
}

func saveMeta(dir string, m *meta) {
	data, err := marshalMeta(m)
	if err != nil {
		fatal("save meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, metaName), data, 0o644); err != nil {
		fatal("save meta: %v", err)
	}
}
