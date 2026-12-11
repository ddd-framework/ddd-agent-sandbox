package main

// The file backend of the ledger (BROKER_LEDGER=file): a directory (BROKER_LEDGER_DIR), one file per shard
// `<name>.json` = {"version": n, "shard": <shard>}. A write takes an exclusive flock on `<dir>/.lock`, compares the
// version, writes a temporary file, syncs it and renames it into place (compose and single-host deployments).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type fileLedgerStore struct {
	directory string
}

type fileLedgerShard struct {
	Version int64           `json:"version"`
	Shard   json.RawMessage `json:"shard"`
}

func newFileLedgerStore(directory string) (*fileLedgerStore, error) {
	if directory == "" {
		return nil, errors.New("BROKER_LEDGER=file needs BROKER_LEDGER_DIR")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("BROKER_LEDGER_DIR: %w", err)
	}
	return &fileLedgerStore{directory: directory}, nil
}

// lock takes the directory's exclusive lock; the answer releases it.
func (store *fileLedgerStore) lock() (func(), error) {
	handle, err := os.OpenFile(filepath.Join(store.directory, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(handle.Fd()), syscall.LOCK_EX); err != nil {
		handle.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(handle.Fd()), syscall.LOCK_UN)
		handle.Close()
	}, nil
}

func (store *fileLedgerStore) path(name string) string {
	return filepath.Join(store.directory, name+".json")
}

func (store *fileLedgerStore) read(name string) (StoredShard, bool, error) {
	content, err := os.ReadFile(store.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return StoredShard{}, false, nil
	}
	if err != nil {
		return StoredShard{}, false, err
	}
	var file fileLedgerShard
	if err := json.Unmarshal(content, &file); err != nil {
		return StoredShard{}, false, fmt.Errorf("ledger file %s: %w", name, err)
	}
	return StoredShard{Name: name, Data: file.Shard, Version: strconv.FormatInt(file.Version, 10)}, true, nil
}

func (store *fileLedgerStore) LoadAll(_ context.Context) ([]StoredShard, error) {
	unlock, err := store.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	names, err := os.ReadDir(store.directory)
	if err != nil {
		return nil, err
	}
	var shards []StoredShard
	for _, item := range names {
		name, ok := strings.CutSuffix(item.Name(), ".json")
		if !ok || item.IsDir() {
			continue
		}
		if _, _, valid := parseLedgerShardName(name); !valid {
			continue
		}
		shard, found, err := store.read(name)
		if err != nil {
			return nil, err
		}
		if found {
			shards = append(shards, shard)
		}
	}
	return shards, nil
}

func (store *fileLedgerStore) Get(_ context.Context, name string) (StoredShard, bool, error) {
	unlock, err := store.lock()
	if err != nil {
		return StoredShard{}, false, err
	}
	defer unlock()
	return store.read(name)
}

// Encode: the file content with the version the write will give it.
func (store *fileLedgerStore) Encode(_ string, data []byte, version string) ([]byte, error) {
	next := int64(1)
	if version != "" {
		current, err := strconv.ParseInt(version, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("ledger version %q is not ours", version)
		}
		next = current + 1
	}
	return json.Marshal(fileLedgerShard{Version: next, Shard: data})
}

func (store *fileLedgerStore) Put(_ context.Context, name string, payload []byte, version string) (string, error) {
	unlock, err := store.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	current, found, err := store.read(name)
	if err != nil {
		return "", err
	}
	if (version == "") == found || (found && current.Version != version) {
		return "", errLedgerConflict
	}
	var written fileLedgerShard
	if err := json.Unmarshal(payload, &written); err != nil {
		return "", err
	}
	temporary, err := os.CreateTemp(store.directory, ".write-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(payload); err != nil {
		temporary.Close()
		return "", err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(temporary.Name(), store.path(name)); err != nil {
		return "", err
	}
	if directory, err := os.Open(store.directory); err == nil {
		directory.Sync()
		directory.Close()
	}
	return strconv.FormatInt(written.Version, 10), nil
}
