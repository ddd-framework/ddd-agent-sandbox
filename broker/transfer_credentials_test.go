package main

// The drive credential of the transfer role belongs to one tenant: a credential of kind TRANSFER of that tenant on a
// multi-tenant drive. Two tenants never share a credential file or a credential, and with BROKER_TENANT_SECRETS_ROOT a
// tenant's credential file lies in its own secret directory, whose tenant-id file names it.

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// twoDriveTenants is a tenant file with tenants tenant-a and tenant-b, each with a drive on the given credential files.
func twoDriveTenants(credentialFileA, credentialFileB string) string {
	block := func(id, keyID, letter, credentialFile string) string {
		return "  - id: " + id + "\n    pools: [default]\n    keys: [{id: " + keyID + ", sha256: " + strings.Repeat(letter, 64) +
			", scopes: [sandboxes:create]}]\n    drive: {upstream: \"http://drive.test:8080\", credentialFile: " + credentialFile + "}\n"
	}
	return "apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
		block("tenant-a", "tenantakey01", "a", credentialFileA) + block("tenant-b", "tenantbkey01", "b", credentialFileB)
}

func TestTwoTenantsNeverNameOneCredentialFile(t *testing.T) {
	directory := t.TempDir()
	shared := filepath.Join(directory, "transfer")
	writeFile(t, shared, "one-credential\n")
	_, err := parseTenantFile([]byte(twoDriveTenants(shared, filepath.Join(directory, ".", "transfer"))))
	if err == nil || !strings.Contains(err.Error(), "drive.credentialFile is the one of tenant tenant-a") {
		t.Fatalf("a shared credential file must be refused: %v", err)
	}
}

func TestTwoTenantsNeverHoldOneCredential(t *testing.T) {
	directory := t.TempDir()
	writeFile(t, filepath.Join(directory, "a"), "same-credential\n")
	writeFile(t, filepath.Join(directory, "b"), " same-credential \n")
	file, err := parseTenantFile([]byte(twoDriveTenants(filepath.Join(directory, "a"), filepath.Join(directory, "b"))))
	if err != nil {
		t.Fatal(err)
	}
	err = loadCredentialsInto(file, "")
	if err == nil || !strings.Contains(err.Error(), "tenants tenant-a and tenant-b name the same drive credential") {
		t.Fatalf("a copied credential must be refused: %v", err)
	}
	writeFile(t, filepath.Join(directory, "b"), "credential-of-b\n")
	if err := loadCredentialsInto(file, ""); err != nil {
		t.Fatal(err)
	}
	if file.credentials["tenant-a"] != "same-credential" || file.credentials["tenant-b"] != "credential-of-b" {
		t.Fatalf("credentials: %v", file.credentials)
	}
}

// secretDirectories builds <root>/<id>/drive/credential and <root>/<id>/tenant-id for both tenants.
func secretDirectories(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, id := range []string{"tenant-a", "tenant-b"} {
		if err := os.MkdirAll(filepath.Join(root, id, "drive"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, id, tenantIDMarkerFile), id+"\n")
		writeFile(t, filepath.Join(root, id, "drive", "credential"), id+"-transfer-credential\n")
	}
	return root
}

func TestASecretsRootKeepsEachCredentialInItsTenantsDirectory(t *testing.T) {
	root := secretDirectories(t)
	credentialOf := func(id string) string { return filepath.Join(root, id, "drive", "credential") }

	file, err := parseTenantFile([]byte(twoDriveTenants(credentialOf("tenant-a"), credentialOf("tenant-b"))))
	if err != nil {
		t.Fatal(err)
	}
	if err := loadCredentialsInto(file, root); err != nil {
		t.Fatalf("each tenant in its own directory: %v", err)
	}

	// an entry copied from another tenant names that tenant's secret
	file, _ = parseTenantFile([]byte(twoDriveTenants(credentialOf("tenant-a"), filepath.Join(root, "tenant-a", tenantIDMarkerFile))))
	if err := loadCredentialsInto(file, root); err == nil || !strings.Contains(err.Error(), "tenant tenant-b") ||
		!strings.Contains(err.Error(), "is not in the secret directory of the tenant") {
		t.Fatalf("another tenant's directory must be refused: %v", err)
	}

	// a link inside the tenant's directory that leads into another tenant's directory
	link := filepath.Join(root, "tenant-b", "drive", "link")
	if err := os.Symlink(credentialOf("tenant-a"), link); err != nil {
		t.Fatal(err)
	}
	file, _ = parseTenantFile([]byte(twoDriveTenants(credentialOf("tenant-a"), link)))
	if err := loadCredentialsInto(file, root); err == nil || !strings.Contains(err.Error(), "is not in the secret directory") {
		t.Fatalf("a link out of the directory must be refused: %v", err)
	}

	// the marker names another tenant (a directory filled with the wrong secrets)
	writeFile(t, filepath.Join(root, "tenant-b", tenantIDMarkerFile), "tenant-a\n")
	file, _ = parseTenantFile([]byte(twoDriveTenants(credentialOf("tenant-a"), credentialOf("tenant-b"))))
	if err := loadCredentialsInto(file, root); err == nil || !strings.Contains(err.Error(), "names another tenant") {
		t.Fatalf("a wrong marker must be refused: %v", err)
	}

	// no marker at all
	os.Remove(filepath.Join(root, "tenant-b", tenantIDMarkerFile))
	if err := loadCredentialsInto(file, root); err == nil || !strings.Contains(err.Error(), "no readable tenant-id file") {
		t.Fatalf("a missing marker must be refused: %v", err)
	}

	// outside any tenant directory, and the root itself
	outside := filepath.Join(t.TempDir(), "credential")
	writeFile(t, outside, "elsewhere\n")
	file, _ = parseTenantFile([]byte(twoDriveTenants(credentialOf("tenant-a"), outside)))
	if err := loadCredentialsInto(file, root); err == nil || !strings.Contains(err.Error(), "is not in the secret directory") {
		t.Fatalf("a file outside the root must be refused: %v", err)
	}
}

func TestAReloadWithACrossTenantCredentialKeepsTheFileInForce(t *testing.T) {
	root := secretDirectories(t)
	credentialOf := func(id string) string { return filepath.Join(root, id, "drive", "credential") }
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeFile(t, path, twoDriveTenants(credentialOf("tenant-a"), credentialOf("tenant-b")))
	content, _ := os.ReadFile(path)
	tenants, err := parseTenantFile(content)
	if err != nil {
		t.Fatal(err)
	}
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, TenantsFile: path, APIURL: "http://api.invalid", TenantSecretsRoot: root},
		tenants, newTestKeys(t, "sandbox.test").ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	broker.tenantsDigest = broker.sourceDigest(content, tenants)

	// the marker of tenant-b changes: the reload notices it and refuses, the credentials in force stay
	writeFile(t, filepath.Join(root, "tenant-b", tenantIDMarkerFile), "tenant-a\n")
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err == nil {
		t.Fatalf("a wrong marker must not reload: %v %v", reloaded, err)
	}
	if got := broker.tenantFile().credentials["tenant-b"]; got != "tenant-b-transfer-credential" {
		t.Fatalf("credential in force: %q", got)
	}

	// tenant-b's credential becomes a copy of tenant-a's
	writeFile(t, filepath.Join(root, "tenant-b", tenantIDMarkerFile), "tenant-b\n")
	writeFile(t, credentialOf("tenant-b"), "tenant-a-transfer-credential\n")
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err == nil || !strings.Contains(err.Error(), "same drive credential") {
		t.Fatalf("a shared credential must not reload: %v %v", reloaded, err)
	}
	if got := broker.tenantFile().credentials["tenant-b"]; got != "tenant-b-transfer-credential" {
		t.Fatalf("credential in force: %q", got)
	}
}
