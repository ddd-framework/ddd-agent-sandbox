package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A transfer refused with 429 (the transfer role's TRANSFER_STREAMS / TRANSFER_BUDGET) waits for Retry-After and is
// sent again, body included; past the retry budget the 429 is the answer.
func TestTransferRetriesAfter429(t *testing.T) {
	var calls atomic.Int32
	var lastBody atomic.Value
	refusals := int32(2)
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		lastBody.Store(string(body))
		if calls.Add(1) <= atomic.LoadInt32(&refusals) {
			writer.Header().Set("Retry-After", "0")
			writer.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(writer, `{"error":"TRANSFER_STREAMS"}`)
			return
		}
		writer.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	client, err := newTransferClient(Config{TransferProxyURL: proxy.URL, DriveTransferWorkers: 1})
	if err != nil {
		t.Fatal(err)
	}
	send := func() (*http.Response, error) {
		return client.do(context.Background(), func() (*http.Request, error) {
			return client.request(context.Background(), http.MethodPut, "https://drive.test/drive-content/workingCopies/x",
				strings.NewReader("payload"), 7, nil)
		})
	}
	response, err := send()
	if err != nil || response.StatusCode != http.StatusOK || calls.Load() != 3 || lastBody.Load() != "payload" {
		t.Fatalf("after two 429: %v %v, calls %d, body %v", response, err, calls.Load(), lastBody.Load())
	}
	response.Body.Close()

	previousBudget := transferRetryBudget
	transferRetryBudget = 250 * time.Millisecond
	t.Cleanup(func() { transferRetryBudget = previousBudget })
	calls.Store(0)
	atomic.StoreInt32(&refusals, 1000)
	response, err = send()
	if err != nil || response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("past the retry budget: %v %v", response, err)
	}
	response.Body.Close()
	if calls.Load() < 2 {
		t.Fatalf("no retry before the budget ended: %d calls", calls.Load())
	}
}
