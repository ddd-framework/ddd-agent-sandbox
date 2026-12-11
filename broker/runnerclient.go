package main

// The broker's calls to a runner's internal port 8081: status (a sandbox-status token and a fresh nonce; the answer is
// signed with the runner's own key), bind, release, patch and the inspect reads (a sandbox-internal token bound to
// exactly that runner's key and boot, 60 s).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// RunnerInfo: what a runner says about itself.
type RunnerInfo struct {
	APIVersion      string          `json:"apiVersion,omitempty"`
	ContractVersion string          `json:"contractVersion,omitempty"`
	Toolkit         string          `json:"toolkit,omitempty"`
	ImageConfigHash string          `json:"imageConfigHash,omitempty"`
	Capabilities    map[string]bool `json:"capabilities,omitempty"`
}

// RunnerSandbox: the bound sandbox in a status answer (and the answer of PATCH).
type RunnerSandbox struct {
	SandboxID    string `json:"sandboxId"`
	Tenant       string `json:"tenant"`
	WorkspaceKey string `json:"workspaceKey"`
	Generation   int64  `json:"generation"`
	// RestoreState: none | running | done; the create and get answers carry it
	RestoreState string `json:"restoreState,omitempty"`
	// Restored: the runner's older flag (true from the start of restore on); read only when restoreState is missing
	Restored           *bool             `json:"restored,omitempty"`
	UID                *int64            `json:"uid,omitempty"`
	CreatedAt          string            `json:"createdAt,omitempty"`
	LastActivityAt     string            `json:"lastActivityAt,omitempty"`
	ExpiresAt          string            `json:"expiresAt,omitempty"`
	IdleTimeoutSeconds int               `json:"idleTimeoutSeconds,omitempty"`
	RunningExecs       int               `json:"runningExecs"`
	Memory             map[string]any    `json:"memory,omitempty"`
	Disk               map[string]any    `json:"disk,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	Limits             map[string]any    `json:"limits,omitempty"`
	// Receipt: the last receipt the runner accepted for this sandbox (a sandbox-receipt token)
	Receipt string `json:"receipt,omitempty"`
}

type RunnerStatus struct {
	State         string         `json:"state"`
	Draining      bool           `json:"draining,omitempty"`
	DrainingUntil string         `json:"drainingUntil,omitempty"`
	Runner        RunnerInfo     `json:"runner"`
	Limits        map[string]any `json:"limits,omitempty"`
	Sandbox       *RunnerSandbox `json:"sandbox,omitempty"`
	// the runner's identity: its in-memory public key (base64url), the key's fingerprint, its boot id, and whether it
	// refuses tokens without runner binding (RUNNER_REQUIRE_BOUND_TOKENS)
	RunnerKey            string `json:"runnerKey,omitempty"`
	RunnerKeyFingerprint string `json:"runnerKeyFingerprint,omitempty"`
	BootID               string `json:"bootId,omitempty"`
	RequireBoundTokens   bool   `json:"requireBoundTokens,omitempty"`
}

// statusProof: what the signature of a status answer proves.
type statusProof struct {
	// signed: the answer carries a valid signature of the key it names, over the nonce of this poll
	signed bool
	// bad: a signature header is present but does not verify (or the key, fingerprint or boot id is malformed)
	bad      bool
	identity RunnerIdentity
}

// runnerStatusSignatureHeader and runnerStatusContext: the signature of a status answer is Ed25519 over
// "sandbox-runner-status\n" + nonce + "\n" + body with the runner's key.
const (
	runnerStatusSignatureHeader = "X-Runner-Status-Signature"
	runnerStatusContext         = "sandbox-runner-status"
)

// bindRequest is the body of POST /internal/v1/bind.
type bindRequest struct {
	SandboxID          string            `json:"sandboxId"`
	Tenant             string            `json:"tenant"`
	WorkspaceKey       string            `json:"workspaceKey"`
	Env                map[string]string `json:"env,omitempty"`
	IdleTimeoutSeconds int               `json:"idleTimeoutSeconds"`
	ExpiresAt          string            `json:"expiresAt"`
	Generation         int64             `json:"generation"`
	Limits             *requestLimits    `json:"limits,omitempty"`
	Transfer           *bindTransfer     `json:"transfer,omitempty"`
	Network            map[string]string `json:"network"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	// Receipt: version 1 of the binding, signed with the receipt key (ledger.go)
	Receipt string `json:"receipt,omitempty"`
}

type bindTransfer struct {
	URL   string `json:"url,omitempty"`
	Token string `json:"token"`
}

type bindAnswer struct {
	SandboxID          string         `json:"sandboxId"`
	CreatedAt          string         `json:"createdAt,omitempty"`
	ExpiresAt          string         `json:"expiresAt,omitempty"`
	IdleTimeoutSeconds int            `json:"idleTimeoutSeconds,omitempty"`
	UID                *int64         `json:"uid,omitempty"`
	Workspace          string         `json:"workspace,omitempty"`
	Generation         int64          `json:"generation,omitempty"`
	RestoreState       string         `json:"restoreState,omitempty"`
	Limits             map[string]any `json:"limits,omitempty"`
	Runner             RunnerInfo     `json:"runner"`
}

type patchRequest struct {
	IdleTimeoutSeconds *int   `json:"idleTimeoutSeconds,omitempty"`
	ExpiresAt          string `json:"expiresAt,omitempty"`
	Generation         *int64 `json:"generation,omitempty"`
	// a pointer: {} (empty the metadata) is sent, an absent field is not
	Metadata *map[string]string `json:"metadata,omitempty"`
	Transfer *bindTransfer      `json:"transfer,omitempty"`
	// Receipt: the new version of the binding when the PATCH changes the ledger (expiry, generation)
	Receipt string `json:"receipt,omitempty"`
}

// runnerAnswerLimit: the most a runner's internal answer may hold (status, inspect reads); more is refused, never cut.
const runnerAnswerLimit = 8 << 20

// runnerError: a runner's refusal ({"error", "message"}) or a call without an answer (Status 0): dial true when
// nothing reached the runner, false when the outcome is unknown (the call may have been processed).
type runnerError struct {
	Status  int
	Code    string
	Message string
	Body    map[string]any
	dial    bool
}

func (err *runnerError) Error() string {
	return fmt.Sprintf("runner answered %d %s", err.Status, err.Code)
}

type runnerClient struct {
	keys *KeyRing
	http *http.Client
	now  func() time.Time
}

func newRunnerClient(keys *KeyRing) *runnerClient {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &runnerClient{keys: keys, http: &http.Client{Transport: transport}, now: time.Now}
}

// isDialError: nothing reached the runner (refused, no route, dial timeout); safe to retry or to try the next runner.
func isDialError(err error) bool {
	var opError *net.OpError
	if errors.As(err, &opError) && opError.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// call sends one call to a runner with an internal token bound to that runner's identity; without a known identity
// nothing is sent (fail closed).
func (client *runnerClient) call(ctx context.Context, address RunnerAddress, method, target string, body any, timeout time.Duration, answer any) error {
	token, err := client.keys.internalToken(address.Identity, client.now())
	if err != nil {
		return &runnerError{Status: 0, Code: "RUNNER_UNVERIFIED", Message: "the runner's key and boot are not known yet; nothing was sent", dial: true}
	}
	_, err = client.send(ctx, method, target, token, body, timeout, answer)
	return err
}

// send performs the call with a given token and answers the response header.
func (client *runnerClient) send(ctx context.Context, method, target, token string, body any, timeout time.Duration, answer any) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	attempt := func() (*http.Response, error) {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		request, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Accept", "application/json")
		if payload != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		return client.http.Do(request)
	}
	response, err := attempt()
	if err != nil && isDialError(err) && ctx.Err() == nil {
		// a fresh pod's first connection may be refused for a moment (kube-router): one more try
		select {
		case <-time.After(200 * time.Millisecond):
			response, err = attempt()
		case <-ctx.Done():
		}
	}
	if err != nil {
		return nil, &runnerError{Status: 0, Code: "UNREACHABLE", Message: "the runner did not answer", dial: isDialError(err)}
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, runnerAnswerLimit+1))
	if err != nil {
		return nil, &runnerError{Status: 0, Code: "UNREACHABLE", Message: "the runner's answer broke off"}
	}
	if len(content) > runnerAnswerLimit {
		return nil, &runnerError{Status: http.StatusBadGateway, Code: "RUNNER_ANSWER_TOO_LARGE", Message: "the runner's answer exceeds 8 MiB (ask for fewer entries with limit)"}
	}
	if response.StatusCode >= 300 {
		refusal := &runnerError{Status: response.StatusCode, Code: "RUNNER_ERROR", Message: "the runner refused the call"}
		var decoded map[string]any
		if json.Unmarshal(content, &decoded) == nil {
			refusal.Body = decoded
			if code, ok := decoded["error"].(string); ok {
				refusal.Code = code
			}
			if message, ok := decoded["message"].(string); ok {
				refusal.Message = message
			}
		}
		return response.Header, refusal
	}
	if answer == nil {
		return response.Header, nil
	}
	if raw, ok := answer.(*json.RawMessage); ok {
		*raw = append((*raw)[:0], content...)
		return response.Header, nil
	}
	if err := json.Unmarshal(content, answer); err != nil {
		return response.Header, &runnerError{Status: response.StatusCode, Code: "RUNNER_ERROR", Message: "the runner's answer is not the contract's JSON"}
	}
	return response.Header, nil
}

// status asks a runner for its state with a status token and a fresh 32-byte nonce, and checks the signature of the
// answer with the key the answer names (statusProof). An unsigned answer is no error: the caller decides.
func (client *runnerClient) status(ctx context.Context, address RunnerAddress) (*RunnerStatus, statusProof, error) {
	token, err := client.keys.statusToken(client.now())
	if err != nil {
		return nil, statusProof{}, &runnerError{Code: "RUNNER_UNVERIFIED", Message: err.Error(), dial: true}
	}
	nonce := randomToken(32)
	var raw json.RawMessage
	header, err := client.send(ctx, http.MethodGet, address.InternalURL+"/internal/v1/status?nonce="+nonce, token, nil, 1500*time.Millisecond, &raw)
	if err != nil {
		return nil, statusProof{}, err
	}
	status := &RunnerStatus{}
	if err := json.Unmarshal(raw, status); err != nil {
		return nil, statusProof{}, &runnerError{Code: "RUNNER_ERROR", Message: "the runner's answer is not the contract's JSON"}
	}
	if status.State == "" {
		return nil, statusProof{}, &runnerError{Code: "RUNNER_ERROR", Message: "status without state"}
	}
	return status, verifyStatusSignature(status, raw, nonce, header.Get(runnerStatusSignatureHeader)), nil
}

// verifyStatusSignature checks the signature of a status answer over the nonce and the exact body.
func verifyStatusSignature(status *RunnerStatus, body []byte, nonce, signatureText string) statusProof {
	if signatureText == "" {
		return statusProof{}
	}
	bad := statusProof{bad: true}
	signature, err := base64.RawURLEncoding.DecodeString(signatureText)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return bad
	}
	publicKey, err := base64.RawURLEncoding.DecodeString(status.RunnerKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return bad
	}
	if status.RunnerKeyFingerprint != keyFingerprint(publicKey) || len(status.BootID) < 16 || len(status.BootID) > 64 {
		return bad
	}
	message := append([]byte(runnerStatusContext+"\n"+nonce+"\n"), body...)
	if !ed25519.Verify(publicKey, message, signature) {
		return bad
	}
	return statusProof{signed: true, identity: RunnerIdentity{Fingerprint: status.RunnerKeyFingerprint, BootID: status.BootID}}
}

func (client *runnerClient) bind(ctx context.Context, address RunnerAddress, body *bindRequest) (*bindAnswer, error) {
	answer := &bindAnswer{}
	if err := client.call(ctx, address, http.MethodPost, address.InternalURL+"/internal/v1/bind", body, 30*time.Second, answer); err != nil {
		return nil, err
	}
	return answer, nil
}

func (client *runnerClient) release(ctx context.Context, address RunnerAddress, sandboxID string) (map[string]any, error) {
	answer := map[string]any{}
	err := client.call(ctx, address, http.MethodPost, address.InternalURL+"/internal/v1/sandboxes/"+url.PathEscape(sandboxID)+"/release", nil, 2*time.Minute, &answer)
	return answer, err
}

func (client *runnerClient) patch(ctx context.Context, address RunnerAddress, sandboxID string, body *patchRequest) (*RunnerSandbox, error) {
	answer := &RunnerSandbox{}
	if err := client.call(ctx, address, http.MethodPatch, address.InternalURL+"/internal/v1/sandboxes/"+url.PathEscape(sandboxID), body, 15*time.Second, answer); err != nil {
		return nil, err
	}
	return answer, nil
}

// inspect answers one administration read unchanged.
func (client *runnerClient) inspect(ctx context.Context, address RunnerAddress, sandboxID, kind string, query url.Values) (json.RawMessage, error) {
	target := address.InternalURL + "/internal/v1/sandboxes/" + url.PathEscape(sandboxID) + "/" + kind
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var answer json.RawMessage
	if err := client.call(ctx, address, http.MethodGet, target, nil, 15*time.Second, &answer); err != nil {
		return nil, err
	}
	return answer, nil
}
