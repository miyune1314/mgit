package mgit

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Structured output for scripts and agents: every command accepts
// --json (or "json": true in the config file, overridable with
// --no-json) and then prints exactly one JSON object to stdout.
// Errors still go to stderr, as {"error": "..."} in JSON mode, so
// stdout stays machine-parseable either way.
var (
	jsonOut bool
	stdout  io.Writer = os.Stdout
	stderr  io.Writer = os.Stderr
)

// emit prints v as the command's JSON result and reports whether
// JSON mode handled the output (text printing should be skipped).
func emit(v map[string]any) bool {
	if !jsonOut {
		return false
	}
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(stderr, err)
		os.Exit(1)
	}
	fmt.Fprintln(stdout, string(data))
	return true
}

// strs normalizes a nil slice to [] so JSON fields are always arrays.
func strs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// num extracts an integer from a decoded JSON number.
func num(v any) int64 {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	return 0
}

// baseSHAValue returns the base SHA for JSON output, nil when empty.
func baseSHAValue(m *meta) any {
	if m.BaseSHA == nil || *m.BaseSHA == "" {
		return nil
	}
	return *m.BaseSHA
}
