package main

// Transfers of drive mode. Two paths behind one switch (the claim's drive.transfer, answered back):
//   proxy:  the runner itself GETs and PUTs the drive service's working-copy byte routes
//           (/drive-content/workingCopies/blobs/…, URLs PHP hands over), through the in-cluster transfer proxy.
//           Requests go to the proxy in absolute form over plain HTTP (https becomes http) with X-Transfer-Token,
//           which the proxy strips; it forwards only to the drive service's working-copy routes and sets the host's
//           service credential (Authorization). The runner never holds that credential. The working-copy token goes
//           in X-Drive-Token: from the item's headers (uploads) or from the URL's fragment `#driveToken=<token>`
//           (restore URLs; a fragment is never sent). PHP's other headers are sent exactly as given. The default once
//           a proxy is configured.
//   stream: today's path. PHP pushes blobs with PUT …/drive/blobs/{sha256} and reads snapshots with GET of the same
//           route; the runner opens no connection.
// The proxy address and token live in the runner process only: sessions get neither (their environment is built
// from scratch, README "Limits").

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errTransfer = errors.New("transfer failed")

// driveTokenHeader carries the working-copy token of the drive service's byte routes; driveTokenFragmentKey names it
// in a URL's fragment.
const (
	driveTokenHeader      = "X-Drive-Token"
	driveTokenFragmentKey = "driveToken"
)

type transferClient struct {
	proxy  *url.URL
	token  string
	client *http.Client
}

func newTransferClient(config Config) (*transferClient, error) {
	if config.TransferProxyURL == "" {
		return nil, nil
	}
	proxy, err := url.Parse(config.TransferProxyURL)
	if err != nil || proxy.Scheme != "http" || proxy.Host == "" {
		return nil, fmt.Errorf("RUNNER_TRANSFER_PROXY_URL must be http://host:port")
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyURL(proxy),
		MaxIdleConnsPerHost:   config.DriveTransferWorkers,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	}
	return &transferClient{proxy: proxy, token: config.TransferProxyToken,
		client: &http.Client{Transport: transport, Timeout: 15 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// request builds a request for a transfer URL in absolute form: the scheme becomes http (the proxy originates TLS
// where the upstream needs it). headers are PHP's, sent unchanged; a `#driveToken=` fragment becomes X-Drive-Token
// (a header PHP set wins) and the fragment is dropped.
func (client *transferClient) request(ctx context.Context, method, rawURL string, body io.Reader, size int64, headers map[string]string) (*http.Request, error) {
	target, err := url.Parse(rawURL)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") || target.Host == "" {
		return nil, fmt.Errorf("invalid transfer url")
	}
	fragmentToken := ""
	if target.Fragment != "" {
		if values, parseErr := url.ParseQuery(target.EscapedFragment()); parseErr == nil {
			fragmentToken = values.Get(driveTokenFragmentKey)
		}
		target.Fragment, target.RawFragment = "", ""
	}
	target.Scheme = "http"
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.ContentLength = size
	}
	for name, value := range headers {
		if http.CanonicalHeaderKey(name) == "X-Transfer-Token" {
			continue
		}
		request.Header.Set(name, value)
	}
	if fragmentToken != "" && request.Header.Get(driveTokenHeader) == "" {
		request.Header.Set(driveTokenHeader, fragmentToken)
	}
	if client.token != "" {
		request.Header.Set("X-Transfer-Token", client.token)
	}
	return request, nil
}

// download fetches one blob into the cache; its bytes must hash to sha. ctx is the session's lifetime: a release
// stops the transfer.
func (client *transferClient) download(ctx context.Context, state *DriveState, sha string, size int64, rawURL string, limit int64) error {
	response, err := client.do(ctx, func() (*http.Request, error) {
		return client.request(ctx, http.MethodGet, rawURL, nil, 0, nil)
	})
	if err != nil {
		return errTransfer
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return errTransfer
	}
	if size > limit || response.ContentLength > limit {
		return errTransfer
	}
	return receiveBlob(state, sha, response.Body, limit)
}

// Waits for a transfer refused with 429 (the sandbox service's TRANSFER_STREAMS or TRANSFER_BUDGET, a drive's rate
// limit): Retry-After (seconds) is honoured up to transferRetryMaxWait per wait and transferRetryBudget in total; then
// the 429 is the answer. Variables for the tests.
var (
	transferRetryMaxWait = 30 * time.Second
	transferRetryBudget  = 120 * time.Second
	transferRetryDefault = 2 * time.Second
)

// do sends a transfer, built afresh for every attempt (a body is read once), and repeats it after a 429 as its
// Retry-After says; ctx (the session's lifetime) ends the wait.
func (client *transferClient) do(ctx context.Context, build func() (*http.Request, error)) (*http.Response, error) {
	waited := time.Duration(0)
	for {
		request, err := build()
		if err != nil {
			return nil, err
		}
		response, err := client.client.Do(request)
		if err != nil || response.StatusCode != http.StatusTooManyRequests {
			return response, err
		}
		wait := transferRetryDefault
		if seconds, parseErr := strconv.Atoi(strings.TrimSpace(response.Header.Get("Retry-After"))); parseErr == nil && seconds >= 0 {
			wait = time.Duration(seconds) * time.Second
		}
		wait = min(max(wait, 100*time.Millisecond), transferRetryMaxWait)
		if waited+wait > transferRetryBudget {
			return response, nil
		}
		io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		waited += wait
	}
}

// UploadItem is one PUT of a staged snapshot to the drive service's I16 (whole) or I17 (part) route.
// Offset and Length select one part of a multipart upload (Length 0: the whole blob).
type UploadItem struct {
	SHA256  string            `json:"sha256"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Offset  int64             `json:"offset,omitempty"`
	Length  int64             `json:"length,omitempty"`
}

// UploadOutcome answers one upload (ETag: the part's ETag, from the ETag header or the service's JSON body
// {"etag": …}; PHP may pass the list to the completion).
type UploadOutcome struct {
	SHA256     string `json:"sha256"`
	Offset     int64  `json:"offset,omitempty"`
	ETag       string `json:"etag,omitempty"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"statusCode,omitempty"`
	Error      string `json:"error,omitempty"`
	// ReasonCode is the drive service's code of a refusal ({"reasonCode": …}, e.g. UPLOAD_COMPLETED on a 409)
	ReasonCode string `json:"reasonCode,omitempty"`
}

func (client *transferClient) upload(ctx context.Context, state *DriveState, item UploadItem) UploadOutcome {
	outcome := UploadOutcome{SHA256: item.SHA256}
	if !state.hasBlob(item.SHA256) {
		outcome.Error = "BLOB_NOT_STAGED"
		return outcome
	}
	file, err := os.Open(state.cachePath(item.SHA256))
	if err != nil {
		outcome.Error = "BLOB_NOT_STAGED"
		return outcome
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		outcome.Error = "BLOB_NOT_STAGED"
		return outcome
	}
	offset, length := item.Offset, item.Length
	if length == 0 {
		length = info.Size() - offset
	}
	if offset < 0 || length < 0 || offset+length > info.Size() {
		outcome.Error = "INVALID_RANGE"
		return outcome
	}
	outcome.Offset = item.Offset
	// a Content-MD5 PHP sends is checked by the service: check it against the snapshot before sending, so a wrong
	// item fails here and not as a refusal upstream
	md5Sum := md5.New()
	if _, err := io.Copy(md5Sum, io.NewSectionReader(file, offset, length)); err != nil {
		outcome.Error = "BLOB_NOT_STAGED"
		return outcome
	}
	for name, value := range item.Headers {
		if http.CanonicalHeaderKey(name) == "Content-Md5" && value != base64.StdEncoding.EncodeToString(md5Sum.Sum(nil)) {
			outcome.Error = "CONTENT_MD5_MISMATCH"
			return outcome
		}
	}
	if _, err := client.request(ctx, http.MethodPut, item.URL, nil, 0, item.Headers); err != nil {
		outcome.Error = "INVALID_URL"
		return outcome
	}
	response, err := client.do(ctx, func() (*http.Request, error) {
		return client.request(ctx, http.MethodPut, item.URL, io.NewSectionReader(file, offset, length), length, item.Headers)
	})
	if err != nil {
		outcome.Error = "TRANSFER_FAILED"
		return outcome
	}
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	outcome.StatusCode = response.StatusCode
	outcome.ETag = response.Header.Get("ETag")
	if outcome.ETag == "" {
		outcome.ETag = etagOfAnswer(answer)
	}
	outcome.OK = response.StatusCode >= 200 && response.StatusCode < 300
	if !outcome.OK {
		outcome.Error = "UPSTREAM_REFUSED"
		outcome.ReasonCode = reasonCodeOfAnswer(answer)
	}
	return outcome
}

// reasonCodeOfAnswer reads the refusal code of the drive service's JSON answer ({"reasonCode": "…"}); "" when there
// is none. Only a plain code is kept (letters, digits, underscore; at most 64).
func reasonCodeOfAnswer(answer []byte) string {
	var body struct {
		ReasonCode string `json:"reasonCode"`
	}
	if json.Unmarshal(answer, &body) != nil || len(body.ReasonCode) > 64 {
		return ""
	}
	for _, character := range body.ReasonCode {
		if !(character == '_' || (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9')) {
			return ""
		}
	}
	return body.ReasonCode
}

// etagOfAnswer reads the part ETag of the drive service's JSON answer ({"etag": "…"}); "" when there is none.
func etagOfAnswer(answer []byte) string {
	var body struct {
		ETag string `json:"etag"`
	}
	if json.Unmarshal(answer, &body) != nil {
		return ""
	}
	return body.ETag
}

// Upload PUTs staged snapshots to the drive service (proxy transfer only); uploads read only from the snapshots.
func (session *Session) Upload(items []UploadItem) ([]UploadOutcome, error) {
	state := session.drive
	if state == nil {
		return nil, ErrDriveOff
	}
	client := session.currentTransfer()
	if client == nil || state.Transfer != "proxy" {
		return nil, fmt.Errorf("no transfer proxy: read snapshots with GET …/drive/blobs/{sha256}")
	}
	outcomes := make([]UploadOutcome, len(items))
	work := make(chan int)
	var group sync.WaitGroup
	for worker := 0; worker < session.config.DriveTransferWorkers; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for index := range work {
				outcomes[index] = client.upload(session.lifetimeContext(), state, items[index])
			}
		}()
	}
	for index := range items {
		work <- index
	}
	close(work)
	group.Wait()
	return outcomes, nil
}

// prefetch downloads the blobs of changes that carry a URL and are not cached yet, in parallel (proxy transfer).
// Failures are reported per path; the apply step then reports the blob as needed.
func (session *Session) prefetch(state *DriveState, changes []DriveChange, result *PullResult) {
	client := session.currentTransfer()
	if client == nil || state.Transfer != "proxy" {
		return
	}
	wanted := map[string]DriveChange{}
	for _, change := range changes {
		if change.URL != "" && validSHA256(change.SHA256) && !state.hasBlob(change.SHA256) {
			wanted[change.SHA256] = change
		}
	}
	if len(wanted) == 0 {
		return
	}
	work := make(chan DriveChange)
	var group sync.WaitGroup
	var mutex sync.Mutex
	limit := int64(session.config.MaxFileBytes)
	for worker := 0; worker < session.config.DriveTransferWorkers; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for change := range work {
				if err := client.download(session.lifetimeContext(), state, change.SHA256, change.Size, change.URL, limit); err != nil {
					mutex.Lock()
					result.Failed = append(result.Failed, PathFailure{Path: change.Path, Reason: reasonOf(err)})
					mutex.Unlock()
				}
			}
		}()
	}
	for _, change := range wanted {
		work <- change
	}
	close(work)
	group.Wait()
}
