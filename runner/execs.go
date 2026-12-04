package main

// Execs as resources (service mode, data plane of API v1): every foreground exec and every
// background job gets an execId and an event log (events.go). A call starts it and may wait up to 60 s; the caller
// then follows the events with a cursor, reads the exec, answers drive requests with continue, or kills it. A dropped
// connection never ends a command. Results stay until the release (the last ExecsKept). The direct mode keeps the
// routes of 0.6.1.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Exec result statuses of the service mode beside those of session.go.
const (
	// ExecKilled: ended by POST …/kill
	ExecKilled = "KILLED"
	// ExecFailed: the shell could not run the command
	ExecFailed = "FAILED"
)

// Exec states.
const (
	ExecStateRunning  = "running"
	ExecStatePaused   = "paused"
	ExecStateFinished = "finished"
)

const (
	// ExecsKept: finished execs whose result stays readable (running ones always stay)
	ExecsKept = 100
	// FinishedEventRingsKept: finished execs that keep their output lines; older ones keep result and control lines
	FinishedEventRingsKept = 8
	// MaxExecWait: the longest waitSeconds of a start or an events call
	MaxExecWait = 60
	// DefaultEventWait: waitSeconds of an events call without the parameter
	DefaultEventWait = 25
)

// execEntry is one exec or job of the service mode.
type execEntry struct {
	ID         string
	background bool
	shell      string
	command    string
	startedAt  time.Time
	run        *execRun
	job        *Job
	events     *eventLog
	// ringDropped: the output lines were given up (an old finished exec)
	ringDropped bool
	// finishOrder: the position of this exec among the finished ones (1, 2, … in the order they ended; 0 while it
	// runs). Retention counts by it, not by the start (a long exec that ends now is the newest finished one).
	finishOrder int64
}

// execRegistry holds the execs of one session, the oldest first.
type execRegistry struct {
	mutex   sync.Mutex
	entries []*execEntry
	byID    map[string]*execEntry
	// finished: the last finishOrder handed out
	finished int64
	// byClient: the reservation of each clientExecId, kept independently of ExecsKept, the oldest
	// ClientExecIDsKept in clientOrder
	byClient    map[string]*clientReservation
	clientOrder []string
}

// ClientExecIDsKept: clientExecIds a sandbox remembers (a retry comes within a minute; this many starts lie far beyond)
const ClientExecIDsKept = 1000

// clientReservation is a clientExecId taken before its exec starts: ready closes once the start succeeded (execID set)
// or failed (failed true, the reservation is gone and a repeat may start anew).
type clientReservation struct {
	ready  chan struct{}
	execID string
	failed bool
}

// reserve takes clientID atomically: owner true for the first caller, who must call settleReservation; every later
// caller gets the same reservation and waits for ready.
func (registry *execRegistry) reserve(clientID string) (*clientReservation, bool) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	if registry.byClient == nil {
		registry.byClient = map[string]*clientReservation{}
	}
	if existing := registry.byClient[clientID]; existing != nil {
		return existing, false
	}
	reservation := &clientReservation{ready: make(chan struct{})}
	registry.byClient[clientID] = reservation
	registry.clientOrder = append(registry.clientOrder, clientID)
	for len(registry.clientOrder) > ClientExecIDsKept {
		oldest := registry.clientOrder[0]
		registry.clientOrder = registry.clientOrder[1:]
		delete(registry.byClient, oldest)
	}
	return reservation, true
}

// settleReservation ends the owner's reservation: with the started exec's id, or (execID "") as failed, which frees
// clientID for a new start.
func (registry *execRegistry) settleReservation(clientID string, reservation *clientReservation, execID string) {
	registry.mutex.Lock()
	reservation.execID, reservation.failed = execID, execID == ""
	if reservation.failed && registry.byClient[clientID] == reservation {
		delete(registry.byClient, clientID)
		for index, name := range registry.clientOrder {
			if name == clientID {
				registry.clientOrder = append(registry.clientOrder[:index], registry.clientOrder[index+1:]...)
				break
			}
		}
	}
	registry.mutex.Unlock()
	close(reservation.ready)
}

// markFinished gives an exec that ended its finishOrder (once).
func (registry *execRegistry) markFinished(entry *execEntry) {
	registry.mutex.Lock()
	if entry.finishOrder == 0 {
		registry.finished++
		entry.finishOrder = registry.finished
	}
	registry.mutex.Unlock()
}

// execRegistries: the registry of each session (*Session → *execRegistry); one session per runner, so at most one
// registry of an ended session waits for its removal.
var execRegistries sync.Map

// execs answers the session's registry; registries of ended sessions are removed.
func (session *Session) execs() *execRegistry {
	if found, ok := execRegistries.Load(session); ok {
		return found.(*execRegistry)
	}
	execRegistries.Range(func(key, _ any) bool {
		if other := key.(*Session); other != session && other.isClosed() {
			execRegistries.Delete(key)
		}
		return true
	})
	registry, _ := execRegistries.LoadOrStore(session, &execRegistry{byID: map[string]*execEntry{}})
	return registry.(*execRegistry)
}

// dropExecs forgets the session's execs (at the release).
func (session *Session) dropExecs() {
	execRegistries.Delete(session)
}

func (registry *execRegistry) add(entry *execEntry) {
	registry.mutex.Lock()
	registry.entries = append(registry.entries, entry)
	registry.byID[entry.ID] = entry
	registry.mutex.Unlock()
	registry.settle()
}

func (registry *execRegistry) find(id string) *execEntry {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	return registry.byID[id]
}

// settle keeps the ExecsKept most recently finished execs and the output lines of the newest FinishedEventRingsKept
// of them, by the order they ended (an exec whose exit line is written but whose order is not yet given counts as the
// newest).
func (registry *execRegistry) settle() {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	finished := []*execEntry{}
	for _, entry := range registry.entries {
		if done, _ := entry.events.Finished(); done {
			finished = append(finished, entry)
		}
	}
	newest := func(entry *execEntry) int64 {
		if entry.finishOrder == 0 {
			return 1 << 62
		}
		return entry.finishOrder
	}
	sort.SliceStable(finished, func(left, right int) bool { return newest(finished[left]) > newest(finished[right]) })
	dropped := map[*execEntry]bool{}
	for position, entry := range finished {
		if position >= ExecsKept {
			delete(registry.byID, entry.ID)
			dropped[entry] = true
			continue
		}
		if position >= FinishedEventRingsKept && !entry.ringDropped {
			entry.events.dropOutput()
			entry.ringDropped = true
		}
	}
	if len(dropped) == 0 {
		return
	}
	kept := make([]*execEntry, 0, len(registry.entries)-len(dropped))
	for _, entry := range registry.entries {
		if !dropped[entry] {
			kept = append(kept, entry)
		}
	}
	registry.entries = kept
}

// newestFirst answers at most limit entries, the newest first.
func (registry *execRegistry) newestFirst(limit int) []*execEntry {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	entries := make([]*execEntry, 0, min(limit, len(registry.entries)))
	for index := len(registry.entries) - 1; index >= 0 && len(entries) < limit; index-- {
		entries = append(entries, registry.entries[index])
	}
	return entries
}

// ExecView is the answer of GET …/execs/{execId} (and of the start, kill and list calls).
type ExecView struct {
	ExecID     string    `json:"execId"`
	State      string    `json:"state"`
	Background bool      `json:"background"`
	Shell      string    `json:"shell"`
	StartedAt  time.Time `json:"startedAt"`
	// Command only in the list (masked, at most 2 KB)
	Command string `json:"command,omitempty"`
	// LastSeq: the seq of the newest event line
	LastSeq int64 `json:"lastSeq"`
	// Requests: drive requests waiting for continue (state paused)
	Requests []DriveRequestView `json:"requests,omitempty"`
	Result   json.RawMessage    `json:"result,omitempty"`
}

func (entry *execEntry) state() (string, json.RawMessage, []DriveRequestView) {
	if done, result := entry.events.Finished(); done {
		return ExecStateFinished, result, nil
	}
	if entry.run != nil {
		if pending := entry.run.pendingViews(); len(pending) > 0 {
			return ExecStatePaused, nil, pending
		}
	}
	return ExecStateRunning, nil, nil
}

func (entry *execEntry) view() ExecView {
	state, result, requests := entry.state()
	return ExecView{ExecID: entry.ID, State: state, Background: entry.background, Shell: entry.shell,
		StartedAt: entry.startedAt.UTC(), LastSeq: entry.events.LastSeq(), Requests: requests, Result: result}
}

// waitSettled waits until the exec is no longer running (finished or paused), the time is up or the caller left.
func (entry *execEntry) waitSettled(request *http.Request, wait time.Duration) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		entry.events.mutex.Lock()
		changed := entry.events.changed
		entry.events.mutex.Unlock()
		if state, _, _ := entry.state(); state != ExecStateRunning {
			return
		}
		select {
		case <-changed:
		case <-deadline.C:
			return
		case <-request.Context().Done():
			return
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Routes

// sessionHandler is a route of a sandbox whose session the caller (R1: token check, api.go) resolved.
type sessionHandler func(writer http.ResponseWriter, request *http.Request, session *Session)

// execRoute is one route of the service mode; Path is relative to /v1/sandboxes/{id}.
type execRoute struct {
	Method  string
	Path    string
	Handler sessionHandler
}

// execRoutes answers the exec routes of the service mode.
func (api *API) execRoutes() []execRoute {
	return []execRoute{
		{Method: "POST", Path: "/execs", Handler: api.startExecResource},
		{Method: "GET", Path: "/execs", Handler: api.listExecResources},
		{Method: "GET", Path: "/execs/{execId}", Handler: api.readExecResource},
		{Method: "GET", Path: "/execs/{execId}/events", Handler: api.followExecEvents},
		{Method: "POST", Path: "/execs/{execId}/continue", Handler: api.continueExecResource},
		{Method: "POST", Path: "/execs/{execId}/kill", Handler: api.killExecResource},
	}
}

// serviceExecCeilings answers the longest foreground and background exec of a sandbox. The session's configuration
// holds the sandbox's limits (limitedConfig): both at most ServiceMaxExec (1800 s).
func (api *API) serviceExecCeilings(session *Session) (time.Duration, time.Duration) {
	config := session.config
	return config.MaxTimeout, config.MaxJobTimeout
}

type startExecRequest struct {
	Command        string `json:"command"`
	Cwd            string `json:"cwd,omitempty"`
	Shell          string `json:"shell,omitempty"`
	TimeoutSeconds *int   `json:"timeoutSeconds,omitempty"`
	Background     bool   `json:"background,omitempty"`
	WaitSeconds    *int   `json:"waitSeconds,omitempty"`
	// ClientExecID: the caller's key of this start; a repeat with the same key starts nothing and answers 200
	// with the view of the exec the first call started
	ClientExecID string `json:"clientExecId,omitempty"`
}

// clientExecIDPattern: the form of a clientExecId.
var clientExecIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (api *API) startExecResource(writer http.ResponseWriter, request *http.Request, session *Session) {
	var body startExecRequest
	if !decodeJSON(writer, request, &body, 1<<20, "body must be JSON {command, cwd?, shell?, timeoutSeconds?, background?, waitSeconds?, clientExecId?}") {
		return
	}
	if body.ClientExecID != "" && !clientExecIDPattern.MatchString(body.ClientExecID) {
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "clientExecId must match [A-Za-z0-9_-]{1,64}")
		return
	}
	if strings.TrimSpace(body.Command) == "" || strings.ContainsRune(body.Command, 0) {
		writeError(writer, http.StatusBadRequest, "INVALID_COMMAND", "command must be non-empty text without NUL bytes")
		return
	}
	if body.Shell == "" {
		body.Shell = "default"
	}
	if !ValidShellName(body.Shell) {
		writeError(writer, http.StatusBadRequest, "INVALID_SHELL", "shell must match [A-Za-z0-9_-]{1,64}")
		return
	}
	if !session.service.restoredOrRefuse(writer) {
		return
	}
	config := session.config
	foregroundCeiling, backgroundCeiling := api.serviceExecCeilings(session)
	timeout, ceiling := min(config.DefaultTimeout, foregroundCeiling), foregroundCeiling
	if body.Background {
		timeout, ceiling = min(config.DefaultJobTimeout, backgroundCeiling), backgroundCeiling
	}
	if body.TimeoutSeconds != nil {
		timeout = time.Duration(*body.TimeoutSeconds) * time.Second
		if *body.TimeoutSeconds < 1 || timeout > ceiling {
			writeError(writer, http.StatusBadRequest, "INVALID_TIMEOUT",
				"timeoutSeconds must be between 1 and "+strconv.Itoa(int(ceiling/time.Second)))
			return
		}
	}
	wait := 0
	if body.WaitSeconds != nil {
		wait = *body.WaitSeconds
		if wait < 0 || wait > MaxExecWait {
			writeError(writer, http.StatusBadRequest, "INVALID_BODY", "waitSeconds must be between 0 and 60")
			return
		}
	}
	cwd, err := session.ResolveCwd(body.Cwd)
	if err != nil {
		writeError(writer, http.StatusBadRequest, "INVALID_CWD", "cwd must be a path without NUL bytes")
		return
	}
	registry := session.execs()
	if body.ClientExecID != "" {
		reservation, owner := registry.reserve(body.ClientExecID)
		for !owner {
			// a start with this key ran or runs: wait for its outcome, then answer its exec (or start anew if it failed)
			select {
			case <-reservation.ready:
			case <-request.Context().Done():
				return
			}
			if !reservation.failed {
				api.answerRepeatedStart(writer, request, registry, reservation.execID, wait)
				return
			}
			reservation, owner = registry.reserve(body.ClientExecID)
		}
		entry := api.startExecEntry(writer, session, registry, body, cwd, timeout)
		if entry == nil {
			registry.settleReservation(body.ClientExecID, reservation, "")
			return
		}
		registry.settleReservation(body.ClientExecID, reservation, entry.ID)
		if wait > 0 {
			entry.waitSettled(request, time.Duration(wait)*time.Second)
		}
		writeJSON(writer, http.StatusCreated, entry.view())
		return
	}
	entry := api.startExecEntry(writer, session, registry, body, cwd, timeout)
	if entry == nil {
		return
	}
	if wait > 0 {
		entry.waitSettled(request, time.Duration(wait)*time.Second)
	}
	writeJSON(writer, http.StatusCreated, entry.view())
}

// answerRepeatedStart answers a start whose clientExecId started an exec before: 200 with that exec's view, after the
// same wait; 404 EXEC_NOT_FOUND when the exec is no longer kept (more than ExecsKept execs finished since).
func (api *API) answerRepeatedStart(writer http.ResponseWriter, request *http.Request, registry *execRegistry, execID string, wait int) {
	entry := registry.find(execID)
	if entry == nil {
		writeError(writer, http.StatusNotFound, "EXEC_NOT_FOUND", "this clientExecId started an exec that is no longer kept")
		return
	}
	if wait > 0 {
		entry.waitSettled(request, time.Duration(wait)*time.Second)
	}
	writeJSON(writer, http.StatusOK, entry.view())
}

// startExecEntry starts the exec or job of a start call and registers it; nil: it answered the refusal.
func (api *API) startExecEntry(writer http.ResponseWriter, session *Session, registry *execRegistry, body startExecRequest, cwd string, timeout time.Duration) *execEntry {
	command, _ := headBytes(session.secretMask().apply(body.Command), HistoryCommandBytes)
	var entry *execEntry
	if body.Background {
		job, err := session.StartJob(body.Shell, body.Command, cwd, timeout)
		switch {
		case errors.Is(err, ErrSessionNotFound):
			writeError(writer, http.StatusGone, "SANDBOX_GONE", "the sandbox was released")
			return nil
		case err != nil && session.isClosed():
			writeError(writer, http.StatusGone, "SANDBOX_GONE", "the sandbox was released")
			return nil
		case err != nil:
			writeError(writer, http.StatusConflict, "TOO_MANY_EXECS", "too many background execs run in this sandbox")
			return nil
		}
		entry = &execEntry{ID: job.ID, background: true, shell: body.Shell, command: command, startedAt: job.started,
			job: job, events: job.events}
		registry.add(entry)
		go func() {
			<-job.done
			registry.markFinished(entry)
			registry.settle()
		}()
	} else {
		run, err := session.StartExec(body.Shell, body.Command, cwd, timeout)
		switch {
		case errors.Is(err, ErrShellBusy):
			writeError(writer, http.StatusConflict, "SHELL_BUSY", "a command already runs in this shell; use another shell or background")
			return nil
		case errors.Is(err, ErrSessionNotFound):
			writeError(writer, http.StatusGone, "SANDBOX_GONE", "the sandbox was released")
			return nil
		case err != nil:
			writeError(writer, http.StatusInternalServerError, "EXEC_FAILED", "the shell could not start")
			return nil
		}
		entry = &execEntry{ID: fmt.Sprintf("x_%d_%s", run.seq, randomHex(4)), shell: body.Shell, command: command,
			startedAt: run.started, run: run, events: run.eventLog()}
		registry.add(entry)
		go session.finishExecResource(registry, entry)
	}
	return entry
}

// finishExecResource writes the exit line of a foreground exec once it ended.
func (session *Session) finishExecResource(registry *execRegistry, entry *execEntry) {
	run := entry.run
	<-run.done
	result := run.result
	if run.err != nil {
		code := -1
		result = ExecResult{Seq: run.seq, Status: ExecFailed, ExitCode: &code,
			DurationMs: time.Since(run.started).Milliseconds(), Cwd: run.shell.Cwd()}
	}
	if run.killed.Load() && (result.Status == ExecTimedOut || result.Status == ExecShellExited) {
		result.Status, result.TimedOut = ExecKilled, false
	}
	result.DriveRequests = nil
	run.eventLog().finish(&result)
	session.forgetRun(run.seq)
	registry.markFinished(entry)
	registry.settle()
}

func (api *API) execEntryOf(writer http.ResponseWriter, request *http.Request, session *Session) *execEntry {
	entry := session.execs().find(request.PathValue("execId"))
	if entry == nil {
		writeError(writer, http.StatusNotFound, "EXEC_NOT_FOUND", "no such exec in this sandbox")
	}
	return entry
}

func (api *API) readExecResource(writer http.ResponseWriter, request *http.Request, session *Session) {
	if entry := api.execEntryOf(writer, request, session); entry != nil {
		writeJSON(writer, http.StatusOK, entry.view())
	}
}

func (api *API) listExecResources(writer http.ResponseWriter, request *http.Request, session *Session) {
	limit, ok := queryLimit(writer, request, ExecsKept)
	if !ok {
		return
	}
	views := []ExecView{}
	for _, entry := range session.execs().newestFirst(limit) {
		view := entry.view()
		view.Command = entry.command
		views = append(views, view)
	}
	writeJSON(writer, http.StatusOK, map[string]any{"execs": views})
}

func (api *API) continueExecResource(writer http.ResponseWriter, request *http.Request, session *Session) {
	entry := api.execEntryOf(writer, request, session)
	if entry == nil {
		return
	}
	var body struct {
		Responses []DriveResponse `json:"responses"`
	}
	if !decodeJSON(writer, request, &body, 16<<20, "body must be JSON {responses: [{requestId, ok, …}]}") {
		return
	}
	if entry.run == nil || len(body.Responses) == 0 {
		writeError(writer, http.StatusBadRequest, "UNKNOWN_REQUEST", "no drive request of this exec is answered")
		return
	}
	if err := session.Continue(entry.run, body.Responses); err != nil {
		writeError(writer, http.StatusBadRequest, "UNKNOWN_REQUEST", "a requestId is not waiting in this exec")
		return
	}
	state, _, _ := entry.state()
	writeJSON(writer, http.StatusAccepted, map[string]any{"execId": entry.ID, "state": state})
}

func (api *API) killExecResource(writer http.ResponseWriter, request *http.Request, session *Session) {
	entry := api.execEntryOf(writer, request, session)
	if entry == nil {
		return
	}
	var body struct {
		Signal string `json:"signal,omitempty"`
	}
	if request.ContentLength != 0 {
		if !decodeJSON(writer, request, &body, 1<<10, "body must be JSON {signal?}") {
			return
		}
	}
	if body.Signal != "" && body.Signal != "TERM" && body.Signal != "KILL" {
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "signal is TERM or KILL")
		return
	}
	grace := session.config.KillGrace
	if entry.job != nil {
		if body.Signal == "TERM" {
			entry.job.Terminate(grace)
		} else {
			entry.job.Kill(JobKilled)
		}
	} else if done, _ := entry.events.Finished(); !done {
		entry.run.killed.Store(true)
		entry.run.timer.Expire()
	}
	// the answer shows the end when it comes soon (a shell that does not answer is ended after the grace)
	waitUntil := time.Now().Add(grace + 5*time.Second)
	for time.Now().Before(waitUntil) {
		if done, _ := entry.events.Finished(); done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	writeJSON(writer, http.StatusOK, entry.view())
}

// followExecEvents answers GET …/execs/{execId}/events?after=&waitSeconds= as NDJSON, one flushed line at a time:
// every line after the cursor, gap lines for dropped output, a heartbeat after 10 s without a line, and as the last
// line end {reason, next}. The call ends at the exit or after waitSeconds (≤ 60).
func (api *API) followExecEvents(writer http.ResponseWriter, request *http.Request, session *Session) {
	entry := api.execEntryOf(writer, request, session)
	if entry == nil {
		return
	}
	query := request.URL.Query()
	after := int64(0)
	if text := query.Get("after"); text != "" {
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil || parsed < 0 {
			writeError(writer, http.StatusBadRequest, "INVALID_BODY", "after must be a seq (0 or more)")
			return
		}
		after = parsed
	}
	wait := DefaultEventWait
	if text := query.Get("waitSeconds"); text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil || parsed < 0 || parsed > MaxExecWait {
			writeError(writer, http.StatusBadRequest, "INVALID_BODY", "waitSeconds must be between 0 and 60")
			return
		}
		wait = parsed
	}
	log := entry.events
	if after > log.LastSeq() {
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "after is beyond the newest event of this exec")
		return
	}
	controller := http.NewResponseController(writer)
	waitFor := time.Duration(wait) * time.Second
	controller.SetWriteDeadline(time.Now().Add(waitFor + 10*time.Second))
	header := writer.Header()
	header.Set("Content-Type", "application/x-ndjson")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)
	controller.Flush()

	deadline := time.Now().Add(waitFor)
	lastLine := time.Now()
	cursor := after
	writeLine := func(line []byte) bool {
		if _, err := writer.Write(line); err != nil {
			return false
		}
		lastLine = time.Now()
		return controller.Flush() == nil
	}
	end := func(reason string) {
		writeLine(encodeEventLine(map[string]any{"type": EventEnd, "reason": reason, "next": cursor}))
	}
	for {
		batch := log.read(cursor)
		for _, line := range batch.lines {
			if !writeLine(line) {
				return
			}
		}
		cursor = batch.next
		if batch.exited {
			end("exit")
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			end("waitElapsed")
			return
		}
		heartbeatDue := time.Until(lastLine.Add(eventHeartbeatInterval))
		timer := time.NewTimer(max(min(remaining, heartbeatDue), 0))
		select {
		case <-batch.changed:
			timer.Stop()
		case <-timer.C:
			if time.Until(deadline) > 0 && time.Since(lastLine) >= eventHeartbeatInterval {
				if !writeLine(encodeEventLine(map[string]any{"type": EventHeartbeat, "t": time.Now().UTC()})) {
					return
				}
			}
		case <-request.Context().Done():
			timer.Stop()
			return
		}
	}
}
