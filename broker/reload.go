package main

// Reload of the tenant file without a restart. Every role compares the file's content (and, in the transfer role,
// the content of the drive credential files the file names) every BROKER_TENANTS_RELOAD_INTERVAL and at once on
// SIGHUP. The content, not the inode, counts: a Kubernetes ConfigMap or Secret volume swaps a symlink, which a watch on
// the file would miss. A changed file is parsed and checked as at start; only a valid one replaces the file in force,
// whole and atomically (Broker.tenants). An invalid one leaves the file in force as it is: an error line on stderr,
// sandbox_broker_tenant_reloads_total{result="error"} and sandbox_broker_tenant_file_invalid 1 until a valid file
// arrives.
//
// What a reload changes, from the next call on: keys (a removed or expired key answers 401, sourceRanges and scopes
// count at once), quotas and rate limits (new creates and the next token of a bucket), ceilings (new creates, PATCH,
// tokens), pools (from the next poll), drive upstreams and credentials (transfer). What it leaves: tokens already
// minted (valid until they expire, whatever key minted them), sandboxes already bound (they keep the limits of their
// bind and end by idle timeout, lifetime or release). A tenant removed from the file: its keys answer 401, its data
// tokens 404 SANDBOX_NOT_FOUND at the edge and its transfers 403 (as for any unknown tenant); its sandboxes are not
// released by the broker, they stay bound until their idle timeout or lifetime ends (adding the tenant again finds them
// by workspace key). The issuer is fixed at start (it is in every token): a file with another issuer is refused.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// watchTenants starts the reload loop: the content check every interval (none when 0) and SIGHUP. The signal is
// registered before it returns, so a SIGHUP right after the start reloads instead of ending the process.
func (broker *Broker) watchTenants(ctx context.Context, interval time.Duration) {
	hangups := make(chan os.Signal, 1)
	signal.Notify(hangups, syscall.SIGHUP)
	go func() {
		defer signal.Stop(hangups)
		var ticks <-chan time.Time
		if interval > 0 {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			ticks = ticker.C
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks:
				broker.reloadTenants(false, "change")
			case <-hangups:
				broker.reloadTenants(true, "SIGHUP")
			}
		}
	}()
}

// reloadTenants reads the tenant file and, when its sources changed (or force), replaces the file in force with it if
// it is valid. It answers whether the file in force was replaced and the reason a changed file was refused.
func (broker *Broker) reloadTenants(force bool, reason string) (bool, error) {
	broker.reloadMutex.Lock()
	defer broker.reloadMutex.Unlock()
	current := broker.tenantFile()
	content, readErr := os.ReadFile(broker.config.TenantsFile)
	// the dependencies (credential files, tenant-id files) of the last refused file count while it is still on disk:
	// correcting one of them retries it, although the tenant file's content and the file in force did not change
	dependencies := current
	if broker.rejectedTenantFile != nil {
		dependencies = broker.rejectedTenantFile
	}
	var digest [32]byte
	if readErr != nil {
		digest = sha256.Sum256([]byte("read error: " + readErr.Error()))
	} else {
		digest = broker.sourceDigest(content, dependencies)
	}
	if !force && digest == broker.tenantsDigest {
		return false, nil
	}
	var candidate *TenantFile
	if readErr == nil {
		if parsed, parseErr := parseTenantFile(content); parseErr == nil {
			candidate = parsed
			// over the candidate's own dependencies, taken before the check: a change of them after it reloads again
			digest = broker.sourceDigest(content, candidate)
		}
	}
	// remembered before the check: an invalid file is reported once per change, not on every tick
	broker.tenantsDigest = digest
	file, err := broker.checkTenantFile(content, readErr, current)
	if err != nil {
		broker.rejectedTenantFile = candidate
		broker.metrics.observeReload(false)
		broker.logger.Error("tenant file not reloaded; the previous configuration stays in force", "reason", reason,
			"path", broker.config.TenantsFile, "error", err.Error())
		return false, err
	}
	broker.rejectedTenantFile = nil
	broker.tenants.Store(file)
	broker.metrics.observeReload(true)
	keys := 0
	for _, tenant := range file.Tenants {
		keys += len(tenant.Keys)
	}
	broker.logger.Info("tenant file reloaded", "reason", reason, "path", broker.config.TenantsFile,
		"tenants", len(file.Tenants), "keys", keys, "pools", len(file.Pools))
	return true, nil
}

// checkTenantFile parses a new tenant file and checks it against the one in force; it reads the drive credentials of
// the transfer role.
func (broker *Broker) checkTenantFile(content []byte, readErr error, current *TenantFile) (*TenantFile, error) {
	if readErr != nil {
		return nil, fmt.Errorf("tenant file: %w", readErr)
	}
	file, err := parseTenantFile(content)
	if err != nil {
		return nil, err
	}
	if current != nil && file.Issuer != current.Issuer {
		return nil, fmt.Errorf("tenant file: issuer %q differs from %q in force (it is in every token; changing it needs a restart)",
			file.Issuer, current.Issuer)
	}
	if broker.config.Roles["transfer"] {
		if err := loadCredentialsInto(file, broker.config.TenantSecretsRoot); err != nil {
			return nil, fmt.Errorf("tenant file: %w", err)
		}
	}
	return file, nil
}

// sourceDigest is the SHA-256 over the tenant file's content and, in the transfer role, over the drive credential files
// the given tenant file names (a rotated credential reloads too).
func (broker *Broker) sourceDigest(content []byte, file *TenantFile) [32]byte {
	hash := sha256.New()
	hash.Write(content)
	if broker.config.Roles["transfer"] && file != nil {
		for _, tenant := range file.Tenants {
			if tenant.Drive == nil {
				continue
			}
			hash.Write([]byte("\x00" + tenant.ID + "\x00"))
			credential, err := os.ReadFile(tenant.Drive.CredentialFile)
			if err != nil {
				hash.Write([]byte("unreadable: " + err.Error()))
				continue
			}
			credentialHash := sha256.Sum256(credential)
			hash.Write(credentialHash[:])
			if broker.config.TenantSecretsRoot != "" {
				// a changed tenant-id marker reloads too (the check of loadCredentialsInto runs again)
				marker, _ := os.ReadFile(filepath.Join(broker.config.TenantSecretsRoot, tenant.ID, tenantIDMarkerFile))
				markerHash := sha256.Sum256(marker)
				hash.Write(markerHash[:])
			}
		}
	}
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	return digest
}
