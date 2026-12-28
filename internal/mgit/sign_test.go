package mgit

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildOpenSSHKey renders an unencrypted ed25519 OpenSSH private
// key the way ssh-keygen would, for parser tests.
func buildOpenSSHKey(t *testing.T, priv ed25519.PrivateKey) []byte {
	t.Helper()
	pub := priv.Public().(ed25519.PublicKey)
	pubBlob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)

	var inner []byte
	inner = append(inner, 0x11, 0x22, 0x33, 0x44, 0x11, 0x22, 0x33, 0x44) // checkints
	inner = append(inner, sshString([]byte("ssh-ed25519"))...)
	inner = append(inner, sshString(pub)...)
	inner = append(inner, sshString(priv)...)
	inner = append(inner, sshString([]byte("test@example.com"))...)
	for i := 1; len(inner)%8 != 0; i++ {
		inner = append(inner, byte(i))
	}

	var body []byte
	body = append(body, []byte("openssh-key-v1\x00")...)
	body = append(body, sshString([]byte("none"))...)
	body = append(body, sshString([]byte("none"))...)
	body = append(body, sshString(nil)...)
	body = append(body, 0, 0, 0, 1)
	body = append(body, sshString(pubBlob)...)
	body = append(body, sshString(inner)...)
	return pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body})
}

func TestParseOpenSSHEd25519(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseOpenSSHEd25519(buildOpenSSHKey(t, priv))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, priv) {
		t.Fatal("parsed key differs")
	}
	if _, err := parseOpenSSHEd25519([]byte("not a key")); err == nil {
		t.Fatal("expected error for garbage input")
	}
}

func TestSSHSignGitVerifies(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	message := []byte("tree abc\n\nauthor A <a@b.c> 1 +0000\n\nmsg")
	armored := sshSignGit(priv, message)
	if !strings.HasPrefix(armored, "-----BEGIN SSH SIGNATURE-----\n") ||
		!strings.HasSuffix(armored, "-----END SSH SIGNATURE-----") {
		t.Fatalf("bad armor:\n%s", armored)
	}
	encoded := strings.Join(strings.Split(armored, "\n")[1:], "")
	encoded = strings.TrimSuffix(encoded, "-----END SSH SIGNATURE-----")
	blob, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if string(blob[:6]) != "SSHSIG" {
		t.Fatalf("missing SSHSIG magic: %q", blob[:6])
	}
	r := &sshReader{b: blob, off: 6}
	version, err := r.u32()
	if err != nil || version != 1 {
		t.Fatalf("version = %d, err = %v", version, err)
	}
	pubBlob, err := r.bytes()
	if err != nil {
		t.Fatal(err)
	}
	wantPub := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	if !bytes.Equal(pubBlob, wantPub) {
		t.Fatal("public key blob mismatch")
	}
	for _, want := range []string{"git", "", "sha512"} {
		got, err := r.str()
		if err != nil || got != want {
			t.Fatalf("field = %q, want %q (err %v)", got, want, err)
		}
	}
	sigBlob, err := r.bytes()
	if err != nil {
		t.Fatal(err)
	}
	sr := &sshReader{b: sigBlob}
	if kt, _ := sr.str(); kt != "ssh-ed25519" {
		t.Fatalf("sig key type = %q", kt)
	}
	sig, err := sr.bytes()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha512.Sum512(message)
	var signed []byte
	signed = append(signed, []byte("SSHSIG")...)
	signed = append(signed, sshString([]byte("git"))...)
	signed = append(signed, sshString(nil)...)
	signed = append(signed, sshString([]byte("sha512"))...)
	signed = append(signed, sshString(digest[:])...)
	if !ed25519.Verify(pub, signed, sig) {
		t.Fatal("signature does not verify")
	}
	_ = binary.BigEndian
}

func TestCommitContent(t *testing.T) {
	when := time.Unix(1798470000, 0).In(time.FixedZone("", 8*3600))
	got := string(commitContent("treesha", []string{"p1", "p2"},
		"Miyune", "miyune@zako.net.cn", when, "feat: x"))
	want := "tree treesha\nparent p1\nparent p2\n" +
		"author Miyune <miyune@zako.net.cn> 1798470000 +0800\n" +
		"committer Miyune <miyune@zako.net.cn> 1798470000 +0800\n" +
		"\nfeat: x"
	if got != want {
		t.Fatalf("commitContent:\n%q\nwant:\n%q", got, want)
	}
}

func TestSigningKeyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	oldCfg := cfg
	defer func() { cfg = oldCfg }()

	// "~/..." from the environment expands to the home directory,
	// matching config.example.json.
	t.Setenv("MGIT_SIGNING_KEY", "~/.ssh/custom_ed25519")
	cfg = fileConfig{SigningKey: "~/from-config"}
	if got, want := signingKeyPath(), filepath.Join(home, ".ssh", "custom_ed25519"); got != want {
		t.Fatalf("env signing key: got %q, want %q", got, want)
	}
	// Env "off" wins over config and reports as off.
	t.Setenv("MGIT_SIGNING_KEY", "off")
	if got := signingKeyPath(); got != "" {
		t.Fatalf("env off: got %q, want empty", got)
	}
	if got := effectiveSigningKey(); got != "off" {
		t.Fatalf("env off effective: got %q, want off", got)
	}
	// Config "~/..." expands too; config "none" disables.
	t.Setenv("MGIT_SIGNING_KEY", "")
	cfg = fileConfig{SigningKey: "~/from-config"}
	if got, want := signingKeyPath(), filepath.Join(home, "from-config"); got != want {
		t.Fatalf("config signing key: got %q, want %q", got, want)
	}
	cfg = fileConfig{SigningKey: "none"}
	if got := effectiveSigningKey(); got != "off" {
		t.Fatalf("config none effective: got %q, want off", got)
	}
	// No env/config: fall back to ~/.ssh/id_ed25519 when present.
	cfg = fileConfig{}
	if got := signingKeyPath(); got != "" {
		t.Fatalf("no key anywhere: got %q, want empty", got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := signingKeyPath(), filepath.Join(home, ".ssh", "id_ed25519"); got != want {
		t.Fatalf("default signing key: got %q, want %q", got, want)
	}
	// Non-home paths pass through untouched.
	if got := expandHome("/abs/key"); got != "/abs/key" {
		t.Fatalf("expandHome abs: got %q", got)
	}
	if got := expandHome("~other/key"); got != "~other/key" {
		t.Fatalf("expandHome ~user: got %q", got)
	}
}
