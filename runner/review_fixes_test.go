package main

// Tests of the corrections after the review round of 0.7 (agent-sandbox-service/03-review-fixes.md, lane Runner).
// Each one failed on the code before its fix.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// waitUntil polls condition every 10 ms for up to 10 s.
func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (sr *serviceRunner) restoreEmpty(sandbox string) {
	sr.t.Helper()
	if status, answer, _ := sr.do(sr.public, "POST", "/v1/sandboxes/"+sandbox+"/restore", sr.dataToken(sandbox, nil), map[string]any{}); status != 200 {
		sr.t.Fatalf("restore: %d %v", status, answer)
	}
}

// in mode both the routes without a token never see a bound sandbox.
func TestReviewDirectRoutesDoNotSeeABoundSandbox(t *testing.T) {
	sr := newServiceRunner(t, ModeBoth, nil)
	sr.mustBind("sbx_a", nil)
	sr.restoreEmpty("sbx_a")
	if status, answer := sr.call("GET", "/v1/sessions", nil); status != 200 || len(answer["sessions"].([]any)) != 0 {
		t.Fatalf("direct listing shows the sandbox: %d %v", status, answer)
	}
	for _, route := range []struct{ method, path string }{
		{"POST", "/v1/sessions/sbx_a/exec"},
		{"GET", "/v1/sessions/sbx_a/manifest"},
		{"GET", "/v1/sessions/sbx_a/files/x"},
		{"GET", "/v1/sessions/sbx_a/execs"},
		{"GET", "/v1/sessions/sbx_a/drive/status"},
		{"DELETE", "/v1/sessions/sbx_a"},
	} {
		if status, answer := sr.call(route.method, route.path, map[string]any{"command": "true"}); status != 404 {
			t.Fatalf("%s %s: %d %v", route.method, route.path, status, answer)
		}
	}
	if sr.runner.boundSession() == nil {
		t.Fatal("the direct DELETE released the sandbox")
	}
	// the token route still serves it
	if status, answer, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", sr.dataToken("sbx_a", nil), nil); status != 200 {
		t.Fatalf("token route: %d %v", status, answer)
	}
	// and a direct session after the release is served as before (the way back)
	sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil)
	direct := sr.claim("direct-space")
	if answer := sr.exec(direct, map[string]any{"command": "echo direct"}); strings.TrimSpace(stdoutHead(answer)) != "direct" {
		t.Fatalf("direct exec: %v", answer)
	}
	if status, answer := sr.call("GET", "/v1/sessions", nil); status != 200 || len(answer["sessions"].([]any)) != 1 {
		t.Fatalf("direct listing: %d %v", status, answer)
	}
	sr.call("DELETE", "/v1/sessions/"+direct, nil)
}

// a sandbox bound without transfer has none; it never inherits the static transfer of direct mode.
func TestReviewSandboxDoesNotInheritTheStaticTransfer(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {}))
	defer proxy.Close()
	sr := newServiceRunner(t, ModeBoth, func(config *Config) {
		base := filepath.Dir(config.Workspace)
		config.DriveStateDir = filepath.Join(base, "drive-state")
		config.DriveSocket = filepath.Join(base, "drive.sock")
		config.Path = filepath.Dir(testExecutable) + ":" + config.Path
		config.TransferProxyURL, config.TransferProxyToken = proxy.URL, "static-credential"
	})
	static, err := newTransferClient(sr.runner.config)
	if err != nil || static == nil {
		t.Fatal("static transfer client", err)
	}
	sr.runner.transfer = static
	answer := sr.mustBind("sbx_n", nil)
	if answer["runner"].(map[string]any)["capabilities"].(map[string]any)["transfer"].(bool) {
		t.Fatalf("a sandbox without transfer reports one: %v", answer["runner"])
	}
	if _, transfer := sr.current(); transfer != nil {
		t.Fatal("the sandbox holds the static transfer client")
	}
	status, restored, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_n/restore", sr.dataToken("sbx_n", nil),
		map[string]any{"mode": "drive", "drive": map[string]any{"spaceId": 7}})
	if status != 200 || restored["transfer"] != "stream" {
		t.Fatalf("drive restore of a sandbox without transfer: %d %v", status, restored)
	}
	sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_n/release", sr.internalToken(), nil)
	// a direct session keeps the static transfer
	sr.claim("direct-space")
	if _, transfer := sr.current(); transfer != static {
		t.Fatal("a direct session lost the static transfer client")
	}
}

// signalingBody signals at its first read: the handler has resolved the session and now reads the body.
type signalingBody struct {
	io.ReadCloser
	once    sync.Once
	reading chan struct{}
}

func (body *signalingBody) Read(buffer []byte) (int, error) {
	body.once.Do(func() { close(body.reading) })
	return body.ReadCloser.Read(buffer)
}

// a PATCH delayed past a release and a new bind (same sandbox id) must not put its transfer token into
// the new binding; it answers 410 and changes nothing.
func TestReviewDelayedPatchDoesNotReplaceTheTransferOfANewBind(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	reading := make(chan struct{})
	internal := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPatch {
			request.Body = &signalingBody{ReadCloser: request.Body, reading: reading}
		}
		InternalHandler(sr.runner).ServeHTTP(writer, request)
	}))
	defer internal.Close()
	sr.mustBind("sbx_p", map[string]any{"transfer": map[string]string{"url": "http://transfer.test:8080", "token": "first"}})

	bodyReader, bodyWriter := io.Pipe()
	request, _ := http.NewRequest("PATCH", internal.URL+"/internal/v1/sandboxes/sbx_p", bodyReader)
	request.Header.Set("Authorization", "Bearer "+sr.internalToken())
	answered := make(chan *http.Response, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			answered <- nil
			return
		}
		answered <- response
	}()
	bodyWriter.Write([]byte(`{"transfer":`))
	<-reading
	// the handler holds the old session; the sandbox is released and bound again (same id, a new transfer)
	if status, _, _ := sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_p/release", sr.internalToken(), nil); status != 200 {
		t.Fatalf("release: %d", status)
	}
	sr.mustBind("sbx_p", map[string]any{"transfer": map[string]string{"url": "http://transfer.test:8080", "token": "second-bind"}})
	bodyWriter.Write([]byte(`{"token":"stale"}}`))
	bodyWriter.Close()
	response := <-answered
	if response == nil {
		t.Fatal("PATCH failed")
	}
	response.Body.Close()
	if response.StatusCode != http.StatusGone {
		t.Fatalf("delayed PATCH: %d", response.StatusCode)
	}
	if _, transfer := sr.current(); transfer == nil || transfer.token != "second-bind" {
		t.Fatal("the delayed PATCH replaced the transfer token of the new bind")
	}
	// a PATCH with a transfer and a generation below the sandbox's is refused (409), nothing changes
	sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_p", sr.internalToken(), map[string]any{"generation": 5})
	status, answer, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_p", sr.internalToken(),
		map[string]any{"generation": 4, "transfer": map[string]string{"token": "older"}})
	if status != http.StatusConflict || answer["error"] != "GENERATION_STALE" {
		t.Fatalf("stale generation: %d %v", status, answer)
	}
	if _, transfer := sr.current(); transfer.token != "second-bind" {
		t.Fatal("a PATCH of an older generation replaced the transfer token")
	}
}

// exec start and drive routes wait for the end of restore (409 NOT_RESTORED); files stay
// open; the internal status and bind report restoreState.
func TestReviewExecAndDriveWaitForRestore(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	answer := sr.mustBind("sbx_r", nil)
	if answer["restoreState"] != RestoreNone {
		t.Fatalf("bind restoreState: %v", answer)
	}
	token := sr.dataToken("sbx_r", nil)
	start := map[string]any{"command": "echo hi", "waitSeconds": 10}
	if status, refused, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_r/execs", token, start); status != 409 || refused["error"] != "NOT_RESTORED" {
		t.Fatalf("exec before restore: %d %v", status, refused)
	}
	if status, refused, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_r/execs", token, map[string]any{"command": "sleep 1", "background": true}); status != 409 || refused["error"] != "NOT_RESTORED" {
		t.Fatalf("job before restore: %d %v", status, refused)
	}
	if status, refused, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_r/drive/status", token, nil); status != 409 || refused["error"] != "NOT_RESTORED" {
		t.Fatalf("drive before restore: %d %v", status, refused)
	}
	if status, written, _ := sr.do(sr.public, "PUT", "/v1/sandboxes/sbx_r/files/big.bin", token, []byte("payload")); status != 200 {
		t.Fatalf("file before restore: %d %v", status, written)
	}
	statusOf := func() string {
		_, view, _ := sr.do(sr.internal, "GET", "/internal/v1/status", sr.internalToken(), nil)
		return view["sandbox"].(map[string]any)["restoreState"].(string)
	}
	if state := statusOf(); state != RestoreNone {
		t.Fatalf("status restoreState: %q", state)
	}
	// while a restore runs: exec still refused, a second restore answers ALREADY_RESTORED, status says running
	session := sr.runner.boundSession()
	if !session.service.beginRestore() {
		t.Fatal("beginRestore")
	}
	if status, _, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_r/execs", token, start); status != 409 {
		t.Fatalf("exec while restoring: %d", status)
	}
	if status, refused, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_r/restore", token, map[string]any{}); status != 409 || refused["error"] != "ALREADY_RESTORED" {
		t.Fatalf("restore while restoring: %d %v", status, refused)
	}
	if state := statusOf(); state != RestoreRunning {
		t.Fatalf("status while restoring: %q", state)
	}
	session.service.finishRestore()
	if state := statusOf(); state != RestoreDone {
		t.Fatalf("status after restore: %q", state)
	}
	if status, started, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_r/execs", token, start); status != 201 || started["state"] != ExecStateFinished {
		t.Fatalf("exec after restore: %d %v", status, started)
	}
	// a repeated bind reports the state as well
	if status, again := sr.bind(map[string]any{"sandboxId": "sbx_r", "tenant": "tenant-a", "workspaceKey": "space-sbx_r"}); status != 200 || again["restoreState"] != RestoreDone {
		t.Fatalf("repeated bind: %d %v", status, again)
	}
}

// the limits of a released sandbox do not stay: a direct claim checks its inline files against the
// pod's limits.
func TestReviewDirectClaimAfterASandboxUsesThePodLimits(t *testing.T) {
	sr := newServiceRunner(t, ModeBoth, nil)
	sr.mustBind("sbx_l", map[string]any{"limits": map[string]any{"workspaceBytes": 1 << 20}})
	if config, _ := sr.current(); config.QuotaBytes != 1<<20 {
		t.Fatalf("sandbox quota: %d", config.QuotaBytes)
	}
	sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_l/release", sr.internalToken(), nil)
	status, answer := sr.call("POST", "/v1/sessions", map[string]any{"workspaceKey": "direct", "files": []map[string]any{
		{"path": "two.bin", "contentBase64": bytes.Repeat([]byte("x"), 2<<20)}}})
	if status != http.StatusCreated {
		t.Fatalf("direct claim with 2 MiB after a 1 MiB sandbox: %d %v", status, answer)
	}
	if config, _ := sr.current(); config.QuotaBytes != sr.runner.config.QuotaBytes {
		t.Fatalf("direct session quota: %d", config.QuotaBytes)
	}
	sr.call("DELETE", "/v1/sessions/"+answer["sessionId"].(string), nil)
}

// the reaper sees a deadline a PATCH extended after its first look.
func TestReviewReaperKeepsADeadlineExtendedMeanwhile(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_d", map[string]any{"maxLifetimeSeconds": 1})
	session := sr.runner.boundSession()
	waitUntil(t, "the deadline", func() bool { return !time.Now().Before(session.service.lifetime().deadline) })
	patched := 0
	reapBeforeRelease = func() {
		status, _, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_d", sr.internalToken(), map[string]any{"extendLifetimeSeconds": 600})
		patched = status
	}
	defer func() { reapBeforeRelease = func() {} }()
	sr.runner.ReapIdle()
	if patched != 200 {
		t.Fatalf("PATCH: %d", patched)
	}
	if sr.runner.boundSession() != session {
		t.Fatal("the reaper released a sandbox whose deadline was extended")
	}
}

// a repeated bind while the sandbox is being released is refused, not confirmed as ready.
func TestReviewRepeatedBindDuringReleaseIsRefused(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_b", nil)
	sr.runner.mutex.Lock()
	sr.runner.state = StateReleasing
	sr.runner.mutex.Unlock()
	status, answer := sr.bind(map[string]any{"sandboxId": "sbx_b", "tenant": "tenant-a", "workspaceKey": "space-sbx_b"})
	sr.runner.mutex.Lock()
	sr.runner.state = StateBusy
	sr.runner.mutex.Unlock()
	if status != http.StatusServiceUnavailable || answer["error"] != "RUNNER_BUSY" {
		t.Fatalf("bind during the release: %d %v", status, answer)
	}
	// while busy, the same bind is idempotent
	if status, answer := sr.bind(map[string]any{"sandboxId": "sbx_b", "tenant": "tenant-a", "workspaceKey": "space-sbx_b"}); status != 200 || answer["created"] != false {
		t.Fatalf("repeated bind: %d %v", status, answer)
	}
}

// retention counts by the order execs ended: a long exec that ends after many short ones keeps its
// output lines.
func TestReviewRetentionByEndOrder(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("retention")
	long := es.start(session, map[string]any{"shell": "long", "command": "while [ ! -f go ]; do sleep 0.05; done; echo long-output"})
	longID := long["execId"].(string)
	for index := 0; index < FinishedEventRingsKept+2; index++ {
		short := es.start(session, map[string]any{"command": "echo short", "waitSeconds": 20})
		es.waitFinished(session, short["execId"].(string))
	}
	es.start(session, map[string]any{"command": "touch go", "waitSeconds": 20})
	es.waitFinished(session, longID)
	events := es.follow(session, longID, 0, 5)
	if !strings.Contains(stdoutOf(events), "long-output") {
		t.Fatalf("the exec that ended last lost its output lines: %v", events)
	}
}

// an exec's drive requests have a budget; past it the CLI call is refused at once, and an old finished
// exec keeps its request lines without payloads.
func TestReviewDriveRequestBudget(t *testing.T) {
	run := &execRun{timer: newPausableTimer(time.Hour), signal: make(chan struct{}, 1)}
	defer run.timer.Stop()
	for index := 0; index < EventRequestsMax; index++ {
		if !run.addRequest(&driveRequest{ID: "dr_" + randomHex(4), Verb: "pull", Payload: map[string]any{}}, time.Now()) {
			t.Fatalf("request %d refused below the budget", index)
		}
	}
	if run.addRequest(&driveRequest{ID: "dr_over", Verb: "pull", Payload: map[string]any{}}, time.Now()) {
		t.Fatal("a request above EventRequestsMax was added")
	}
	if len(run.pendingViews()) != EventRequestsMax {
		t.Fatalf("pending: %d", len(run.pendingViews()))
	}
	// the byte budget
	bytesRun := &execRun{timer: newPausableTimer(time.Hour), signal: make(chan struct{}, 1)}
	defer bytesRun.timer.Stop()
	big := map[string]any{"items": strings.Repeat("x", 300<<10)}
	added := 0
	for bytesRun.addRequest(&driveRequest{ID: "dr_" + randomHex(4), Verb: "pin", Payload: big}, time.Now()) {
		added++
	}
	if added != 3 || bytesRun.eventLog().pinnedBytes > EventPinnedBytes {
		t.Fatalf("byte budget: %d requests, %d bytes", added, bytesRun.eventLog().pinnedBytes)
	}
	bytesRun.timer.mutex.Lock()
	paused := bytesRun.timer.paused
	bytesRun.timer.mutex.Unlock()
	if paused != added {
		t.Fatalf("a refused request left the timer paused: %d pauses for %d requests", paused, added)
	}
	log := bytesRun.eventLog()
	log.finish(map[string]any{"status": "OK"})
	log.dropOutput()
	if log.pinnedBytes > 4<<10 {
		t.Fatalf("an old finished exec keeps %d bytes of request lines", log.pinnedBytes)
	}
	batch := log.read(0)
	if len(batch.lines) != added+1 || !strings.Contains(string(batch.lines[0]), `"requestId"`) || strings.Contains(string(batch.lines[0]), "payload") {
		t.Fatalf("compacted request lines: %s", batch.lines)
	}
}

// a drive request becomes visible (exec view, continue) only after its request event exists and the
// timer is paused.
func TestReviewDriveRequestVisibleOnlyAfterItsEvent(t *testing.T) {
	run := &execRun{timer: newPausableTimer(time.Hour), signal: make(chan struct{}, 1)}
	defer run.timer.Stop()
	log := run.eventLog()
	log.mutex.Lock()
	done := make(chan bool, 1)
	go func() {
		done <- run.addRequest(&driveRequest{ID: "dr_v", Verb: "pull", Payload: map[string]any{}}, time.Now())
	}()
	// while the event cannot be written, nobody may see the request
	visible := false
	for deadline := time.Now().Add(300 * time.Millisecond); time.Now().Before(deadline) && !visible; time.Sleep(5 * time.Millisecond) {
		if run.mutex.TryLock() {
			visible = len(run.pending) > 0
			run.mutex.Unlock()
		}
	}
	log.mutex.Unlock()
	if visible {
		t.Fatal("the request was visible before its request event")
	}
	if !<-done {
		t.Fatal("addRequest refused")
	}
	if batch := log.read(0); len(batch.lines) != 1 || !strings.Contains(string(batch.lines[0]), `"dr_v"`) {
		t.Fatalf("request event: %s", batch.lines)
	}
	run.timer.mutex.Lock()
	paused := run.timer.paused
	run.timer.mutex.Unlock()
	if paused != 1 || len(run.pendingViews()) != 1 {
		t.Fatalf("paused %d, pending %d", paused, len(run.pendingViews()))
	}
}

// continue is repeatable: ids answered before give 202 without effect; ids that never existed stay 400.
func TestReviewContinueIsRepeatable(t *testing.T) {
	tr := newDriveRunner(t, nil)
	es := newExecServer(tr)
	session, _ := tr.claimDrive(driveClaimBody())
	tr.putBlob(session, "alpha\n")
	tr.call("POST", "/v1/sessions/"+session+"/drive/materialize", map[string]any{"items": []any{}})
	answer := es.start(session, map[string]any{"command": "drive pull && echo after-pull", "waitSeconds": 20})
	if answer["state"] != ExecStatePaused {
		t.Fatalf("expected a pause: %v", answer)
	}
	execID := answer["execId"].(string)
	requestID := answer["requests"].([]any)[0].(map[string]any)["requestId"]
	responses := map[string]any{"responses": []map[string]any{{"requestId": requestID, "ok": true}}}
	path := "/v1/sandboxes/" + session + "/execs/" + execID + "/continue"
	if status, continued := es.call("POST", path, responses); status != http.StatusAccepted {
		t.Fatalf("continue: %d %v", status, continued)
	}
	if status, again := es.call("POST", path, responses); status != http.StatusAccepted {
		t.Fatalf("repeated continue: %d %v", status, again)
	}
	events := es.follow(session, execID, 0, 5)
	resumed := 0
	for _, event := range events {
		if event["type"] == EventResumed {
			resumed++
		}
	}
	if resumed != 1 || !strings.Contains(stdoutOf(events), "after-pull") {
		t.Fatalf("resumed %d times: %v", resumed, events)
	}
	// after the end, too
	if status, again := es.call("POST", path, responses); status != http.StatusAccepted {
		t.Fatalf("continue after the end: %d %v", status, again)
	}
	if status, _ := es.call("POST", path, map[string]any{"responses": []map[string]any{{"requestId": "dr_never", "ok": true}}}); status != http.StatusBadRequest {
		t.Fatalf("unknown id: %d", status)
	}
}

// a start with a clientExecId starts once; repeats (also concurrent ones) answer 200 with the same exec.
func TestReviewClientExecIDStartsOnce(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("client-exec")
	path := "/v1/sandboxes/" + session + "/execs"
	body := map[string]any{"command": "echo run >> runs.txt", "clientExecId": "k_1", "waitSeconds": 20}
	status, first := es.call("POST", path, body)
	if status != http.StatusCreated {
		t.Fatalf("first start: %d %v", status, first)
	}
	status, second := es.call("POST", path, body)
	if status != http.StatusOK || second["execId"] != first["execId"] || second["state"] != ExecStateFinished {
		t.Fatalf("repeat: %d %v", status, second)
	}
	// concurrent repeats of a new key: one start
	var group sync.WaitGroup
	var mutex sync.Mutex
	statuses := map[int]int{}
	ids := map[string]bool{}
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			status, answer := es.call("POST", path, map[string]any{"command": "echo run >> runs.txt", "clientExecId": "k_2",
				"shell": "other", "waitSeconds": 20})
			mutex.Lock()
			statuses[status]++
			ids[answer["execId"].(string)] = true
			mutex.Unlock()
		}()
	}
	group.Wait()
	if statuses[http.StatusCreated] != 1 || statuses[http.StatusOK] != 7 || len(ids) != 1 {
		t.Fatalf("concurrent repeats: %v %v", statuses, ids)
	}
	answer := tr.exec(session, map[string]any{"command": "wc -l < runs.txt"})
	if strings.TrimSpace(stdoutHead(answer)) != "2" {
		t.Fatalf("commands run: %q", stdoutHead(answer))
	}
	if status, refused := es.call("POST", path, map[string]any{"command": "true", "clientExecId": "no spaces"}); status != 400 {
		t.Fatalf("invalid clientExecId: %d %v", status, refused)
	}
	// a start that was refused frees its key: the repeat starts
	es.start(session, map[string]any{"shell": "busy", "command": "sleep 3"})
	if status, _ := es.call("POST", path, map[string]any{"shell": "busy", "command": "echo again", "clientExecId": "k_3"}); status != http.StatusConflict {
		t.Fatalf("busy shell: %d", status)
	}
	if status, answer := es.call("POST", path, map[string]any{"command": "echo again", "clientExecId": "k_3"}); status != http.StatusCreated {
		t.Fatalf("start after a refused one: %d %v", status, answer)
	}
}

// a JSON body has a read deadline, data after the value is refused, an oversized body is 413.
func TestReviewJSONBodies(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("bodies")
	path := es.server.URL + "/v1/sandboxes/" + session + "/execs"
	post := func(body []byte) (int, map[string]any) {
		response, err := http.Post(path, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var answer map[string]any
		json.NewDecoder(response.Body).Decode(&answer)
		return response.StatusCode, answer
	}
	if status, answer := post([]byte(`{"command":"echo one"} {"command":"echo two"}`)); status != 400 || answer["error"] != "INVALID_BODY" {
		t.Fatalf("trailing data: %d %v", status, answer)
	}
	if status, answer := post([]byte(`{"command":"` + strings.Repeat("x", 1<<20) + `"}`)); status != 413 || answer["error"] != "BODY_TOO_LARGE" {
		t.Fatalf("oversized body: %d %v", status, answer)
	}
	// a client that stops sending in the middle of the body: the call ends at the read deadline
	jsonReadTimeout = 300 * time.Millisecond
	defer func() { jsonReadTimeout = 60 * time.Second }()
	bodyReader, bodyWriter := io.Pipe()
	defer bodyWriter.Close()
	request, _ := http.NewRequest("POST", path, bodyReader)
	client := &http.Client{Timeout: 10 * time.Second}
	started := time.Now()
	go bodyWriter.Write([]byte(`{"command":`))
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("the slow body held the call: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != 400 || time.Since(started) > 5*time.Second {
		t.Fatalf("slow body: %d after %v", response.StatusCode, time.Since(started))
	}
}

// iat and jti are required.
func TestReviewTokenNeedsIssuedAtAndID(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_t", nil)
	for _, claim := range []string{"iat", "jti"} {
		token := sr.dataToken("sbx_t", func(claims map[string]any) { delete(claims, claim) })
		if status, answer, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_t/manifest", token, nil); status != 401 || answer["error"] != "TOKEN_INVALID" {
			t.Fatalf("token without %s: %d %v", claim, status, answer)
		}
	}
}

// PHP lane (open question b): drive status names the tools' mode and that the shell sees the mount read-only.
func TestReviewDriveStatusNamesToolsAndShellMode(t *testing.T) {
	out := renderStatus(DriveStatus{Mounts: []MountView{{Name: "library", Mode: "READ_WRITE", Streamed: true}}}, false)
	if !strings.Contains(out, "mount drivespaces/library · tools: read_write · shell: read-only · ") {
		t.Fatalf("drive status: %q", out)
	}
}
