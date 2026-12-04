package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// decodeLines turns the lines of a batch into maps.
func decodeLines(t *testing.T, lines [][]byte) []map[string]any {
	t.Helper()
	decoded := []map[string]any{}
	for _, line := range lines {
		if !bytes.HasSuffix(line, []byte("\n")) {
			t.Fatalf("line without newline: %q", line)
		}
		var fields map[string]any
		if err := json.Unmarshal(line, &fields); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		decoded = append(decoded, fields)
	}
	return decoded
}

func seqOf(event map[string]any) int64 {
	seq, _ := event["seq"].(float64)
	return int64(seq)
}

func TestEventLogResumesAtEveryCursor(t *testing.T) {
	log := newEventLog(EventRingBytes)
	log.appendOutput(EventStdout, []byte("one\n"))
	log.appendOutput(EventStderr, []byte("two\n"))
	log.appendPinned(EventRequest, map[string]any{"kind": "drive"})
	log.appendPinned(EventResumed, nil)
	log.appendOutput(EventStdout, []byte("three\n"))
	log.finish(map[string]any{"status": "OK"})
	last := log.LastSeq()
	if last != 6 {
		t.Fatalf("last seq %d", last)
	}
	full := decodeLines(t, log.read(0).lines)
	for cursor := int64(0); cursor <= last; cursor++ {
		batch := log.read(cursor)
		events := decodeLines(t, batch.lines)
		if len(events) != int(last-cursor) || batch.next != last || !batch.exited {
			t.Fatalf("cursor %d: %d lines, next %d, exited %v", cursor, len(events), batch.next, batch.exited)
		}
		for index, event := range events {
			if seqOf(event) != cursor+int64(index)+1 || event["type"] != full[cursor+int64(index)]["type"] {
				t.Fatalf("cursor %d line %d: %v", cursor, index, event)
			}
		}
	}
	if full[5]["type"] != EventExit || full[5]["result"].(map[string]any)["status"] != "OK" {
		t.Fatalf("exit line: %v", full[5])
	}
	// nothing is appended after the exit
	log.appendOutput(EventStdout, []byte("late"))
	if log.LastSeq() != last {
		t.Fatal("a line after the exit was appended")
	}
}

func TestEventLogGapKeepsRequestsAndCountsDroppedBytes(t *testing.T) {
	log := newEventLog(4096)
	chunk := []byte(strings.Repeat("x", 1000))
	for index := 0; index < 10; index++ {
		log.appendOutput(EventStdout, chunk)
	}
	requestSeq := log.appendPinned(EventRequest, map[string]any{"kind": "drive", "requests": []any{}})
	for index := 0; index < 10; index++ {
		log.appendOutput(EventStdout, chunk)
	}
	events := decodeLines(t, log.read(0).lines)
	if events[0]["type"] != EventGap || events[0]["from"].(float64) != 1 || events[0]["to"].(float64) != float64(requestSeq-1) ||
		events[0]["droppedBytes"].(float64) != 10000 {
		t.Fatalf("first gap: %v", events[0])
	}
	if events[1]["type"] != EventRequest || seqOf(events[1]) != requestSeq {
		t.Fatalf("the request left the ring: %v", events[1])
	}
	if events[2]["type"] != EventGap || events[2]["from"].(float64) != float64(requestSeq+1) {
		t.Fatalf("second gap: %v", events[2])
	}
	retained := 0
	for _, event := range events[3:] {
		if event["type"] != EventStdout {
			t.Fatalf("unexpected line %v", event)
		}
		retained += len(event["data"].(string))
	}
	if events[2]["droppedBytes"].(float64)+float64(retained) != 10000 {
		t.Fatalf("dropped %v + retained %d != 10000", events[2]["droppedBytes"], retained)
	}
	// a cursor inside the dropped range: the gap starts right after it, the bytes are those after the cursor
	batch := log.read(5)
	events = decodeLines(t, batch.lines)
	if events[0]["type"] != EventGap || events[0]["from"].(float64) != 6 || events[0]["droppedBytes"].(float64) != 5000 {
		t.Fatalf("gap from a cursor in the dropped range: %v", events[0])
	}
	if batch.next != log.LastSeq() || batch.exited {
		t.Fatalf("next %d exited %v", batch.next, batch.exited)
	}
}

func TestEventLogDropOutputKeepsControlLines(t *testing.T) {
	log := newEventLog(EventRingBytes)
	log.appendOutput(EventStdout, []byte("hello"))
	log.appendPinned(EventRequest, map[string]any{"kind": "drive"})
	log.appendOutput(EventStdout, []byte("world"))
	log.finish(map[string]any{"status": "OK"})
	log.dropOutput()
	events := decodeLines(t, log.read(0).lines)
	types := []string{}
	for _, event := range events {
		types = append(types, event["type"].(string))
	}
	if strings.Join(types, ",") != "gap,request,gap,exit" || events[2]["droppedBytes"].(float64) != 5 {
		t.Fatalf("lines after dropOutput: %v", events)
	}
}

func TestEventSplitterKeepsCharactersWholeAndMarksBinary(t *testing.T) {
	log := newEventLog(EventRingBytes)
	splitter := eventSplitter{eventType: EventStdout}
	text := []byte("Grüße")
	// cut inside ü
	splitter.write(log, text[:3])
	splitter.write(log, text[3:])
	splitter.write(log, []byte{0xff, 0xfe, 'a'})
	long := bytes.Repeat([]byte("ä"), EventDataBytes)
	splitter.write(log, long)
	splitter.write(log, []byte{0xe2, 0x82})
	splitter.flush(log)
	events := decodeLines(t, log.read(0).lines)
	joined := ""
	for _, event := range events[:2] {
		joined += event["data"].(string)
	}
	if joined != "Grüße" {
		t.Fatalf("text: %q (%v)", joined, events[:2])
	}
	binary, _ := base64.StdEncoding.DecodeString(events[2]["dataBase64"].(string))
	if !bytes.Equal(binary, []byte{0xff, 0xfe, 'a'}) {
		t.Fatalf("binary line: %v", events[2])
	}
	rebuilt := ""
	for _, event := range events[3 : len(events)-1] {
		data := event["data"].(string)
		if len(data) > EventDataBytes {
			t.Fatalf("line of %d bytes", len(data))
		}
		rebuilt += data
	}
	if rebuilt != string(long) {
		t.Fatalf("long text was cut wrongly: %d of %d bytes", len(rebuilt), len(long))
	}
	tail, _ := base64.StdEncoding.DecodeString(events[len(events)-1]["dataBase64"].(string))
	if !bytes.Equal(tail, []byte{0xe2, 0x82}) {
		t.Fatalf("flushed rest: %v", events[len(events)-1])
	}
}
