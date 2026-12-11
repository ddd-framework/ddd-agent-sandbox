package main

// The ConfigMap backend of the ledger (BROKER_LEDGER=configmap): the Kubernetes API over HTTPS with the mounted
// ServiceAccount token and CA, in the namespace BROKER_LEDGER_NAMESPACE. One ConfigMap per shard, its content in
// data["ledger.json"]; get, list (label selector), create, update with metadata.resourceVersion (409 → the caller
// re-reads and applies again). A hand-written client: no module dependency.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ledgerDataKey = "ledger.json"
	// ledgerLabelSelector selects the shards (and nothing else of the state namespace)
	ledgerComponentLabel = "app.kubernetes.io/component"
	ledgerComponentValue = "sandbox-ledger"
	ledgerPartOfLabel    = "app.kubernetes.io/part-of"
	ledgerPartOfValue    = "ddd-agent-sandbox"
	// DefaultServiceAccountDir: where Kubernetes mounts the token, CA and namespace
	DefaultServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	kubernetesAnswerLimit    = 64 << 20
)

type configMapLedgerStore struct {
	baseURL   string
	namespace string
	tokenFile string
	client    *http.Client
}

// newConfigMapLedgerStore builds the client from the in-cluster environment: KUBERNETES_SERVICE_HOST/PORT (or
// apiURL), the token and CA of serviceAccountDir.
func newConfigMapLedgerStore(apiURL, namespace, serviceAccountDir string) (*configMapLedgerStore, error) {
	if namespace == "" {
		return nil, errors.New("BROKER_LEDGER=configmap needs BROKER_LEDGER_NAMESPACE (the state namespace of the ledger)")
	}
	if serviceAccountDir == "" {
		serviceAccountDir = DefaultServiceAccountDir
	}
	if apiURL == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" || port == "" {
			return nil, errors.New("BROKER_LEDGER=configmap runs in a cluster (KUBERNETES_SERVICE_HOST and _PORT are not set)")
		}
		apiURL = "https://" + net.JoinHostPort(host, port)
	}
	caContent, err := os.ReadFile(filepath.Join(serviceAccountDir, "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("ledger: the ServiceAccount CA cannot be read (is a token mounted?): %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caContent) {
		return nil, errors.New("ledger: the ServiceAccount CA holds no certificate")
	}
	tokenFile := filepath.Join(serviceAccountDir, "token")
	if _, err := os.Stat(tokenFile); err != nil {
		return nil, fmt.Errorf("ledger: the ServiceAccount token cannot be read: %w", err)
	}
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	}
	return newConfigMapLedgerStoreWith(apiURL, namespace, tokenFile, &http.Client{Transport: transport, Timeout: 15 * time.Second}), nil
}

func newConfigMapLedgerStoreWith(apiURL, namespace, tokenFile string, client *http.Client) *configMapLedgerStore {
	return &configMapLedgerStore{baseURL: strings.TrimRight(apiURL, "/"), namespace: namespace, tokenFile: tokenFile, client: client}
}

type configMapObject struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   configMapMetadata `json:"metadata"`
	Data       map[string]string `json:"data"`
}

type configMapMetadata struct {
	Name            string            `json:"name"`
	Namespace       string            `json:"namespace,omitempty"`
	ResourceVersion string            `json:"resourceVersion,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
}

type configMapList struct {
	Items    []configMapObject `json:"items"`
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
}

func (store *configMapLedgerStore) collection() string {
	return store.baseURL + "/api/v1/namespaces/" + url.PathEscape(store.namespace) + "/configmaps"
}

// do sends one call; the token is read for every call (it is rotated on disk).
func (store *configMapLedgerStore) do(ctx context.Context, method, target string, body []byte) (int, []byte, error) {
	token, err := os.ReadFile(store.tokenFile)
	if err != nil {
		return 0, nil, fmt.Errorf("ServiceAccount token: %w", err)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := store.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, kubernetesAnswerLimit))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, content, nil
}

func (store *configMapLedgerStore) shardOf(object configMapObject) (StoredShard, bool) {
	data, ok := object.Data[ledgerDataKey]
	if !ok {
		return StoredShard{}, false
	}
	return StoredShard{Name: object.Metadata.Name, Data: []byte(data), Version: object.Metadata.ResourceVersion}, true
}

func (store *configMapLedgerStore) LoadAll(ctx context.Context) ([]StoredShard, error) {
	var shards []StoredShard
	continuation := ""
	for {
		query := url.Values{}
		query.Set("labelSelector", ledgerComponentLabel+"="+ledgerComponentValue)
		query.Set("limit", "250")
		if continuation != "" {
			query.Set("continue", continuation)
		}
		status, content, err := store.do(ctx, http.MethodGet, store.collection()+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("listing the ledger shards answered %d", status)
		}
		var list configMapList
		if err := json.Unmarshal(content, &list); err != nil {
			return nil, fmt.Errorf("listing the ledger shards: %w", err)
		}
		for _, item := range list.Items {
			if _, _, ok := parseLedgerShardName(item.Metadata.Name); !ok {
				continue
			}
			if shard, ok := store.shardOf(item); ok {
				shards = append(shards, shard)
			}
		}
		if list.Metadata.Continue == "" {
			return shards, nil
		}
		continuation = list.Metadata.Continue
	}
}

func (store *configMapLedgerStore) Get(ctx context.Context, name string) (StoredShard, bool, error) {
	status, content, err := store.do(ctx, http.MethodGet, store.collection()+"/"+url.PathEscape(name), nil)
	if err != nil {
		return StoredShard{}, false, err
	}
	switch status {
	case http.StatusNotFound:
		return StoredShard{}, false, nil
	case http.StatusOK:
	default:
		return StoredShard{}, false, fmt.Errorf("reading ledger shard %s answered %d", name, status)
	}
	var object configMapObject
	if err := json.Unmarshal(content, &object); err != nil {
		return StoredShard{}, false, err
	}
	shard, ok := store.shardOf(object)
	if !ok {
		// a ConfigMap of that name without ledger data: read as an empty shard of that version
		return StoredShard{Name: name, Data: []byte(`{"epoch":1,"entries":[],"tombstones":[]}`), Version: object.Metadata.ResourceVersion}, true, nil
	}
	return shard, true, nil
}

// Encode: the ConfigMap object the create (version "") or update sends.
func (store *configMapLedgerStore) Encode(name string, data []byte, version string) ([]byte, error) {
	object := configMapObject{APIVersion: "v1", Kind: "ConfigMap",
		Metadata: configMapMetadata{Name: name, Namespace: store.namespace, ResourceVersion: version,
			Labels: map[string]string{ledgerComponentLabel: ledgerComponentValue, ledgerPartOfLabel: ledgerPartOfValue}},
		Data: map[string]string{ledgerDataKey: string(data)}}
	return json.Marshal(object)
}

func (store *configMapLedgerStore) Put(ctx context.Context, name string, payload []byte, version string) (string, error) {
	method, target := http.MethodPut, store.collection()+"/"+url.PathEscape(name)
	if version == "" {
		method, target = http.MethodPost, store.collection()
	}
	status, content, err := store.do(ctx, method, target, payload)
	if err != nil {
		return "", err
	}
	switch {
	case status == http.StatusConflict || (version != "" && status == http.StatusNotFound):
		return "", errLedgerConflict
	case status == http.StatusOK || status == http.StatusCreated:
	default:
		return "", fmt.Errorf("writing ledger shard %s answered %d", name, status)
	}
	var object configMapObject
	if err := json.Unmarshal(content, &object); err != nil || object.Metadata.ResourceVersion == "" {
		return "", fmt.Errorf("writing ledger shard %s: the answer names no resourceVersion", name)
	}
	return object.Metadata.ResourceVersion, nil
}
