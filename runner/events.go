package main

// The event log of one exec or job (service mode, data plane of API v1): numbered lines
// (stdout, stderr, request, resumed, exit) in arrival order. Output lines live in a ring of EventRingBytes; request,
// resumed and exit never leave it, so a reader with an old cursor gets a gap and still every drive request. Readers
// follow with a cursor (after=<seq>), any number at the same time; a closed connection changes nothing for the exec.

import (
	"encoding/base64"
	"encoding/json"
	"sort"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// EventRingBytes: output lines kept per exec (encoded size)
	EventRingBytes = 2 << 20
	// EventDataBytes: at most this many bytes of output text per line (binary: EventBinaryBytes before base64)
	EventDataBytes   = 16 << 10
	EventBinaryBytes = 12 << 10
	// eventCheckpointLimit: stored offsets of dropped output lines (thinned to half when reached)
	eventCheckpointLimit = 4096
	// EventRequestsMax and EventPinnedBytes: the drive requests one exec may make and the encoded bytes its request
	// lines may hold; past either the drive CLI call is refused at once (exit 1), nothing waits
	EventRequestsMax = 256
	EventPinnedBytes = 1 << 20
)

// Event types of GET …/execs/{execId}/events.
const (
	EventStdout    = "stdout"
	EventStderr    = "stderr"
	EventRequest   = "request"
	EventResumed   = "resumed"
	EventExit      = "exit"
	EventGap       = "gap"
	EventHeartbeat = "heartbeat"
	EventEnd       = "end"
)

type loggedEvent struct {
	seq  int64
	line []byte
	// request: a request line (its payloads go when an old finished exec gives up its output)
	request bool
	// dataBytes: raw output bytes of an output line (0 for the others); cumBefore: output bytes of every earlier line
	dataBytes int64
	cumBefore int64
}

type eventCheckpoint struct {
	seq int64
	// cumThrough: output bytes up to and including this line
	cumThrough int64
}

// eventLog is the event log of one exec; safe for one writer and many readers.
type eventLog struct {
	mutex sync.Mutex
	limit int
	// output: retained output lines (ascending; head is the first live index); pinned: request, resumed, exit
	output      []loggedEvent
	head        int
	outputBytes int
	pinned      []loggedEvent
	pinnedBytes int
	requests    int
	lastSeq     int64
	cumData     int64
	checkpoints []eventCheckpoint
	finished    bool
	result      json.RawMessage
	// changed is closed and replaced at every append
	changed chan struct{}
}

func newEventLog(limit int) *eventLog {
	return &eventLog{limit: limit, changed: make(chan struct{})}
}

func (log *eventLog) notify() {
	close(log.changed)
	log.changed = make(chan struct{})
}

// appendOutput adds one output line (stream stdout or stderr); data at most EventDataBytes.
func (log *eventLog) appendOutput(eventType string, data []byte) {
	if len(data) == 0 {
		return
	}
	log.mutex.Lock()
	defer log.mutex.Unlock()
	if log.finished {
		return
	}
	log.lastSeq++
	fields := map[string]any{"type": eventType, "seq": log.lastSeq}
	if utf8.Valid(data) {
		fields["data"] = string(data)
	} else {
		fields["dataBase64"] = base64.StdEncoding.EncodeToString(data)
	}
	line := encodeEventLine(fields)
	log.output = append(log.output, loggedEvent{seq: log.lastSeq, line: line, dataBytes: int64(len(data)), cumBefore: log.cumData})
	log.cumData += int64(len(data))
	log.outputBytes += len(line)
	log.evict()
	log.notify()
}

// evict drops the oldest output lines past the limit; the caller holds the mutex.
func (log *eventLog) evict() {
	for log.outputBytes > log.limit && log.head < len(log.output) {
		dropped := log.output[log.head]
		log.output[log.head] = loggedEvent{}
		log.head++
		log.outputBytes -= len(dropped.line)
		log.checkpoints = append(log.checkpoints, eventCheckpoint{seq: dropped.seq, cumThrough: dropped.cumBefore + dropped.dataBytes})
		if len(log.checkpoints) >= eventCheckpointLimit {
			thinned := log.checkpoints[:0]
			for index := 1; index < len(log.checkpoints); index += 2 {
				thinned = append(thinned, log.checkpoints[index])
			}
			log.checkpoints = thinned
		}
	}
	if log.head > 1024 && log.head*2 > len(log.output) {
		log.output = append([]loggedEvent(nil), log.output[log.head:]...)
		log.head = 0
	}
}

// appendPinned adds a line that never leaves the log; fields get type and seq. Answers the seq.
func (log *eventLog) appendPinned(eventType string, fields map[string]any) int64 {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	if log.finished {
		return 0
	}
	return log.appendPinnedLocked(eventType, fields)
}

func (log *eventLog) appendPinnedLocked(eventType string, fields map[string]any) int64 {
	log.lastSeq++
	if fields == nil {
		fields = map[string]any{}
	}
	fields["type"], fields["seq"] = eventType, log.lastSeq
	line := encodeEventLine(fields)
	log.pinned = append(log.pinned, loggedEvent{seq: log.lastSeq, line: line, cumBefore: log.cumData, request: eventType == EventRequest})
	log.pinnedBytes += len(line)
	log.notify()
	return log.lastSeq
}

// appendRequest adds a request line within the exec's budget (EventRequestsMax lines, EventPinnedBytes bytes of
// pinned lines); false when the budget is used up or the exec ended, and nothing is added.
func (log *eventLog) appendRequest(fields map[string]any) bool {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	if log.finished || log.requests >= EventRequestsMax {
		return false
	}
	fields["type"], fields["seq"] = EventRequest, log.lastSeq+1
	if log.pinnedBytes+len(encodeEventLine(fields)) > EventPinnedBytes {
		return false
	}
	log.requests++
	log.appendPinnedLocked(EventRequest, fields)
	return true
}

// finish appends the exit line with the result; nothing is appended afterwards.
func (log *eventLog) finish(result any) {
	encoded, err := json.Marshal(result)
	if err != nil {
		encoded = []byte(`{"status":"FAILED"}`)
	}
	log.mutex.Lock()
	defer log.mutex.Unlock()
	if log.finished {
		return
	}
	log.appendPinnedLocked(EventExit, map[string]any{"result": json.RawMessage(encoded)})
	log.finished = true
	log.result = encoded
}

// dropOutput empties the output ring (an old finished exec keeps result, request, resumed and exit). Its request
// lines keep requestId and verb, without the payloads (nobody can answer them any more), so the kept execs stay small.
func (log *eventLog) dropOutput() {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	log.limit = 0
	log.evict()
	log.output, log.head = nil, 0
	for index, event := range log.pinned {
		if !event.request {
			continue
		}
		var fields map[string]any
		if json.Unmarshal(event.line, &fields) != nil {
			continue
		}
		if requests, ok := fields["requests"].([]any); ok {
			for _, request := range requests {
				if entry, ok := request.(map[string]any); ok {
					delete(entry, "payload")
				}
			}
		}
		line := encodeEventLine(fields)
		log.pinnedBytes += len(line) - len(event.line)
		log.pinned[index].line, log.pinned[index].request = line, false
	}
}

// Finished reports whether the exit line was written; result is the exit result then.
func (log *eventLog) Finished() (bool, json.RawMessage) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return log.finished, log.result
}

// cumThrough answers the output bytes up to and including seq; the caller holds the mutex. For a dropped line without
// its own checkpoint it answers the nearest earlier checkpoint (a lower bound).
func (log *eventLog) cumThrough(seq int64) int64 {
	if seq <= 0 {
		return 0
	}
	live := log.output[log.head:]
	if index := sort.Search(len(live), func(i int) bool { return live[i].seq >= seq }); index < len(live) && live[index].seq == seq {
		return live[index].cumBefore + live[index].dataBytes
	}
	if index := sort.Search(len(log.pinned), func(i int) bool { return log.pinned[i].seq >= seq }); index < len(log.pinned) && log.pinned[index].seq == seq {
		return log.pinned[index].cumBefore
	}
	best := int64(0)
	if index := sort.Search(len(log.checkpoints), func(i int) bool { return log.checkpoints[i].seq > seq }); index > 0 {
		best = log.checkpoints[index-1].cumThrough
	}
	// a pinned line before seq is exact as well
	if index := sort.Search(len(log.pinned), func(i int) bool { return log.pinned[i].seq > seq }); index > 0 {
		best = max(best, log.pinned[index-1].cumBefore)
	}
	return best
}

// eventBatch is what one read hands out.
type eventBatch struct {
	lines [][]byte
	// next: the cursor after these lines; exited: the exec ended and the reader has every line up to exit
	next   int64
	exited bool
	// changed: closed at the next append (to wait for more)
	changed <-chan struct{}
}

// read answers every line after the cursor, with a gap line for each dropped range. after must not exceed lastSeq.
func (log *eventLog) read(after int64) eventBatch {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	batch := eventBatch{next: after, changed: log.changed}
	live := log.output[log.head:]
	outputIndex := sort.Search(len(live), func(i int) bool { return live[i].seq > after })
	pinnedIndex := sort.Search(len(log.pinned), func(i int) bool { return log.pinned[i].seq > after })
	expected := after + 1
	emitGap := func(to, cumBeforeNext int64) {
		batch.lines = append(batch.lines, encodeEventLine(map[string]any{"type": EventGap, "from": expected, "to": to,
			"droppedBytes": max(cumBeforeNext-log.cumThrough(expected-1), 0)}))
	}
	for outputIndex < len(live) || pinnedIndex < len(log.pinned) {
		var event loggedEvent
		if pinnedIndex < len(log.pinned) && (outputIndex >= len(live) || log.pinned[pinnedIndex].seq < live[outputIndex].seq) {
			event = log.pinned[pinnedIndex]
			pinnedIndex++
		} else {
			event = live[outputIndex]
			outputIndex++
		}
		if event.seq > expected {
			emitGap(event.seq-1, event.cumBefore)
		}
		batch.lines = append(batch.lines, event.line)
		expected = event.seq + 1
	}
	if expected <= log.lastSeq {
		emitGap(log.lastSeq, log.cumData)
		expected = log.lastSeq + 1
	}
	batch.next = expected - 1
	batch.exited = log.finished && batch.next == log.lastSeq
	return batch
}

// LastSeq answers the seq of the newest line.
func (log *eventLog) LastSeq() int64 {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return log.lastSeq
}

func encodeEventLine(fields map[string]any) []byte {
	encoded, err := json.Marshal(fields)
	if err != nil {
		encoded = []byte(`{"type":"` + EventGap + `"}`)
	}
	return append(encoded, '\n')
}

// ---------------------------------------------------------------------------------------------------------------------
// Output to lines

// eventSplitter turns the chunks of one stream into output lines: a UTF-8 sequence cut at the end of a chunk waits for
// the next chunk; text lines carry at most EventDataBytes, binary lines EventBinaryBytes (as dataBase64).
type eventSplitter struct {
	eventType string
	carry     []byte
}

func (splitter *eventSplitter) write(log *eventLog, data []byte) {
	if len(splitter.carry) > 0 {
		data = append(splitter.carry, data...)
		splitter.carry = nil
	}
	complete := trimIncompleteEnd(data)
	if len(complete) < len(data) {
		splitter.carry = append([]byte(nil), data[len(complete):]...)
	}
	emitEventPieces(log, splitter.eventType, complete)
}

// flush writes what waits for the rest of a sequence (the stream ended).
func (splitter *eventSplitter) flush(log *eventLog) {
	if len(splitter.carry) > 0 {
		emitEventPieces(log, splitter.eventType, splitter.carry)
		splitter.carry = nil
	}
}

func emitEventPieces(log *eventLog, eventType string, data []byte) {
	for len(data) > 0 {
		size := min(len(data), EventDataBytes)
		if size < len(data) {
			// cut at a character boundary
			for back := 0; back < utf8.UTFMax && size-back > 0; back++ {
				if utf8.RuneStart(data[size-back]) {
					size -= back
					break
				}
			}
		}
		piece := data[:size]
		if !utf8.Valid(piece) && len(piece) > EventBinaryBytes {
			piece = piece[:EventBinaryBytes]
		}
		log.appendOutput(eventType, piece)
		data = data[len(piece):]
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Following

// eventHeartbeatInterval: a heartbeat line after this long without a line (a variable for tests)
var eventHeartbeatInterval = 10 * time.Second

// MaxEventWait is the longest a single events call is held.
const MaxEventWait = 60 * time.Second
