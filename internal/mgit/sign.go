package mgit

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Commit signing: when an SSH signing key is available, push
// signs the commit it creates so GitHub shows it as Verified and
// rulesets requiring signatures accept it. The Git Data API
// accepts a "signature" field holding an armored SSH signature
// over the commit object content (without the gpgsig header).
// For that to verify, author/committer dates must be pinned by
// us instead of left to the server clock.
//
// Key lookup, first hit wins:
//   - $MGIT_SIGNING_KEY (path; "off"/"none" disables signing)
//   - config "signing_key" (same "off"/"none" opt-out)
//   - ~/.ssh/miyune_signing_ed25519, then ~/.ssh/id_ed25519
//
// A leading "~/" in an env/config path expands to the home
// directory, matching config.example.json. Only unencrypted
// ed25519 OpenSSH keys are supported; anything else means no
// signature (push proceeds unsigned, as before). Standard
// library only, like the rest of mgit.

// expandHome expands a leading "~" or "~/" to the home directory;
// other paths pass through unchanged.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") &&
		!strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

func signingKeyPath() string {
	if p := os.Getenv("MGIT_SIGNING_KEY"); p != "" {
		if p == "off" || p == "none" {
			return ""
		}
		return expandHome(p)
	}
	if cfg.SigningKey != "" {
		if cfg.SigningKey == "off" || cfg.SigningKey == "none" {
			return ""
		}
		return expandHome(cfg.SigningKey)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{"miyune_signing_ed25519", "id_ed25519"} {
		p := filepath.Join(home, ".ssh", name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// effectiveSigningKey is what `mgit config` reports: the resolved
// key path, "off" when signing was explicitly disabled via env or
// config, or "" when no key was found.
func effectiveSigningKey() string {
	if p := os.Getenv("MGIT_SIGNING_KEY"); p == "off" || p == "none" {
		return "off"
	}
	if os.Getenv("MGIT_SIGNING_KEY") == "" &&
		(cfg.SigningKey == "off" || cfg.SigningKey == "none") {
		return "off"
	}
	return signingKeyPath()
}

// loadSigningKey reads an unencrypted ed25519 OpenSSH private key.
func loadSigningKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseOpenSSHEd25519(data)
}

func parseOpenSSHEd25519(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "OPENSSH PRIVATE KEY" {
		return nil, fmt.Errorf("not an OpenSSH private key")
	}
	r := &sshReader{b: block.Bytes}
	magic := "openssh-key-v1\x00"
	if len(r.b) < len(magic) || string(r.b[:len(magic)]) != magic {
		return nil, fmt.Errorf("bad OpenSSH key magic")
	}
	r.off = len(magic)
	cipher, err := r.str()
	if err != nil {
		return nil, err
	}
	if cipher != "none" {
		return nil, fmt.Errorf("encrypted signing keys are not supported")
	}
	if _, err := r.str(); err != nil { // kdfname
		return nil, err
	}
	if _, err := r.bytes(); err != nil { // kdfoptions
		return nil, err
	}
	n, err := r.u32()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, fmt.Errorf("expected exactly one key, got %d", n)
	}
	if _, err := r.bytes(); err != nil { // public key blob
		return nil, err
	}
	priv, err := r.bytes()
	if err != nil {
		return nil, err
	}
	pr := &sshReader{b: priv}
	c1, err := pr.u32()
	if err != nil {
		return nil, err
	}
	c2, err := pr.u32()
	if err != nil {
		return nil, err
	}
	if c1 != c2 {
		return nil, fmt.Errorf("OpenSSH key checkints differ")
	}
	keyType, err := pr.str()
	if err != nil {
		return nil, err
	}
	if keyType != "ssh-ed25519" {
		return nil, fmt.Errorf("only ed25519 signing keys are supported, got %s", keyType)
	}
	pub, err := pr.bytes()
	if err != nil {
		return nil, err
	}
	privKey, err := pr.bytes()
	if err != nil {
		return nil, err
	}
	if len(pub) != ed25519.PublicKeySize || len(privKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("bad ed25519 key lengths")
	}
	if !bytes.Equal(privKey[32:], pub) {
		return nil, fmt.Errorf("ed25519 public/private mismatch")
	}
	return ed25519.PrivateKey(privKey), nil
}

type sshReader struct {
	b   []byte
	off int
}

func (r *sshReader) u32() (uint32, error) {
	if r.off+4 > len(r.b) {
		return 0, fmt.Errorf("truncated SSH data")
	}
	v := binary.BigEndian.Uint32(r.b[r.off:])
	r.off += 4
	return v, nil
}

func (r *sshReader) bytes() ([]byte, error) {
	n, err := r.u32()
	if err != nil {
		return nil, err
	}
	if uint64(r.off)+uint64(n) > uint64(len(r.b)) {
		return nil, fmt.Errorf("truncated SSH data")
	}
	v := r.b[r.off : r.off+int(n)]
	r.off += int(n)
	return v, nil
}

func (r *sshReader) str() (string, error) {
	b, err := r.bytes()
	return string(b), err
}

func sshString(b []byte) []byte {
	out := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(out, uint32(len(b)))
	return append(out, b...)
}

// sshSignGit produces an armored SSH signature (namespace "git",
// sha512) over message, in the format git and GitHub expect in a
// commit's gpgsig header.
func sshSignGit(key ed25519.PrivateKey, message []byte) string {
	pub := key.Public().(ed25519.PublicKey)
	digest := sha512.Sum512(message)

	var signed []byte
	signed = append(signed, []byte("SSHSIG")...)
	signed = append(signed, sshString([]byte("git"))...)
	signed = append(signed, sshString(nil)...)
	signed = append(signed, sshString([]byte("sha512"))...)
	signed = append(signed, sshString(digest[:])...)
	sig := ed25519.Sign(key, signed)

	pubBlob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	sigBlob := append(sshString([]byte("ssh-ed25519")), sshString(sig)...)

	var blob []byte
	blob = append(blob, []byte("SSHSIG")...)
	blob = append(blob, 0, 0, 0, 1) // version
	blob = append(blob, sshString(pubBlob)...)
	blob = append(blob, sshString([]byte("git"))...)
	blob = append(blob, sshString(nil)...)
	blob = append(blob, sshString([]byte("sha512"))...)
	blob = append(blob, sshString(sigBlob)...)

	encoded := base64.StdEncoding.EncodeToString(blob)
	var sb strings.Builder
	sb.WriteString("-----BEGIN SSH SIGNATURE-----\n")
	for len(encoded) > 70 {
		sb.WriteString(encoded[:70] + "\n")
		encoded = encoded[70:]
	}
	sb.WriteString(encoded + "\n")
	sb.WriteString("-----END SSH SIGNATURE-----")
	return sb.String()
}

// commitContent renders the commit object bytes GitHub will
// construct from our API payload, minus the gpgsig header --
// exactly what the signature covers.
func commitContent(tree string, parents []string, name, email string, when time.Time, message string) []byte {
	var sb strings.Builder
	fmt.Fprintf(&sb, "tree %s\n", tree)
	for _, p := range parents {
		fmt.Fprintf(&sb, "parent %s\n", p)
	}
	ident := fmt.Sprintf("%s <%s> %d %s", name, email, when.Unix(), when.Format("-0700"))
	fmt.Fprintf(&sb, "author %s\n", ident)
	fmt.Fprintf(&sb, "committer %s\n", ident)
	sb.WriteString("\n")
	sb.WriteString(message)
	return []byte(sb.String())
}
