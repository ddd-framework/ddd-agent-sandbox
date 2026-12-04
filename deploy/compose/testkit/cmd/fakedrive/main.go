// fakedrive: a stand-in for the drive service of ddd-clouddrive-server in the compose test of the sandbox service. It
// serves only the working-copy byte routes the runner reaches through the transfer role and checks what the real
// service checks there, plus what the transfer role must guarantee:
//
//   - `Authorization: Bearer <credential>` names the drive host (one credential per host, files from the hosts file);
//   - the `Host` header is one of that host's names (another tenant's drive host is refused);
//   - the drive-host-id header (default `X-Drive-Host-Id`, FAKEDRIVE_HOST_ID_HEADER), when present or required
//     (FAKEDRIVE_REQUIRE_HOST_ID=1), equals the host of the credential;
//   - `X-Drive-Token` is a working-copy token of that host and of that blob (a token is bound to its host);
//   - `X-Transfer-Token` and the sandbox's `Authorization` never arrive (the transfer role strips and replaces them).
//
// Routes (port FAKEDRIVE_LISTEN, default :8080):
//
//	GET|HEAD /drive-content/workingCopies/blobs/{id}             I19 restore read
//	PUT      /drive-content/workingCopies/blobs/{id}/content     I16 staged blob, whole
//	PUT      /drive-content/workingCopies/blobs/{id}/parts/{n}   I17 staged blob, one part
//	POST     /drive-content/workingCopies/blobs/{id}/complete    I18
//
// Test routes (port FAKEDRIVE_ADMIN_LISTEN, default :8099; published to the test host only):
//
//	POST /_test/blobs {hostId, contentBase64?, upload?: bool} → {blobId, token, sha256, size, url, uploadUrl}
//	GET  /_test/blobs/{id} → {blobId, hostId, sha256, size, contentBase64, uploaded}
//	GET  /_test/log?after=<n> → {entries: [...], next}
//	POST /_test/reset
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type hostConfig struct {
	HostID         string   `json:"hostId"`
	Hostnames      []string `json:"hostnames"`
	CredentialFile string   `json:"credentialFile"`
	credential     string
}

// maxPutBytes is the most one content or part PUT may carry
const maxPutBytes = 64 << 20

type blob struct {
	ID       string
	HostID   string
	Token    string
	Content  []byte
	Uploaded bool
	Parts    map[string][]byte
}

type logEntry struct {
	Seq             int    `json:"seq"`
	Time            string `json:"time"`
	Method          string `json:"method"`
	Path            string `json:"path"`
	Host            string `json:"host"`
	CredentialHost  string `json:"credentialHost"`
	HostIDHeader    string `json:"hostIdHeader"`
	HasDriveToken   bool   `json:"hasDriveToken"`
	HasTransferTok  bool   `json:"hasTransferToken"`
	ForeignAuthKind string `json:"foreignAuthKind,omitempty"`
	Status          int    `json:"status"`
	Reason          string `json:"reason,omitempty"`
}

type server struct {
	mu             sync.Mutex
	hosts          []*hostConfig
	blobs          map[string]*blob
	log            []logEntry
	hostIDHeader   string
	requireHostID  bool
	publicPortHint string
}

func main() {
	hostsFile := envOr("FAKEDRIVE_HOSTS_FILE", "/etc/fakedrive/hosts.json")
	raw, err := os.ReadFile(hostsFile)
	if err != nil {
		log.Fatalf("hosts file: %v", err)
	}
	var file struct {
		Hosts []*hostConfig `json:"hosts"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		log.Fatalf("hosts file: %v", err)
	}
	for _, host := range file.Hosts {
		credential, err := os.ReadFile(host.CredentialFile)
		if err != nil {
			log.Fatalf("credential of %s: %v", host.HostID, err)
		}
		host.credential = strings.TrimSpace(string(credential))
		if host.credential == "" {
			log.Fatalf("credential of %s is empty", host.HostID)
		}
	}
	s := &server{
		hosts:          file.Hosts,
		blobs:          map[string]*blob{},
		hostIDHeader:   envOr("FAKEDRIVE_HOST_ID_HEADER", "X-Drive-Host-Id"),
		requireHostID:  os.Getenv("FAKEDRIVE_REQUIRE_HOST_ID") == "1",
		publicPortHint: envOr("FAKEDRIVE_URL_PORT", "8080"),
	}
	go func() {
		admin := http.NewServeMux()
		admin.HandleFunc("/_test/", s.handleAdmin)
		log.Fatal(http.ListenAndServe(envOr("FAKEDRIVE_ADMIN_LISTEN", ":8099"), admin))
	}()
	log.Printf("fakedrive: %d hosts, host id header %s (required %v)", len(s.hosts), s.hostIDHeader, s.requireHostID)
	log.Fatal(http.ListenAndServe(envOr("FAKEDRIVE_LISTEN", ":8080"), http.HandlerFunc(s.handleDrive)))
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func randomHex(n int) string {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buffer)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// hostOfCredential compares in constant time against every host's credential.
func (s *server) hostOfCredential(authorization string) *hostConfig {
	const prefix = "Bearer "
	if !strings.HasPrefix(authorization, prefix) {
		return nil
	}
	presented := []byte(strings.TrimPrefix(authorization, prefix))
	var found *hostConfig
	for _, host := range s.hosts {
		if subtle.ConstantTimeCompare(presented, []byte(host.credential)) == 1 {
			found = host
		}
	}
	return found
}

func (s *server) record(entry logEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry.Seq = len(s.log) + 1
	entry.Time = time.Now().UTC().Format(time.RFC3339Nano)
	s.log = append(s.log, entry)
}

func (s *server) handleDrive(w http.ResponseWriter, r *http.Request) {
	entry := logEntry{
		Method:         r.Method,
		Path:           r.URL.Path,
		Host:           r.Host,
		HostIDHeader:   r.Header.Get(s.hostIDHeader),
		HasDriveToken:  r.Header.Get("X-Drive-Token") != "",
		HasTransferTok: r.Header.Get("X-Transfer-Token") != "",
	}
	refuse := func(status int, code, reason string) {
		entry.Status, entry.Reason = status, reason
		s.record(entry)
		writeJSON(w, status, map[string]string{"error": code, "message": reason})
	}
	if r.URL.Path == "/healthz" {
		_, _ = io.WriteString(w, "ok\n")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/drive-content/workingCopies/blobs/") {
		refuse(http.StatusNotFound, "ROUTE_NOT_FOUND", "not a working-copy route")
		return
	}
	if entry.HasTransferTok {
		refuse(http.StatusBadRequest, "TRANSFER_TOKEN_LEAKED", "X-Transfer-Token reached the drive")
		return
	}
	host := s.hostOfCredential(r.Header.Get("Authorization"))
	if host == nil {
		if strings.Count(r.Header.Get("Authorization"), ".") == 2 {
			entry.ForeignAuthKind = "jwt"
		}
		refuse(http.StatusUnauthorized, "UNAUTHENTICATED", "no or unknown host credential")
		return
	}
	entry.CredentialHost = host.HostID
	requestHost := r.Host
	if name, _, err := net.SplitHostPort(requestHost); err == nil {
		requestHost = name
	}
	hostMatches := false
	for _, name := range host.Hostnames {
		if strings.EqualFold(name, requestHost) {
			hostMatches = true
		}
	}
	if !hostMatches {
		refuse(http.StatusForbidden, "HOST_MISMATCH", "Host header is not a name of the credential's drive host")
		return
	}
	if entry.HostIDHeader != "" && entry.HostIDHeader != host.HostID {
		refuse(http.StatusForbidden, "HOST_ID_MISMATCH", "drive host id header differs from the credential's host")
		return
	}
	if s.requireHostID && entry.HostIDHeader == "" {
		refuse(http.StatusForbidden, "HOST_ID_MISSING", "drive host id header required")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/drive-content/workingCopies/blobs/")
	parts := strings.Split(rest, "/")
	s.mu.Lock()
	target := s.blobs[parts[0]]
	s.mu.Unlock()
	if target == nil {
		refuse(http.StatusNotFound, "BLOB_NOT_FOUND", "unknown blob")
		return
	}
	token := r.Header.Get("X-Drive-Token")
	if subtle.ConstantTimeCompare([]byte(token), []byte(target.Token)) != 1 {
		refuse(http.StatusForbidden, "TOKEN_REFUSED", "working-copy token missing or not of this blob")
		return
	}
	if target.HostID != host.HostID {
		refuse(http.StatusForbidden, "TOKEN_OF_OTHER_HOST", "working-copy token belongs to another drive host")
		return
	}
	// a PUT body above the limit is refused, never cut silently
	readBody := func() ([]byte, bool) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxPutBytes+1))
		if err != nil {
			refuse(http.StatusBadRequest, "INCOMPLETE_BODY", err.Error())
			return nil, false
		}
		if len(body) > maxPutBytes {
			refuse(http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "the fake drive takes at most 64 MiB per PUT")
			return nil, false
		}
		return body, true
	}
	switch {
	case len(parts) == 1 && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		s.mu.Lock()
		content := target.Content
		s.mu.Unlock()
		entry.Status = http.StatusOK
		s.record(entry)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprint(len(content)))
		sum := sha256.Sum256(content)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(content)
		}
	case len(parts) == 2 && parts[1] == "content" && r.Method == http.MethodPut:
		body, ok := readBody()
		if !ok {
			return
		}
		s.mu.Lock()
		target.Content, target.Uploaded = body, true
		s.mu.Unlock()
		entry.Status = http.StatusOK
		s.record(entry)
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("ETag", etag)
		writeJSON(w, http.StatusOK, map[string]any{"etag": etag, "size": len(body)})
	case len(parts) == 3 && parts[1] == "parts" && r.Method == http.MethodPut:
		body, ok := readBody()
		if !ok {
			return
		}
		s.mu.Lock()
		if target.Parts == nil {
			target.Parts = map[string][]byte{}
		}
		target.Parts[parts[2]] = body
		s.mu.Unlock()
		entry.Status = http.StatusOK
		s.record(entry)
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("ETag", etag)
		writeJSON(w, http.StatusOK, map[string]any{"etag": etag, "size": len(body)})
	case len(parts) == 2 && parts[1] == "complete" && r.Method == http.MethodPost:
		// the parts 1..n in order become the content; a gap or no part is refused, as the drive service does
		s.mu.Lock()
		numbers := make([]int, 0, len(target.Parts))
		byNumber := map[int][]byte{}
		for key, partBody := range target.Parts {
			number, err := strconv.Atoi(key)
			if err != nil || number < 1 {
				s.mu.Unlock()
				refuse(http.StatusBadRequest, "PART_NUMBER_INVALID", "part "+key+" is no number from 1")
				return
			}
			numbers = append(numbers, number)
			byNumber[number] = partBody
		}
		sort.Ints(numbers)
		for index, number := range numbers {
			if number != index+1 {
				s.mu.Unlock()
				refuse(http.StatusConflict, "PARTS_MISSING", fmt.Sprintf("part %d is missing", index+1))
				return
			}
		}
		if len(numbers) == 0 {
			s.mu.Unlock()
			refuse(http.StatusConflict, "PARTS_MISSING", "no part was uploaded")
			return
		}
		content := make([]byte, 0)
		for _, number := range numbers {
			content = append(content, byNumber[number]...)
		}
		target.Content, target.Uploaded, target.Parts = content, true, nil
		s.mu.Unlock()
		entry.Status = http.StatusOK
		s.record(entry)
		writeJSON(w, http.StatusOK, map[string]any{"completed": true})
	default:
		refuse(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method or route not served")
	}
}

func (s *server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/_test/")
	switch {
	case path == "blobs" && r.Method == http.MethodPost:
		var request struct {
			HostID        string `json:"hostId"`
			ContentBase64 string `json:"contentBase64"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var host *hostConfig
		for _, candidate := range s.hosts {
			if candidate.HostID == request.HostID {
				host = candidate
			}
		}
		if host == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown hostId"})
			return
		}
		content, err := base64.StdEncoding.DecodeString(request.ContentBase64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		created := &blob{ID: "b" + randomHex(6), HostID: host.HostID, Token: "wct." + host.HostID + "." + randomHex(16), Content: content}
		s.mu.Lock()
		s.blobs[created.ID] = created
		s.mu.Unlock()
		sum := sha256.Sum256(content)
		base := "http://" + host.Hostnames[0] + ":" + s.publicPortHint + "/drive-content/workingCopies/blobs/" + created.ID
		writeJSON(w, http.StatusCreated, map[string]any{
			"blobId": created.ID, "token": created.Token, "sha256": hex.EncodeToString(sum[:]), "size": len(content),
			"url": base + "#driveToken=" + created.Token, "plainUrl": base, "uploadUrl": base + "/content",
		})
	case strings.HasPrefix(path, "blobs/") && r.Method == http.MethodGet:
		s.mu.Lock()
		found := s.blobs[strings.TrimPrefix(path, "blobs/")]
		var view map[string]any
		if found != nil {
			sum := sha256.Sum256(found.Content)
			view = map[string]any{"blobId": found.ID, "hostId": found.HostID, "sha256": hex.EncodeToString(sum[:]),
				"size": len(found.Content), "contentBase64": base64.StdEncoding.EncodeToString(found.Content), "uploaded": found.Uploaded}
		}
		s.mu.Unlock()
		if view == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown blob"})
			return
		}
		writeJSON(w, http.StatusOK, view)
	case path == "log" && r.Method == http.MethodGet:
		after := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("after"), &after)
		s.mu.Lock()
		entries := []logEntry{}
		for _, entry := range s.log {
			if entry.Seq > after {
				entries = append(entries, entry)
			}
		}
		next := len(s.log)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "next": next})
	case path == "reset" && r.Method == http.MethodPost:
		s.mu.Lock()
		s.blobs, s.log = map[string]*blob{}, nil
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"reset": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ROUTE_NOT_FOUND"})
	}
}
