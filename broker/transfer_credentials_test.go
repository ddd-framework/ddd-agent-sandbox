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

// readSwappingAfterTheCheck checks a credential path, runs swap and reads it: what the read finds after a change on
// disk between the two steps.
func readSwappingAfterTheCheck(t *testing.T, root, tenantID, path string, swap func()) (string, error) {
	t.Helper()
	checked, err := checkTenantSecretPath(root, tenantID, path)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	swap()
	return checked.readCredential()
}

func TestALinkSwappedAfterTheCheckNeverReadsAnotherTenantsCredential(t *testing.T) {
	root := secretDirectories(t)
	link := filepath.Join(root, "tenant-b", "drive", "current")
	if err := os.Symlink(filepath.Join(root, "tenant-b", "drive", "credential"), link); err != nil {
		t.Fatal(err)
	}
	if credential, err := readTenantSecretCredential(root, "tenant-b", link); err != nil || credential != "tenant-b-transfer-credential" {
		t.Fatalf("a link inside the directory: %q %v", credential, err)
	}

	// the link is pointed at tenant-a's credential after it was found inside tenant-b's directory: the read follows
	// the path that was checked, not the link
	if credential, err := readSwappingAfterTheCheck(t, root, "tenant-b", link, func() {
		os.Remove(link)
		if err := os.Symlink(filepath.Join(root, "tenant-a", "drive", "credential"), link); err != nil {
			t.Fatal(err)
		}
	}); err != nil || credential != "tenant-b-transfer-credential" {
		t.Fatalf("a link swapped after the check must not be followed: %q %v", credential, err)
	}

	// the checked file itself becomes a link to tenant-a's credential: the read through the directory handle refuses it
	checked := filepath.Join(root, "tenant-b", "drive", "credential")
	credential, err := readSwappingAfterTheCheck(t, root, "tenant-b", checked, func() {
		os.Remove(checked)
		if err := os.Symlink(filepath.Join(root, "tenant-a", "drive", "credential"), checked); err != nil {
			t.Fatal(err)
		}
	})
	if err == nil || credential != "" || !strings.Contains(err.Error(), "is not readable inside the secret directory of the tenant") {
		t.Fatalf("a file swapped for a link out of the directory must be refused: %q %v", credential, err)
	}
}

func TestADirectorySwappedAfterTheCheckIsCaughtByItsMarker(t *testing.T) {
	root := secretDirectories(t)
	credential := filepath.Join(root, "tenant-b", "drive", "credential")

	// tenant-a's directory takes the place of tenant-b's after the path check
	read, err := readSwappingAfterTheCheck(t, root, "tenant-b", credential, func() {
		if err := os.Rename(filepath.Join(root, "tenant-b"), filepath.Join(root, "tenant-b-old")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, "tenant-a"), filepath.Join(root, "tenant-b")); err != nil {
			t.Fatal(err)
		}
	})
	if err == nil || read != "" || !strings.Contains(err.Error(), "names another tenant") {
		t.Fatalf("the marker read through the same handle must refuse the swapped directory: %q %v", read, err)
	}
}

func TestASecretVolumeLayoutWithDataLinksIsRead(t *testing.T) {
	// the layout of a Kubernetes secret volume: files link to ..data, which links to a timestamped directory
	root := t.TempDir()
	tenantDirectory := filepath.Join(root, "tenant-a")
	if err := os.MkdirAll(filepath.Join(tenantDirectory, "..2026_12_12_00_00_00.1"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tenantDirectory, "..2026_12_12_00_00_00.1", tenantIDMarkerFile), "tenant-a\n")
	writeFile(t, filepath.Join(tenantDirectory, "..2026_12_12_00_00_00.1", "credential"), "tenant-a-transfer-credential\n")
	for _, link := range [][2]string{{"..2026_12_12_00_00_00.1", "..data"}, {"..data/" + tenantIDMarkerFile, tenantIDMarkerFile},
		{"..data/credential", "credential"}} {
		if err := os.Symlink(link[0], filepath.Join(tenantDirectory, link[1])); err != nil {
			t.Fatal(err)
		}
	}
	credential, err := readTenantSecretCredential(root, "tenant-a", filepath.Join(tenantDirectory, "credential"))
	if err != nil || credential != "tenant-a-transfer-credential" {
		t.Fatalf("secret volume layout: %q %v", credential, err)
	}
}

func TestCorrectingTheMarkerOfARefusedTenantReloads(t *testing.T) {
	root := secretDirectories(t)
	credentialOf := func(id string) string { return filepath.Join(root, id, "drive", "credential") }
	bothTenants := twoDriveTenants(credentialOf("tenant-a"), credentialOf("tenant-b"))
	onlyTenantA := bothTenants[:strings.Index(bothTenants, "  - id: tenant-b")]
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeFile(t, path, onlyTenantA)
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

	// tenant-b is added while its marker still names another tenant: refused, once
	writeFile(t, filepath.Join(root, "tenant-b", tenantIDMarkerFile), "tenant-a\n")
	writeFile(t, path, bothTenants)
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err == nil || !strings.Contains(err.Error(), "names another tenant") {
		t.Fatalf("a wrong marker must not reload: %v %v", reloaded, err)
	}
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err != nil {
		t.Fatalf("an unchanged refused file is reported once: %v %v", reloaded, err)
	}

	// only the marker is corrected (tenant file and file in force unchanged): the refused file is tried again
	writeFile(t, filepath.Join(root, "tenant-b", tenantIDMarkerFile), "tenant-b\n")
	if reloaded, err := broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("a corrected marker must reload: %v %v", reloaded, err)
	}
	if got := broker.tenantFile().credentials["tenant-b"]; got != "tenant-b-transfer-credential" {
		t.Fatalf("credential of the added tenant: %q", got)
	}
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err != nil {
		t.Fatalf("no reload without a change: %v %v", reloaded, err)
	}
}

func TestCorrectingTheCredentialOfARefusedTenantReloads(t *testing.T) {
	root := secretDirectories(t)
	credentialOf := func(id string) string { return filepath.Join(root, id, "drive", "credential") }
	bothTenants := twoDriveTenants(credentialOf("tenant-a"), credentialOf("tenant-b"))
	onlyTenantA := bothTenants[:strings.Index(bothTenants, "  - id: tenant-b")]
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeFile(t, path, onlyTenantA)
	content, _ := os.ReadFile(path)
	tenants, _ := parseTenantFile(content)
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, TenantsFile: path, APIURL: "http://api.invalid"},
		tenants, newTestKeys(t, "sandbox.test").ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	broker.tenantsDigest = broker.sourceDigest(content, tenants)

	// tenant-b is added with a missing credential file, then the file appears
	os.Remove(credentialOf("tenant-b"))
	writeFile(t, path, bothTenants)
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err == nil {
		t.Fatalf("a missing credential must not reload: %v %v", reloaded, err)
	}
	writeFile(t, credentialOf("tenant-b"), "tenant-b-transfer-credential\n")
	if reloaded, err := broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("the credential that appeared must reload: %v %v", reloaded, err)
	}
}

func TestARelativeSecretsRootIsMadeAbsoluteWhenRead(t *testing.T) {
	root := secretDirectories(t)
	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relativeRoot, err := filepath.Rel(working, root)
	if err != nil {
		t.Fatal(err)
	}
	config, err := readConfig([]string{"-roles", "transfer", "-api-url", "http://api.invalid", "-tenant-secrets-root", relativeRoot})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(config.TenantSecretsRoot) {
		t.Fatalf("secrets root not absolute: %q", config.TenantSecretsRoot)
	}
	// an absolute credential path is found inside the root that was given relative
	credential, err := readTenantSecretCredential(config.TenantSecretsRoot, "tenant-a", filepath.Join(root, "tenant-a", "drive", "credential"))
	if err != nil || credential != "tenant-a-transfer-credential" {
		t.Fatalf("credential below a relative root: %q %v", credential, err)
	}
}

func TestACredentialRotatedWhileTheStartReadsItReloads(t *testing.T) {
	directory := t.TempDir()
	credentialOf := func(id string) string { return filepath.Join(directory, id) }
	writeFile(t, credentialOf("a"), "credential-of-a\n")
	writeFile(t, credentialOf("b"), "credential-of-b\n")
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeFile(t, path, twoDriveTenants(credentialOf("a"), credentialOf("b")))
	content, _ := os.ReadFile(path)
	tenants, err := parseTenantFile(content)
	if err != nil {
		t.Fatal(err)
	}
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, TenantsFile: path, APIURL: "http://api.invalid"},
		tenants, newTestKeys(t, "sandbox.test").ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// tenant-a's credential is rotated after the start's digest, while the credentials are read: the start keeps the
	// value it read, the digest of the old one makes the next tick reload the new one
	err = broker.startTenantFile(content, func() error {
		if err := broker.loadCredentials(); err != nil {
			return err
		}
		writeFile(t, credentialOf("a"), "rotated-credential-of-a\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := broker.tenantFile().credentials["tenant-a"]; got != "credential-of-a" {
		t.Fatalf("credential read at start: %q", got)
	}
	if reloaded, err := broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("a credential rotated during the start must reload: %v %v", reloaded, err)
	}
	if got := broker.tenantFile().credentials["tenant-a"]; got != "rotated-credential-of-a" {
		t.Fatalf("credential after the reload: %q", got)
	}
}
