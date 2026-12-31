package mgit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const pushCheckpointName = ".mgit-push.json"

type pushFingerprintUpload struct {
	Path string `json:"path"`
	SHA  string `json:"sha"`
	Mode string `json:"mode"`
}

type pushFingerprintData struct {
	Owner   string                  `json:"owner"`
	Repo    string                  `json:"repo"`
	Branch  string                  `json:"branch"`
	BaseSHA string                  `json:"base_sha"`
	Uploads []pushFingerprintUpload `json:"uploads"`
	Deleted []string                `json:"deleted"`
}

type pushCheckpoint struct {
	Fingerprint   string            `json:"fingerprint"`
	UploadedBlobs map[string]string `json:"uploaded_blobs"`
	ChunksDone    int               `json:"chunks_done"`
	BaseTree      string            `json:"base_tree"`
	// BootstrapHead records the placeholder commit created when
	// pushing to an empty repo, so a resumed push can tell its own
	// bootstrap apart from the remote having moved.
	BootstrapHead string `json:"bootstrap_head,omitempty"`
}

func makePushFingerprint(owner, repo, branch, baseSHA string, uploads []string, deleted []string, local map[string]localFile) (string, error) {
	paths := append([]string(nil), uploads...)
	sort.Strings(paths)
	data := pushFingerprintData{
		Owner: owner, Repo: repo, Branch: branch, BaseSHA: baseSHA,
		Uploads: make([]pushFingerprintUpload, 0, len(paths)),
		Deleted: append([]string(nil), deleted...),
	}
	sort.Strings(data.Deleted)
	for _, path := range paths {
		lf := local[path]
		data.Uploads = append(data.Uploads, pushFingerprintUpload{Path: path, SHA: lf.sha, Mode: lf.mode})
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func loadPushCheckpoint(dir, fingerprint string) (*pushCheckpoint, bool) {
	data, err := os.ReadFile(filepath.Join(dir, pushCheckpointName))
	if err != nil {
		return nil, false
	}
	var cp pushCheckpoint
	if json.Unmarshal(data, &cp) != nil || cp.Fingerprint != fingerprint || cp.ChunksDone < 0 {
		return nil, false
	}
	for blobSHA, uploadedSHA := range cp.UploadedBlobs {
		if !validGitSHA(blobSHA) || !validGitSHA(uploadedSHA) {
			return nil, false
		}
	}
	if (cp.ChunksDone > 0 && cp.BaseTree == "") ||
		(cp.BaseTree != "" && !validGitSHA(cp.BaseTree)) ||
		(cp.BootstrapHead != "" && !validGitSHA(cp.BootstrapHead)) {
		return nil, false
	}
	if cp.UploadedBlobs == nil {
		cp.UploadedBlobs = map[string]string{}
	}
	return &cp, true
}

func validGitSHA(value string) bool {
	if len(value) != 40 {
		return false
	}
	if strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func savePushCheckpoint(dir string, cp *pushCheckpoint) error {
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".mgit-push-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, pushCheckpointName))
}
