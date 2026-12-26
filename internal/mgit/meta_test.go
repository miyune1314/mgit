package mgit

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMetaRoundTrip(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	want := &meta{
		Owner: "zakonet", Repo: "mgit", Branch: "main", BaseSHA: &sha,
		Files: map[string]string{"main.go": "aaa", "sub/dir.txt": "bbb"},
	}
	data, err := marshalMeta(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseMeta(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

func TestMetaNullBaseSHA(t *testing.T) {
	m, err := parseMeta([]byte(`{"owner":"o","repo":"r","branch":"main","base_sha":null,"files":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.BaseSHA != nil {
		t.Errorf("BaseSHA = %v, want nil", *m.BaseSHA)
	}
	if m.baseShort() != "empty" {
		t.Errorf("baseShort = %q, want empty", m.baseShort())
	}
	data, err := marshalMeta(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"base_sha": null`) {
		t.Errorf("marshaled meta missing null base_sha:\n%s", data)
	}
}

func TestMetaMissingFilesBecomesEmptyMap(t *testing.T) {
	m, err := parseMeta([]byte(`{"owner":"o","repo":"r","branch":"main"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Files == nil || len(m.Files) != 0 {
		t.Errorf("Files = %v, want empty non-nil map", m.Files)
	}
	data, err := marshalMeta(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"files": {}`) {
		t.Errorf("files should marshal as {}, not null:\n%s", data)
	}
}

func TestMetaMarshalFormat(t *testing.T) {
	// Sorted file keys, 2-space indent, trailing newline: the format
	// the Python implementation also reads and writes.
	m := &meta{Owner: "o", Repo: "r", Branch: "main",
		Files: map[string]string{"b.txt": "2", "a.txt": "1"}}
	data, err := marshalMeta(m)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.HasSuffix(s, "}\n") {
		t.Errorf("missing trailing newline: %q", s)
	}
	if !strings.Contains(s, "\n  \"owner\": \"o\"") {
		t.Errorf("missing 2-space indent:\n%s", s)
	}
	if strings.Index(s, "a.txt") > strings.Index(s, "b.txt") {
		t.Errorf("file keys not sorted:\n%s", s)
	}
}

func TestMetaParseInvalidAndUnknownFields(t *testing.T) {
	if _, err := parseMeta([]byte(`{not json`)); err == nil {
		t.Error("invalid JSON: want error")
	}
	// Unknown fields (e.g. from a newer/older mgit) are ignored.
	m, err := parseMeta([]byte(`{"owner":"o","repo":"r","branch":"dev","future":true,"files":{"x":"y"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Branch != "dev" || m.Files["x"] != "y" {
		t.Errorf("got %+v", m)
	}
}

func TestSaveLoadMeta(t *testing.T) {
	dir := t.TempDir()
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	want := &meta{Owner: "o", Repo: "r", Branch: "feat", BaseSHA: &sha,
		Files: map[string]string{"a.txt": "111"}}
	saveMeta(dir, want)
	if _, err := os.Stat(filepath.Join(dir, metaName)); err != nil {
		t.Fatal(err)
	}
	if got := loadMeta(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("loadMeta = %+v, want %+v", got, want)
	}
	if want.baseShort() != "abcdef0" {
		t.Errorf("baseShort = %q", want.baseShort())
	}
}

func TestBlobSHAKnownVectors(t *testing.T) {
	// Same values as `git hash-object`.
	cases := map[string]string{
		"":        "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
		"hello\n": "ce013625030ba8dba906f756967f9e9ca394464a",
	}
	for content, want := range cases {
		if got := blobSHA([]byte(content)); got != want {
			t.Errorf("blobSHA(%q) = %s, want %s", content, got, want)
		}
	}
}

func TestShort(t *testing.T) {
	if short("0123456789") != "0123456" || short("abc") != "abc" || short("") != "" {
		t.Error("short() mismatch")
	}
}
