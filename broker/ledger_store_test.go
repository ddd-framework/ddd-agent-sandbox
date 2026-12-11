package main

// The two ledger stores: the file backend (flock, version CAS, atomic rename) and the ConfigMap backend against a fake
// Kubernetes API (TLS with the ServiceAccount CA and token, list with label selector and continue, create, update with
// resourceVersion; 409 conflicts retried from a fresh read).

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testLedger(t *testing.T, store LedgerStore) *Ledger {
	t.Helper()
	ledger := newLedger(store, newMetrics(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) int64 { return DefaultLedgerWriteBytesPerMinute })
	if err := ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return ledger
}

func testEntry(id string) LedgerEntry {
	return LedgerEntry{SandboxID: id, Pool: "default", WorkspaceKey: "ws-" + id, Generation: 1, RunnerKeyFingerprint: "fp", BootID: "boot",
		Version: 1, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339), RevokedBefore: 1}
}

// sameShardIDs answers n sandbox ids that all fall into one shard.
func sameShardIDs(n int) []string {
	var ids []string
	target := -1
	for len(ids) < n {
		id := newSandboxID()
		if index := ledgerShardIndex(id); target < 0 || index == target {
			target = index
			ids = append(ids, id)
		}
	}
	return ids
}

// exerciseStore: two ledgers (two api processes) on one store write the same shard; the second sees a conflict,
// re-reads and keeps both entries; a third ledger loads both; a release leaves a tombstone.
func exerciseStore(t *testing.T, newStore func() LedgerStore) {
	first, second := testLedger(t, newStore()), testLedger(t, newStore())
	ids := sameShardIDs(3)
	if err := first.bindEntry(context.Background(), "alpha", testEntry(ids[0])); err != nil {
		t.Fatal(err)
	}
	// second holds a stale copy of the shard: its write conflicts, it re-reads and applies again
	if err := second.bindEntry(context.Background(), "alpha", testEntry(ids[1])); err != nil {
		t.Fatalf("write after a concurrent write: %v", err)
	}
	if conflicts := second.metrics.ledgerWrites[labels("tenant", "alpha", "result", "conflict")]; conflicts != 1 {
		t.Fatalf("conflicts: %v", conflicts)
	}
	updated, err := first.update(context.Background(), "alpha", ids[1], func(entry *LedgerEntry) { entry.Generation = 2 })
	if err != nil || updated.Version != 2 || updated.Generation != 2 {
		t.Fatalf("update of the other process's entry: %+v %v", updated, err)
	}
	if released, err := second.release(context.Background(), "alpha", ids[0], nil); err != nil || !released {
		t.Fatalf("release: %v %v", released, err)
	}
	third := testLedger(t, newStore())
	if third.live("alpha", ids[0]) != nil || !third.tombstoned("alpha", ids[0]) {
		t.Fatal("the release is not in the store")
	}
	if entry := third.live("alpha", ids[1]); entry == nil || entry.Version != 2 || entry.Generation != 2 {
		t.Fatalf("the update is not in the store: %+v", entry)
	}
	if third.countLive("beta") != 0 {
		t.Fatal("beta sees alpha's entries")
	}
}

func TestFileLedgerStore(t *testing.T) {
	directory := t.TempDir()
	exerciseStore(t, func() LedgerStore {
		store, err := newFileLedgerStore(directory)
		if err != nil {
			t.Fatal(err)
		}
		return store
	})
	names, _ := filepath.Glob(filepath.Join(directory, ledgerNamePrefix+"alpha-*.json"))
	if len(names) != 1 {
		t.Fatalf("shard files: %v", names)
	}
	leftovers, _ := filepath.Glob(filepath.Join(directory, ".write-*"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left: %v", leftovers)
	}
	// concurrent writers on one directory: every entry lands
	store, _ := newFileLedgerStore(directory)
	ledgers := []*Ledger{testLedger(t, store), testLedger(t, store), testLedger(t, store)}
	ids := sameShardIDs(30)
	var wait sync.WaitGroup
	for index, id := range ids {
		wait.Add(1)
		go func(ledger *Ledger, id string) {
			defer wait.Done()
			if err := ledger.bindEntry(context.Background(), "gamma", testEntry(id)); err != nil {
				t.Errorf("bind %s: %v", id, err)
			}
		}(ledgers[index%3], id)
	}
	wait.Wait()
	if count := testLedger(t, store).countLive("gamma"); count != 30 {
		t.Fatalf("concurrent writers kept %d of 30 entries", count)
	}
}

// fakeKubernetes: the ConfigMap part of the Kubernetes API the ledger uses.
type fakeKubernetes struct {
	t         *testing.T
	token     string
	namespace string

	mutex    sync.Mutex
	objects  map[string]configMapObject
	revision int64
	requests atomic.Int32
	// conflictNext: the next update answers 409 although its resourceVersion matches (another writer won)
	conflictNext atomic.Bool
	down         atomic.Bool
}

func (api *fakeKubernetes) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	api.requests.Add(1)
	if api.down.Load() {
		writer.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if request.Header.Get("Authorization") != "Bearer "+api.token {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	prefix := "/api/v1/namespaces/" + api.namespace + "/configmaps"
	if !strings.HasPrefix(request.URL.Path, prefix) {
		writer.WriteHeader(http.StatusForbidden)
		return
	}
	name := strings.TrimPrefix(strings.TrimPrefix(request.URL.Path, prefix), "/")
	api.mutex.Lock()
	defer api.mutex.Unlock()
	write := func(status int, value any) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		json.NewEncoder(writer).Encode(value)
	}
	switch {
	case request.Method == "GET" && name == "":
		if request.URL.Query().Get("labelSelector") != ledgerComponentLabel+"="+ledgerComponentValue {
			write(400, map[string]string{"reason": "BadRequest"})
			return
		}
		var names []string
		for key := range api.objects {
			names = append(names, key)
		}
		// pages of 2 (continue = index)
		start, _ := strconv.Atoi(request.URL.Query().Get("continue"))
		list := configMapList{}
		sortStrings(names)
		for index := start; index < len(names) && index < start+2; index++ {
			list.Items = append(list.Items, api.objects[names[index]])
		}
		if start+2 < len(names) {
			list.Metadata.Continue = strconv.Itoa(start + 2)
		}
		write(200, list)
	case request.Method == "GET":
		object, found := api.objects[name]
		if !found {
			write(404, map[string]string{"reason": "NotFound"})
			return
		}
		write(200, object)
	case request.Method == "POST" && name == "":
		var object configMapObject
		json.NewDecoder(request.Body).Decode(&object)
		if _, exists := api.objects[object.Metadata.Name]; exists {
			write(409, map[string]string{"reason": "AlreadyExists"})
			return
		}
		api.revision++
		object.Metadata.ResourceVersion = strconv.FormatInt(api.revision, 10)
		api.objects[object.Metadata.Name] = object
		write(201, object)
	case request.Method == "PUT":
		var object configMapObject
		json.NewDecoder(request.Body).Decode(&object)
		current, found := api.objects[name]
		if !found {
			write(404, map[string]string{"reason": "NotFound"})
			return
		}
		if api.conflictNext.CompareAndSwap(true, false) {
			// another writer updated the object in between
			api.revision++
			current.Metadata.ResourceVersion = strconv.FormatInt(api.revision, 10)
			api.objects[name] = current
			write(409, map[string]string{"reason": "Conflict"})
			return
		}
		if object.Metadata.ResourceVersion != current.Metadata.ResourceVersion {
			write(409, map[string]string{"reason": "Conflict"})
			return
		}
		api.revision++
		object.Metadata.ResourceVersion = strconv.FormatInt(api.revision, 10)
		api.objects[name] = object
		write(200, object)
	default:
		write(405, map[string]string{"reason": "MethodNotAllowed"})
	}
}

func sortStrings(values []string) {
	for left := range values {
		for right := left + 1; right < len(values); right++ {
			if values[right] < values[left] {
				values[left], values[right] = values[right], values[left]
			}
		}
	}
}

func TestConfigMapLedgerStore(t *testing.T) {
	api := &fakeKubernetes{t: t, token: "sa-token", namespace: "sandbox-state", objects: map[string]configMapObject{}}
	server := httptest.NewTLSServer(api)
	defer server.Close()
	// the ServiceAccount mount: token and the cluster CA
	accountDir := t.TempDir()
	os.WriteFile(filepath.Join(accountDir, "token"), []byte("sa-token\n"), 0o600)
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	os.WriteFile(filepath.Join(accountDir, "ca.crt"), certificate, 0o644)
	newStore := func() LedgerStore {
		store, err := newConfigMapLedgerStore(server.URL, "sandbox-state", accountDir)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	exerciseStore(t, newStore)
	// labels and data key of a shard
	api.mutex.Lock()
	for name, object := range api.objects {
		if object.Metadata.Labels[ledgerComponentLabel] != ledgerComponentValue || object.Data[ledgerDataKey] == "" || !strings.HasPrefix(name, ledgerNamePrefix) {
			t.Fatalf("shard object: %+v", object)
		}
	}
	api.mutex.Unlock()
	// a 409 from another writer in between: re-read, applied again
	ledger := testLedger(t, newStore())
	id := sameShardIDs(1)[0]
	if err := ledger.bindEntry(context.Background(), "delta", testEntry(id)); err != nil {
		t.Fatal(err)
	}
	api.conflictNext.Store(true)
	updated, err := ledger.update(context.Background(), "delta", id, func(entry *LedgerEntry) { entry.Generation = 5 })
	if err != nil || updated.Generation != 5 || updated.Version != 2 {
		t.Fatalf("update after a 409: %+v %v", updated, err)
	}
	// pagination: several shards over pages of 2
	for _, extra := range []string{"sbx_aaaaaaaaaaaaaaaaaaaaaaaaab", "sbx_aaaaaaaaaaaaaaaaaaaaaaaaac", "sbx_aaaaaaaaaaaaaaaaaaaaaaaaad"} {
		ledger.bindEntry(context.Background(), "epsilon", testEntry(extra))
	}
	if count := testLedger(t, newStore()).countLive("epsilon"); count != 3 {
		t.Fatalf("entries after a paginated load: %d", count)
	}
	// unreachable: the mutation fails closed, nothing changes in memory
	api.down.Store(true)
	if _, err := ledger.update(context.Background(), "delta", id, func(entry *LedgerEntry) { entry.Generation = 9 }); err != errLedgerUnavailable {
		t.Fatalf("store down: %v", err)
	}
	if ledger.live("delta", id).Generation != 5 {
		t.Fatal("a failed write changed the ledger in memory")
	}
	api.down.Store(false)
	// a wrong token is refused by the API (the store reads the token for every call)
	os.WriteFile(filepath.Join(accountDir, "token"), []byte("rotated-elsewhere\n"), 0o600)
	if _, err := newStore().LoadAll(context.Background()); err == nil {
		t.Fatal("a wrong token loaded the ledger")
	}
	// the store refuses to start without CA or namespace
	if _, err := newConfigMapLedgerStore(server.URL, "", accountDir); err == nil {
		t.Fatal("no namespace")
	}
	if _, err := newConfigMapLedgerStore(server.URL, "sandbox-state", t.TempDir()); err == nil {
		t.Fatal("no CA")
	}
}

// A ConfigMap write is the shard JSON inside the object: its size counts against 64 KiB, so the limit holds for the
// bytes sent.
func TestConfigMapPayloadCountsAgainstTheShardLimit(t *testing.T) {
	store := newConfigMapLedgerStoreWith("https://api.invalid", "sandbox-state", "/dev/null", http.DefaultClient)
	data := []byte(`{"epoch":1,"entries":[],"tombstones":[]}`)
	payload, err := store.Encode(ledgerShardName("alpha", 3), data, "17")
	if err != nil || len(payload) <= len(data) || !strings.Contains(string(payload), `"resourceVersion":"17"`) {
		t.Fatalf("payload: %s %v", payload, err)
	}
	for _, name := range []string{"sandbox-ledger-alpha-3", "sandbox-ledger-tenant-with-dashes-15"} {
		if _, _, ok := parseLedgerShardName(name); !ok {
			t.Fatalf("%s not parsed", name)
		}
	}
	for _, name := range []string{"sandbox-ledger-alpha-16", "sandbox-ledger--1", "other-alpha-1", "sandbox-ledger-alpha"} {
		if _, _, ok := parseLedgerShardName(name); ok {
			t.Fatalf("%s parsed", name)
		}
	}
}

// A release waiting for budget never holds its shard: another write to the same shard is answered at once (here
// refused with LEDGER_BUDGET), not queued behind the waiting release.
func TestWaitingReleaseDoesNotBlockItsShard(t *testing.T) {
	store, err := newFileLedgerStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ledger := newLedger(store, newMetrics(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) int64 { return 1 })
	frozen := time.Now()
	var offset atomic.Int64
	ledger.now = func() time.Time { return frozen.Add(time.Duration(offset.Load())) }
	if err := ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids := sameShardIDs(3)
	// the first write of the window always passes; the budget (1 byte) is then spent
	if err := ledger.bindEntry(context.Background(), "alpha", testEntry(ids[0])); err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		_, err := ledger.release(context.Background(), "alpha", ids[0], nil)
		released <- err
	}()
	time.Sleep(100 * time.Millisecond)
	select {
	case err := <-released:
		t.Fatalf("the release did not wait for budget: %v", err)
	default:
	}
	answered := make(chan error, 1)
	go func() { answered <- ledger.bindEntry(context.Background(), "alpha", testEntry(ids[1])) }()
	select {
	case err := <-answered:
		var budget *ledgerBudgetError
		if !errors.As(err, &budget) {
			t.Fatalf("a write beside a waiting release: %v", err)
		}
	case <-time.After(2 * time.Second):
		offset.Add(int64(time.Hour))
		t.Fatal("a write to the shard of a waiting release was blocked")
	}
	offset.Add(int64(2 * time.Minute))
	select {
	case err := <-released:
		if err != nil {
			t.Fatalf("release after the window: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the release never landed")
	}
	if !ledger.tombstoned("alpha", ids[0]) {
		t.Fatal("no tombstone")
	}
}

// A tombstone is kept minutes, not until the sandbox's hard deadline: a tenant's churn cannot fill its shards. A bind
// the runner refused leaves no tombstone at all (discard).
func TestTombstonesAreShortAndFailedBindsLeaveNone(t *testing.T) {
	store, err := newFileLedgerStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ledger := testLedger(t, store)
	now := time.Now()
	ledger.now = func() time.Time { return now }
	ids := sameShardIDs(2)
	released, failed := testEntry(ids[0]), testEntry(ids[1])
	released.ExpiresAt = now.Add(24 * time.Hour).UTC().Format(time.RFC3339)
	for _, entry := range []LedgerEntry{released, failed} {
		if err := ledger.bindEntry(context.Background(), "alpha", entry); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := ledger.release(context.Background(), "alpha", released.SandboxID, nil); !ok || err != nil {
		t.Fatalf("release: %v %v", ok, err)
	}
	if err := ledger.discard(context.Background(), "alpha", failed.SandboxID); err != nil {
		t.Fatal(err)
	}
	if !ledger.tombstoned("alpha", released.SandboxID) || ledger.tombstoned("alpha", failed.SandboxID) || ledger.live("alpha", failed.SandboxID) != nil {
		t.Fatal("release keeps a tombstone, discard none and no entry")
	}
	for _, tombstone := range ledger.tombstones() {
		if until := parseTime(tombstone.Until); until.After(now.Add(ledgerTombstoneLifetime)) {
			t.Fatalf("a tombstone lives until %s (the sandbox's deadline), not minutes", tombstone.Until)
		}
	}
	// past its lifetime the next write of the shard prunes it
	now = now.Add(ledgerTombstoneLifetime + time.Second)
	if err := ledger.bindEntry(context.Background(), "alpha", testEntry(sameShardIDsLike(released.SandboxID))); err != nil {
		t.Fatal(err)
	}
	if ledger.tombstoned("alpha", released.SandboxID) {
		t.Fatal("the tombstone outlived its lifetime")
	}
}

// sameShardIDsLike answers a new sandbox id in the shard of id.
func sameShardIDsLike(id string) string {
	for {
		candidate := newSandboxID()
		if ledgerShardIndex(candidate) == ledgerShardIndex(id) {
			return candidate
		}
	}
}

// committedThenFailingStore commits a Put and then answers an error (a timeout after the commit).
type committedThenFailingStore struct {
	LedgerStore
	fail atomic.Bool
}

func (store *committedThenFailingStore) Put(ctx context.Context, name string, payload []byte, version string) (string, error) {
	newVersion, err := store.LedgerStore.Put(ctx, name, payload, version)
	if err == nil && store.fail.Load() {
		return "", errors.New("timeout after the commit")
	}
	return newVersion, err
}

// An unclear write (the store committed, the answer failed): the caller gets 503, and the ledger reads the shard back,
// so a release that landed ends the binding in memory too (it is not routed on until some later write).
func TestUnclearLedgerWriteReadsTheShardBack(t *testing.T) {
	fileStore, err := newFileLedgerStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &committedThenFailingStore{LedgerStore: fileStore}
	ledger := testLedger(t, store)
	entry := testEntry(newSandboxID())
	if err := ledger.bindEntry(context.Background(), "alpha", entry); err != nil {
		t.Fatal(err)
	}
	store.fail.Store(true)
	if _, err := ledger.release(context.Background(), "alpha", entry.SandboxID, nil); !errors.Is(err, errLedgerUnavailable) {
		t.Fatalf("the unclear release: %v", err)
	}
	if ledger.live("alpha", entry.SandboxID) != nil || !ledger.tombstoned("alpha", entry.SandboxID) {
		t.Fatal("the release that landed in the store is still live in memory")
	}
}
