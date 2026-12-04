package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// execServer mounts the exec routes of the service mode below /v1/sandboxes/{id}, with the session resolved as the
// direct routes do (the token check of the service mode is R1's and not part of these tests).
type execServer struct {
	tr     *testRunner
	server *httptest.Server
}

func newExecServer(tr *testRunner) *execServer {
	api := &API{runner: tr.runner}
	mux := http.NewServeMux()
	for _, route := range api.execRoutes() {
		handler := route.Handler
		mux.HandleFunc(route.Method+" /v1/sandboxes/{id}"+route.Path, func(writer http.ResponseWriter, request *http.Request) {
			session, end, ok := api.session(writer, request)
			if !ok {
				return
			}
			defer end()
			handler(writer, request, session)
		})
	}
	server := httptest.NewServer(mux)
	tr.t.Cleanup(server.Close)
	return &execServer{tr: tr, server: server}
}

func (es *execServer) call(method, path string, body any) (int, map[string]any) {
	es.tr.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, _ := http.NewRequest(method, es.server.URL+path, reader)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		es.tr.t.Fatal(err)
	}
	defer response.Body.Close()
	var answer map[string]any
	json.NewDecoder(response.Body).Decode(&answer)
	return response.StatusCode, answer
}

func (es *execServer) start(session string, body map[string]any) map[string]any {
	es.tr.t.Helper()
	status, answer := es.call("POST", "/v1/sandboxes/"+session+"/execs", body)
	if status != http.StatusCreated {
		es.tr.t.Fatalf("start: %d %v", status, answer)
	}
	return answer
}

// timedLine is one event line and when it arrived.
type timedLine struct {
	fields map[string]any
	at     time.Time
}

// events reads one events call to its end.
func (es *execServer) events(ctx context.Context, session, execID string, after int64, wait int) ([]timedLine, http.Header, error) {
	url := fmt.Sprintf("%s/v1/sandboxes/%s/execs/%s/events?after=%d&waitSeconds=%d", es.server.URL, session, execID, after, wait)
	request, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, response.Header, fmt.Errorf("status %d", response.StatusCode)
	}
	lines := []timedLine{}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		var fields map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &fields); err != nil {
			return lines, response.Header, err
		}
		lines = append(lines, timedLine{fields: fields, at: time.Now()})
	}
	return lines, response.Header, scanner.Err()
}

// follow reads events calls from after until the end line says exit; answers every line but heartbeat and end.
func (es *execServer) follow(session, execID string, after int64, wait int) []map[string]any {
	es.tr.t.Helper()
	collected := []map[string]any{}
	for calls := 0; calls < 200; calls++ {
		lines, _, err := es.events(context.Background(), session, execID, after, wait)
		if err != nil {
			es.tr.t.Fatalf("events: %v", err)
		}
		if len(lines) == 0 || lines[len(lines)-1].fields["type"] != EventEnd {
			es.tr.t.Fatalf("events call without end line: %v", lines)
		}
		for _, line := range lines {
			if line.fields["type"] != EventHeartbeat && line.fields["type"] != EventEnd {
				collected = append(collected, line.fields)
			}
		}
		end := lines[len(lines)-1].fields
		after = int64(end["next"].(float64))
		if end["reason"] == "exit" {
			return collected
		}
	}
	es.tr.t.Fatal("the exec did not end")
	return nil
}

func stdoutOf(events []map[string]any) string {
	var out strings.Builder
	for _, event := range events {
		if event["type"] == EventStdout {
			out.WriteString(event["data"].(string))
		}
	}
	return out.String()
}

func resultOf(view map[string]any) map[string]any {
	result, _ := view["result"].(map[string]any)
	return result
}

func (es *execServer) waitFinished(session, execID string) map[string]any {
	es.tr.t.Helper()
	for attempt := 0; attempt < 400; attempt++ {
		_, view := es.call("GET", "/v1/sandboxes/"+session+"/execs/"+execID, nil)
		if view["state"] == ExecStateFinished {
			return view
		}
		time.Sleep(25 * time.Millisecond)
	}
	es.tr.t.Fatal("the exec did not finish")
	return nil
}

func TestExecResourceShortCommandFinishesInTheStartCall(t *testing.T) {
	// the configuration a bind sets: the service ceiling also in the foreground
	tr := newTestRunner(t, func(config *Config) { *config = limitedConfig(*config, SandboxLimits{}) })
	es := newExecServer(tr)
	session := tr.claim("execs")
	answer := es.start(session, map[string]any{"command": "echo hi; echo oops >&2", "waitSeconds": 10})
	result := resultOf(answer)
	if answer["state"] != ExecStateFinished || result["status"] != ExecOK || stdoutHead(result) != "hi\n" {
		t.Fatalf("start: %v", answer)
	}
	execID := answer["execId"].(string)
	if _, view := es.call("GET", "/v1/sandboxes/"+session+"/execs/"+execID, nil); view["state"] != ExecStateFinished || resultOf(view)["status"] != ExecOK {
		t.Fatalf("view: %v", view)
	}
	lines, header, err := es.events(context.Background(), session, execID, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if header.Get("Content-Type") != "application/x-ndjson" || header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: %v", header)
	}
	types := []string{}
	for _, line := range lines {
		types = append(types, line.fields["type"].(string))
	}
	if !strings.HasSuffix(strings.Join(types, ","), "exit,end") || lines[len(lines)-1].fields["reason"] != "exit" ||
		int64(lines[len(lines)-1].fields["next"].(float64)) != int64(answer["lastSeq"].(float64)) {
		t.Fatalf("lines: %v", lines)
	}
	// unknown exec, bad cursor, bad wait
	if status, answer := es.call("GET", "/v1/sandboxes/"+session+"/execs/x_nope", nil); status != http.StatusNotFound || answer["error"] != "EXEC_NOT_FOUND" {
		t.Fatalf("unknown exec: %d %v", status, answer)
	}
	for _, query := range []string{"after=-1", "after=999", "waitSeconds=61", "waitSeconds=x"} {
		if status, _ := es.call("GET", "/v1/sandboxes/"+session+"/execs/"+execID+"/events?"+query, nil); status != http.StatusBadRequest {
			t.Fatalf("%s: %d", query, status)
		}
	}
	// the service ceiling is 1800 s also in the foreground
	if status, answer := es.call("POST", "/v1/sandboxes/"+session+"/execs", map[string]any{"command": "true", "timeoutSeconds": 1800}); status != http.StatusCreated {
		t.Fatalf("1800 s foreground: %d %v", status, answer)
	}
	if status, _ := es.call("POST", "/v1/sandboxes/"+session+"/execs", map[string]any{"command": "true", "timeoutSeconds": 1801}); status != http.StatusBadRequest {
		t.Fatalf("1801 s: %d", status)
	}
	if status, _ := es.call("POST", "/v1/sandboxes/"+session+"/execs", map[string]any{"command": "true", "waitSeconds": 61}); status != http.StatusBadRequest {
		t.Fatalf("waitSeconds 61: %d", status)
	}
	// the list: newest first, with the command
	status, list := es.call("GET", "/v1/sandboxes/"+session+"/execs?limit=10", nil)
	execs := list["execs"].([]any)
	if status != http.StatusOK || len(execs) != 2 || execs[1].(map[string]any)["command"] != "echo hi; echo oops >&2" {
		t.Fatalf("list: %d %v", status, list)
	}
}

func TestExecEventsResumeAtEveryCursor(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("execs")
	answer := es.start(session, map[string]any{"command": "for i in 1 2 3 4 5 6; do echo line$i; echo err$i >&2; sleep 0.1; done"})
	execID := answer["execId"].(string)
	// followed live with short calls
	full := es.follow(session, execID, 0, 1)
	if got := stdoutOf(full); got != "line1\nline2\nline3\nline4\nline5\nline6\n" {
		t.Fatalf("stdout from the events: %q", got)
	}
	last := seqOf(full[len(full)-1])
	if full[len(full)-1]["type"] != EventExit {
		t.Fatalf("last line: %v", full[len(full)-1])
	}
	for index, event := range full {
		if seqOf(event) != int64(index)+1 {
			t.Fatalf("seq %d at %d", seqOf(event), index)
		}
	}
	// reconnect at every cursor: exactly the rest, in order
	for cursor := int64(0); cursor <= last; cursor++ {
		rest := es.follow(session, execID, cursor, 1)
		if len(rest) != int(last-cursor) {
			t.Fatalf("cursor %d: %d lines", cursor, len(rest))
		}
		for index, event := range rest {
			if seqOf(event) != cursor+int64(index)+1 || event["type"] != full[cursor+int64(index)]["type"] {
				t.Fatalf("cursor %d: %v", cursor, event)
			}
		}
	}
}

func TestExecEventsHeartbeatAndGap(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("execs")
	previous := eventHeartbeatInterval
	eventHeartbeatInterval = 400 * time.Millisecond
	t.Cleanup(func() { eventHeartbeatInterval = previous })
	answer := es.start(session, map[string]any{"command": "sleep 3; echo late"})
	execID := answer["execId"].(string)
	started := time.Now()
	lines, _, err := es.events(context.Background(), session, execID, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(started)
	heartbeats := []time.Time{}
	for _, line := range lines {
		if line.fields["type"] == EventHeartbeat {
			if _, hasSeq := line.fields["seq"]; hasSeq || line.fields["t"] == nil {
				t.Fatalf("heartbeat line: %v", line.fields)
			}
			heartbeats = append(heartbeats, line.at)
		}
	}
	end := lines[len(lines)-1].fields
	if end["type"] != EventEnd || end["reason"] != "waitElapsed" || end["next"].(float64) != 0 {
		t.Fatalf("end: %v", end)
	}
	if elapsed < 1900*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("the call took %v for waitSeconds=2", elapsed)
	}
	// every 400 ms without output: 4 heartbeats in 2 s, the first not before 400 ms
	if len(heartbeats) < 3 || len(heartbeats) > 5 || heartbeats[0].Sub(started) < 350*time.Millisecond {
		t.Fatalf("heartbeats: %d, first after %v", len(heartbeats), heartbeats[0].Sub(started))
	}
	for index := 1; index < len(heartbeats); index++ {
		if gap := heartbeats[index].Sub(heartbeats[index-1]); gap < 300*time.Millisecond || gap > 700*time.Millisecond {
			t.Fatalf("heartbeat spacing %v", gap)
		}
	}
	es.waitFinished(session, execID)

	// more than the 2 MiB ring: a reader from the start gets a gap first, and dropped + delivered = everything
	total := 3_000_000
	answer = es.start(session, map[string]any{"command": fmt.Sprintf("head -c %d /dev/zero | tr '\\0' a", total), "waitSeconds": 30})
	if answer["state"] != ExecStateFinished {
		t.Fatalf("big output: %v", answer)
	}
	events := es.follow(session, answer["execId"].(string), 0, 5)
	if events[0]["type"] != EventGap || events[0]["from"].(float64) != 1 {
		t.Fatalf("first line: %v", events[0])
	}
	delivered := len(stdoutOf(events))
	if int(events[0]["droppedBytes"].(float64))+delivered != total || delivered > EventRingBytes {
		t.Fatalf("dropped %v + delivered %d != %d", events[0]["droppedBytes"], delivered, total)
	}
	if events[len(events)-1]["type"] != EventExit || resultOf(map[string]any{"result": events[len(events)-1]["result"]})["spillPath"] == nil {
		t.Fatalf("exit line without spill path: %v", events[len(events)-1])
	}
}

func TestExecSurvivesAClosedConnection(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("execs")
	// a start call that waits, cut by the client
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	encoded, _ := json.Marshal(map[string]any{"command": "sleep 1.5; echo survived", "waitSeconds": 30})
	request, _ := http.NewRequestWithContext(ctx, "POST", es.server.URL+"/v1/sandboxes/"+session+"/execs", bytes.NewReader(encoded))
	if _, err := http.DefaultClient.Do(request); err == nil {
		t.Fatal("the cut start call answered")
	}
	cancel()
	_, list := es.call("GET", "/v1/sandboxes/"+session+"/execs", nil)
	execID := list["execs"].([]any)[0].(map[string]any)["execId"].(string)
	// an events call, cut by the client
	ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
	es.events(ctx, session, execID, 0, 30)
	cancel()
	view := es.waitFinished(session, execID)
	if result := resultOf(view); result["status"] != ExecOK || stdoutHead(result) != "survived\n" {
		t.Fatalf("after the cut connections: %v", view)
	}
	if got := stdoutOf(es.follow(session, execID, 0, 5)); got != "survived\n" {
		t.Fatalf("events after the cut: %q", got)
	}
}

func TestExecEventsServeManyReaders(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("execs")
	answer := es.start(session, map[string]any{"command": "for i in $(seq 1 40); do echo n$i; sleep 0.02; done"})
	execID := answer["execId"].(string)
	var wait sync.WaitGroup
	results := make([]string, 5)
	for reader := range results {
		wait.Add(1)
		go func() {
			defer wait.Done()
			var out strings.Builder
			after := int64(0)
			for calls := 0; calls < 100; calls++ {
				lines, _, err := es.events(context.Background(), session, execID, after, 1)
				if err != nil || len(lines) == 0 {
					return
				}
				for _, line := range lines {
					if line.fields["type"] == EventStdout {
						out.WriteString(line.fields["data"].(string))
					}
				}
				end := lines[len(lines)-1].fields
				after = int64(end["next"].(float64))
				if end["reason"] == "exit" {
					results[reader] = out.String()
					return
				}
			}
		}()
	}
	wait.Wait()
	var expected strings.Builder
	for index := 1; index <= 40; index++ {
		fmt.Fprintf(&expected, "n%d\n", index)
	}
	for reader, got := range results {
		if got != expected.String() {
			t.Fatalf("reader %d: %q", reader, got)
		}
	}
}

func TestExecKill(t *testing.T) {
	tr := newTestRunner(t, nil)
	es := newExecServer(tr)
	session := tr.claim("execs")
	answer := es.start(session, map[string]any{"command": "sleep 30"})
	status, view := es.call("POST", "/v1/sandboxes/"+session+"/execs/"+answer["execId"].(string)+"/kill", nil)
	if status != http.StatusOK || view["state"] != ExecStateFinished || resultOf(view)["status"] != ExecKilled || resultOf(view)["timedOut"] != false {
		t.Fatalf("kill foreground: %d %v", status, view)
	}
	// the shell stays usable
	if answer := es.start(session, map[string]any{"command": "echo next", "waitSeconds": 10}); stdoutHead(resultOf(answer)) != "next\n" {
		t.Fatalf("after the kill: %v", answer)
	}
	answer = es.start(session, map[string]any{"command": "sleep 30", "background": true})
	if answer["background"] != true || !strings.HasPrefix(answer["execId"].(string), "j_") {
		t.Fatalf("background start: %v", answer)
	}
	status, view = es.call("POST", "/v1/sandboxes/"+session+"/execs/"+answer["execId"].(string)+"/kill", map[string]any{"signal": "TERM"})
	if status != http.StatusOK || view["state"] != ExecStateFinished || resultOf(view)["status"] != ExecKilled {
		t.Fatalf("kill background: %d %v", status, view)
	}
	if status, _ := es.call("POST", "/v1/sandboxes/"+session+"/execs/"+answer["execId"].(string)+"/kill", map[string]any{"signal": "HUP"}); status != http.StatusBadRequest {
		t.Fatalf("signal HUP: %d", status)
	}
}

func TestExecDrivePauseAsEvents(t *testing.T) {
	tr := newDriveRunner(t, nil)
	es := newExecServer(tr)
	session, _ := tr.claimDrive(driveClaimBody())
	tr.putBlob(session, "alpha\n")
	tr.call("POST", "/v1/sessions/"+session+"/drive/materialize", map[string]any{"items": []any{}})
	// the start call comes back as soon as the exec pauses; the timer (2 s) stands still meanwhile
	answer := es.start(session, map[string]any{"command": "drive pull && echo after-pull", "timeoutSeconds": 2, "waitSeconds": 20})
	if answer["state"] != ExecStatePaused {
		t.Fatalf("expected a pause: %v", answer)
	}
	execID := answer["execId"].(string)
	lines, _, err := es.events(context.Background(), session, execID, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	var request map[string]any
	for _, line := range lines {
		if line.fields["type"] == EventRequest {
			if line.fields["kind"] != "drive" || line.fields["deadline"] == nil {
				t.Fatalf("request line: %v", line.fields)
			}
			request = line.fields["requests"].([]any)[0].(map[string]any)
		}
	}
	if request == nil || request["verb"] != "pull" {
		t.Fatalf("no request event: %v", lines)
	}
	cursor := int64(lines[len(lines)-1].fields["next"].(float64))
	time.Sleep(3 * time.Second)
	tr.putBlob(session, "alpha\nbeta\n")
	// unknown request id: nothing applied
	if status, _ := es.call("POST", "/v1/sandboxes/"+session+"/execs/"+execID+"/continue", map[string]any{
		"responses": []map[string]any{{"requestId": "dr_nope", "ok": true}}}); status != http.StatusBadRequest {
		t.Fatalf("unknown request: %d", status)
	}
	status, continued := es.call("POST", "/v1/sandboxes/"+session+"/execs/"+execID+"/continue", map[string]any{
		"responses": []map[string]any{{"requestId": request["requestId"], "ok": true, "pulls": []map[string]any{{
			"cursor": 101, "changes": []map[string]any{{"op": "update", "path": "notes/a.txt", "nodeId": 1, "versionId": 12,
				"sha256": shaOf("alpha\nbeta\n"), "size": 11}}}}}}})
	if status != http.StatusAccepted {
		t.Fatalf("continue: %d %v", status, continued)
	}
	rest := es.follow(session, execID, cursor, 5)
	if rest[0]["type"] != EventResumed {
		t.Fatalf("first line after continue: %v", rest[0])
	}
	if out := stdoutOf(rest); !strings.Contains(out, "updated 1 paths") || !strings.Contains(out, "after-pull") {
		t.Fatalf("output after continue: %q", out)
	}
	result := rest[len(rest)-1]["result"].(map[string]any)
	if rest[len(rest)-1]["type"] != EventExit || result["status"] != ExecOK || result["timedOut"] != false || result["pausedMs"].(float64) < 2500 {
		t.Fatalf("exit: %v", rest[len(rest)-1])
	}
	// a background exec refuses the verb at once
	answer = es.start(session, map[string]any{"command": "drive pull", "background": true, "waitSeconds": 20})
	if answer["state"] != ExecStateFinished || !strings.Contains(resultOf(answer)["stderr"].(map[string]any)["head"].(string), "background job") {
		t.Fatalf("background drive verb: %v", answer)
	}
	if status, _ := es.call("POST", "/v1/sandboxes/"+session+"/execs/"+answer["execId"].(string)+"/continue", map[string]any{
		"responses": []map[string]any{{"requestId": "dr_x", "ok": true}}}); status != http.StatusBadRequest {
		t.Fatalf("continue of a background exec: %d", status)
	}
}
