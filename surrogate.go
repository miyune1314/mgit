package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Credential surrogate fallback for running inside Muse.
//
// When no MGIT_TOKEN/GITHUB_TOKEN is set, mgit asks the local authd
// daemon (unix socket) for a surrogate value for the stored GitHub PAT
// and sends it as a Bearer token. The real token is swapped in on
// egress by the platform; it is never read, printed, or stored here.
// Outside Muse the socket does not exist and env-token auth is used.

var (
	surrogateOnce  sync.Once
	surrogateValue string
	surrogateErr   error
)

// surrogateToken returns the cached surrogate bearer value, fetching it
// from authd on first use.
func surrogateToken() (string, error) {
	surrogateOnce.Do(func() {
		surrogateValue, surrogateErr = fetchSurrogate("custom.github-pat")
	})
	return surrogateValue, surrogateErr
}

func fetchSurrogate(credentialName string) (string, error) {
	sock := os.Getenv("JARVIS_AUTHD_SOCK")
	if sock == "" {
		sock = "/run/hatch/auth/authd.sock"
	}
	body, _ := json.Marshal(map[string]string{"name": credentialName})
	conn, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return "", fmt.Errorf("no credentials: set MGIT_TOKEN or GITHUB_TOKEN "+
			"(surrogate auth is only available inside Muse): %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	fmt.Fprintf(conn, "POST /v1/credentials/surrogate HTTP/1.1\r\n"+
		"Host: authd.local\r\n"+
		"Content-Type: application/json\r\n"+
		"Content-Length: %d\r\n"+
		"Connection: close\r\n\r\n%s", len(body), body)

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return "", fmt.Errorf("authd surrogate: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("authd surrogate: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("authd surrogate returned HTTP %d: %s",
			resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var payload struct {
		Credentials []struct {
			Name      string          `json:"name"`
			Surrogate string          `json:"surrogate"`
			Placement json.RawMessage `json:"placement"`
		} `json:"credentials"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", fmt.Errorf("authd surrogate response was not JSON: %w", err)
	}
	for _, entry := range payload.Credentials {
		if entry.Name != "access_token" {
			continue
		}
		surrogate := strings.TrimSpace(entry.Surrogate)
		if !strings.HasPrefix(surrogate, "hsurr:") {
			return "", fmt.Errorf("authd returned a non-surrogate value for %s", credentialName)
		}
		var placement string
		if err := json.Unmarshal(entry.Placement, &placement); err != nil || placement != "bearer_header" {
			return "", fmt.Errorf("unsupported credential placement: %s", entry.Placement)
		}
		return surrogate, nil
	}
	return "", fmt.Errorf("missing access_token surrogate for credential %s", credentialName)
}
