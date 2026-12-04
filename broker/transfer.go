package main

// The transfer role: the runners' only way out. A runner sends its drive transfers here as an HTTP
// proxy (absolute-form request lines, drive_transfer.go) with the sandbox's transfer token in X-Transfer-Token. The
// role checks the token (audience sandbox-transfer, tenant, expiry), allows only GET/HEAD/PUT/POST below
// /drive-content/workingCopies/ on a host name of that tenant's drive, and forwards to the tenant's upstream with the
// tenant's credential. Like the nginx proxy it replaces, it keeps the request's Host header (the drive host the
// application named) and replaces Authorization; the drive service binds a working-copy token to the host of that
// credential. Bodies stream in both directions.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
)

const transferPathPrefix = "/drive-content/workingCopies/"

func (broker *Broker) transferHandler() http.Handler {
	return broker.withAudit("transfer", http.HandlerFunc(broker.serveTransfer))
}

func transferRefused(writer http.ResponseWriter, request *http.Request, message string) {
	writeAPIError(writer, request, newAPIError(403, "TRANSFER_REFUSED", message))
}

func (broker *Broker) serveTransfer(writer http.ResponseWriter, request *http.Request) {
	record := auditOf(request)
	if request.URL.Host == "" && request.Method == http.MethodGet && request.URL.Path == "/healthz" {
		record.Route = "GET /healthz"
		writeJSON(writer, http.StatusOK, map[string]any{"status": "ok", "roles": []string{"transfer"}, "version": version})
		return
	}
	// the route label is a fixed set: a client's method text never becomes a metric label (unbounded series)
	method := "OTHER"
	switch request.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost:
		method = request.Method
	}
	record.Route = method + " " + transferPathPrefix + "*"
	token := request.Header.Get("X-Transfer-Token")
	claims, err := broker.verifier.verify(token, AudienceTransfer, broker.now())
	if err != nil {
		message := "transfer token missing or invalid"
		if errors.Is(err, errTokenExpired) {
			message = "transfer token expired"
		}
		transferRefused(writer, request, message)
		return
	}
	record.Tenant, record.SandboxID, record.TokenID = claims.Tenant, claims.Subject, claims.ID
	tenants := broker.tenantFile()
	tenant := tenants.tenantsByID[claims.Tenant]
	credential := tenants.credentials[claims.Tenant]
	if tenant == nil || tenant.Drive == nil || credential == "" {
		transferRefused(writer, request, "this tenant has no drive")
		return
	}
	if method == "OTHER" {
		transferRefused(writer, request, "method not allowed")
		return
	}
	if !transferPathAllowed(request) {
		transferRefused(writer, request, "path not allowed")
		return
	}
	sum := sha256.Sum256([]byte(request.URL.Path))
	record.PathSHA256 = hex.EncodeToString(sum[:])
	hostName := request.Host
	if host, _, splitErr := net.SplitHostPort(hostName); splitErr == nil {
		hostName = host
	}
	if !tenant.Drive.allowedHosts[strings.ToLower(hostName)] {
		transferRefused(writer, request, "host is not this tenant's drive")
		return
	}
	// beside api/edge in one process the role knows the table: a released (or lost) sandbox's token ends at once.
	// Alone (the shipped Deployment) it has no table; its tokens end 300 s after the sandbox's expiry.
	if broker.table != nil {
		if live := broker.table.lookup(request.Context(), claims.Subject); live == nil || live.Tenant != claims.Tenant {
			transferRefused(writer, request, "the sandbox of this transfer token is no longer live")
			return
		}
	}
	upstream := tenant.Drive.upstream
	outgoing, err := http.NewRequestWithContext(request.Context(), request.Method,
		upstream.Scheme+"://"+upstream.Host+request.URL.EscapedPath(), request.Body)
	if err != nil {
		writeAPIError(writer, request, newAPIError(500, "INTERNAL", "the transfer could not be forwarded"))
		return
	}
	outgoing.URL.RawQuery = request.URL.RawQuery
	outgoing.Header = request.Header.Clone()
	stripHopAndForwarding(outgoing.Header)
	outgoing.Header.Del("X-Transfer-Token")
	outgoing.Header.Del("Authorization")
	outgoing.Header.Del("Cookie")
	for name := range outgoing.Header {
		if strings.HasPrefix(strings.ToLower(name), "x-sandbox-") {
			delete(outgoing.Header, name)
		}
	}
	outgoing.Header.Set("Authorization", "Bearer "+credential)
	if peer, _, splitErr := net.SplitHostPort(request.RemoteAddr); splitErr == nil {
		outgoing.Header.Set("X-Forwarded-For", peer)
	}
	outgoing.Host = request.Host
	outgoing.ContentLength = request.ContentLength
	if request.ContentLength == 0 {
		outgoing.Body = http.NoBody
	}
	response, err := broker.transferTransport.RoundTrip(outgoing)
	if err != nil {
		if request.Context().Err() != nil {
			return
		}
		writeAPIError(writer, request, newAPIError(502, "UPSTREAM_UNREACHABLE", "the tenant's drive did not answer"))
		return
	}
	broker.copyResponse(writer, response, record, false)
}

// transferPathAllowed: below the working-copy prefix, no dot segments, no encoded slash or backslash (the path is
// compared after decoding and must equal its escaped form's meaning).
func transferPathAllowed(request *http.Request) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, transferPathPrefix) || len(path) == len(transferPathPrefix) {
		return false
	}
	lowered := strings.ToLower(request.URL.EscapedPath())
	if strings.Contains(lowered, "%2f") || strings.Contains(lowered, "%5c") || strings.Contains(path, "\\") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return !strings.Contains(path, "//")
}
