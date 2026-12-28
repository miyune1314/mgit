package mgit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Optional user config: $MGIT_CONFIG, else
// ~/.config/mgit/config.json. Everything in it is a default only --
// environment variables and flags win. Example:
//
//	{
//	  "author_name": "Your Name",
//	  "author_email": "you@example.com",
//	  "default_branch": "main",
//	  "json": false,
//	  "ignore_dirs": ["dist", "public"],
//	  "ignore_files": ["db.json"],
//	  "ignore_suffixes": [".log"],
//	  "signing_key": "~/.ssh/id_ed25519"
//	}
//
// ignore_* entries extend the built-in ignore lists, on top of the
// repo's .gitignore files (see gitignore.go). signing_key picks the
// SSH commit-signing key (see sign.go); "~/" expands to the home
// directory and "off" disables signing.
type fileConfig struct {
	AuthorName     string   `json:"author_name"`
	AuthorEmail    string   `json:"author_email"`
	DefaultBranch  string   `json:"default_branch"`
	JSON           *bool    `json:"json"`
	IgnoreDirs     []string `json:"ignore_dirs"`
	IgnoreFiles    []string `json:"ignore_files"`
	IgnoreSuffixes []string `json:"ignore_suffixes"`
	SigningKey     string   `json:"signing_key"`
}

var (
	cfg     fileConfig
	cfgPath string
)

func configPath() string {
	if p := os.Getenv("MGIT_CONFIG"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "mgit", "config.json")
}

func parseConfig(data []byte) (fileConfig, error) {
	var c fileConfig
	if err := json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	return c, nil
}

// applyConfig folds config defaults into the globals. Env vars were
// already read into authorName/authorEmail at init; only fill them
// from config when the env did not set them.
func applyConfig(c fileConfig) {
	if os.Getenv("MGIT_AUTHOR_NAME") == "" && c.AuthorName != "" {
		authorName = c.AuthorName
	}
	if os.Getenv("MGIT_AUTHOR_EMAIL") == "" && c.AuthorEmail != "" {
		authorEmail = c.AuthorEmail
	}
	if c.JSON != nil && *c.JSON {
		jsonOut = true
	}
	for _, d := range c.IgnoreDirs {
		ignoreDirs[d] = true
	}
	for _, f := range c.IgnoreFiles {
		ignoreFiles[f] = true
	}
	ignoreSuffixes = append(ignoreSuffixes, c.IgnoreSuffixes...)
}

func loadConfig() {
	cfgPath = configPath()
	if cfgPath == "" {
		return
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		fatal("read config %s: %v", cfgPath, err)
	}
	parsed, err := parseConfig(data)
	if err != nil {
		fatal("invalid config %s: %v", cfgPath, err)
	}
	cfg = parsed
	applyConfig(cfg)
}

// configDefaultBranch is the branch assumed by init / pr create when
// none is given: config value, else "main".
func configDefaultBranch() string {
	if cfg.DefaultBranch != "" {
		return cfg.DefaultBranch
	}
	return "main"
}

func cmdConfig() {
	if emit(map[string]any{
		"path":            cfgPath,
		"author_name":     authorName,
		"author_email":    authorEmail,
		"default_branch":  configDefaultBranch(),
		"json":            jsonOut,
		"ignore_dirs":     strs(cfg.IgnoreDirs),
		"ignore_files":    strs(cfg.IgnoreFiles),
		"ignore_suffixes": strs(cfg.IgnoreSuffixes),
		"signing_key":     effectiveSigningKey(),
	}) {
		return
	}
	fmt.Fprintf(stdout, "config: %s\n", cfgPath)
	fmt.Fprintf(stdout, "author_name: %s\n", authorName)
	fmt.Fprintf(stdout, "author_email: %s\n", authorEmail)
	fmt.Fprintf(stdout, "default_branch: %s\n", configDefaultBranch())
	fmt.Fprintf(stdout, "json: %v\n", jsonOut)
	if key := effectiveSigningKey(); key != "" {
		fmt.Fprintf(stdout, "signing_key: %s\n", key)
	} else {
		fmt.Fprintf(stdout, "signing_key: (none)\n")
	}
	if len(cfg.IgnoreDirs) > 0 {
		fmt.Fprintf(stdout, "ignore_dirs: %v\n", cfg.IgnoreDirs)
	}
	if len(cfg.IgnoreFiles) > 0 {
		fmt.Fprintf(stdout, "ignore_files: %v\n", cfg.IgnoreFiles)
	}
	if len(cfg.IgnoreSuffixes) > 0 {
		fmt.Fprintf(stdout, "ignore_suffixes: %v\n", cfg.IgnoreSuffixes)
	}
}
