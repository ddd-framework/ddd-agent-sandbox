package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestServer() *server {
	return &server{
		hosts:        []*hostConfig{{HostID: "dev", Hostnames: []string{"drive.test"}, credential: "secret"}},
		blobs:        map[string]*blob{"b1": {ID: "b1", HostID: "dev", Token: "tok"}},
		hostIDHeader: "X-Drive-Host-Id",
	}
}

func driveRequest(s *server, method, path string, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://drive.test"+path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("X-Drive-Token", "tok")
	recorder := httptest.NewRecorder()
	s.handleDrive(recorder, request)
	return recorder
}

// A multipart upload is assembled in part order on complete; reading it gives every byte.
func TestMultipartCompleteAssemblesThePartsInOrder(t *testing.T) {
	s := newTestServer()
	for _, part := range []struct{ number, body string }{{"2", "world"}, {"1", "hello "}} {
		if recorder := driveRequest(s, http.MethodPut, "/drive-content/workingCopies/blobs/b1/parts/"+part.number, []byte(part.body)); recorder.Code != http.StatusOK {
			t.Fatalf("part %s: %d", part.number, recorder.Code)
		}
	}
	if recorder := driveRequest(s, http.MethodPost, "/drive-content/workingCopies/blobs/b1/complete", nil); recorder.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder := driveRequest(s, http.MethodGet, "/drive-content/workingCopies/blobs/b1", nil)
	content, _ := io.ReadAll(recorder.Body)
	if string(content) != "hello world" {
		t.Fatalf("content %q, want the parts in order", content)
	}
}

// A gap in the parts is refused instead of confirmed.
func TestMultipartCompleteWithAMissingPartIsRefused(t *testing.T) {
	s := newTestServer()
	driveRequest(s, http.MethodPut, "/drive-content/workingCopies/blobs/b1/parts/2", []byte("x"))
	if recorder := driveRequest(s, http.MethodPost, "/drive-content/workingCopies/blobs/b1/complete", nil); recorder.Code != http.StatusConflict {
		t.Fatalf("complete with part 1 missing: %d, want 409", recorder.Code)
	}
}

// A body above the limit is refused, never cut silently.
func TestAPutAboveTheLimitIsRefused(t *testing.T) {
	s := newTestServer()
	recorder := driveRequest(s, http.MethodPut, "/drive-content/workingCopies/blobs/b1/content", make([]byte, maxPutBytes+1))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized PUT: %d, want 413", recorder.Code)
	}
	if s.blobs["b1"].Uploaded {
		t.Fatal("an oversized PUT must not mark the blob uploaded")
	}
}
