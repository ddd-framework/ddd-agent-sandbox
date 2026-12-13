package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// a drive transfer reaches the drive as a background call: the class is set when the runner names none, and a class
// the runner names is kept.
func TestTransferIsABackgroundCallUnlessTheCallerNamesAClass(t *testing.T) {
	seen := make(chan http.Header, 1)
	drive := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen <- request.Header.Clone()
		writer.Write([]byte("ok"))
	}))
	defer drive.Close()
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	tenants, err := parseTenantFile([]byte("apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
		"  - id: alpha\n    pools: [default]\n    keys: [{id: alphakey0001, sha256: " + strings.Repeat("a", 64) + ", scopes: [sandboxes:create]}]\n" +
		"    drive: {upstream: \"" + drive.URL + "\", credentialFile: " + filepath.Join(directory, "alpha") + "}\n"))
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, harnessOptions{})
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, APIURL: "http://api.invalid"}, tenants, h.keys.ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	injectFeed(broker, feedBinding{Tenant: "alpha", SandboxID: "sbx_one", Generation: 1, RevokedBefore: 1})
	transfer := httptest.NewServer(broker.transferHandler())
	defer transfer.Close()
	now := time.Now()
	token := h.signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_one", Tenant: "alpha", Gen: 1, Scopes: []string{"transfer"}, ExpiresAt: now.Add(time.Hour).Unix()}, now)
	proxyURL, _ := url.Parse(transfer.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	for _, testCase := range []struct{ sent, want string }{
		{"", driveCallClassBackground},
		{"   ", driveCallClassBackground},
		{"interactive", "interactive"},
		{"background", "background"},
	} {
		request, _ := http.NewRequest("PUT", drive.URL+"/drive-content/workingCopies/blobs/7/content", strings.NewReader("bytes"))
		request.Header.Set("X-Transfer-Token", token)
		if testCase.sent != "" {
			request.Header.Set(driveCallClassHeader, testCase.sent)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("transfer with class %q: %d", testCase.sent, response.StatusCode)
		}
		if got := (<-seen).Get(driveCallClassHeader); got != testCase.want {
			t.Errorf("class sent %q: the drive saw %q, want %q", testCase.sent, got, testCase.want)
		}
	}
}
