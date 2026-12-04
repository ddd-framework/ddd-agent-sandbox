package main

// HTTP plumbing shared by the roles: error answers, a small router whose misses answer
// 404 ROUTE_NOT_FOUND (also for a wrong method), request ids, the counting response writer (flushes pass through)
// and the audit record of a call.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type apiError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
	Headers map[string]string
}

func newAPIError(status int, code, message string) *apiError {
	return &apiError{Status: status, Code: code, Message: message}
}

func (err *apiError) with(key string, value any) *apiError {
	if err.Details == nil {
		err.Details = map[string]any{}
	}
	err.Details[key] = value
	return err
}

func (err *apiError) header(name, value string) *apiError {
	if err.Headers == nil {
		err.Headers = map[string]string{}
	}
	err.Headers[name] = value
	return err
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	encoder.Encode(value)
}

// writeAPIError answers {"error", "message", "requestId", …details} and notes the code in the audit record.
func writeAPIError(writer http.ResponseWriter, request *http.Request, err *apiError) {
	record := auditOf(request)
	body := map[string]any{"error": err.Code, "message": err.Message}
	if record != nil {
		record.ErrorCode = err.Code
		body["requestId"] = record.RequestID
	}
	for key, value := range err.Details {
		body[key] = value
	}
	for name, value := range err.Headers {
		writer.Header().Set(name, value)
	}
	writeJSON(writer, err.Status, body)
}

// route: METHOD and a pattern of literal segments, `{name}` (one segment) and a final `{name...}` (the rest, at
// least one segment).
type route struct {
	method   string
	pattern  string
	segments []string
	handler  func(http.ResponseWriter, *http.Request, map[string]string)
}

type router struct {
	routes []*route
}

func (router *router) handle(method, pattern string, handler func(http.ResponseWriter, *http.Request, map[string]string)) {
	router.routes = append(router.routes, &route{method: method, pattern: pattern,
		segments: strings.Split(strings.Trim(pattern, "/"), "/"), handler: handler})
}

// match answers the route and its parameters for a method and an (unescaped) path.
func (router *router) match(method, path string) (*route, map[string]string) {
	if !strings.HasPrefix(path, "/") {
		return nil, nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if strings.HasSuffix(path, "/") && path != "/" {
		return nil, nil
	}
	for _, candidate := range router.routes {
		if candidate.method != method {
			continue
		}
		if params, ok := matchSegments(candidate.segments, parts); ok {
			return candidate, params
		}
	}
	return nil, nil
}

func matchSegments(pattern, parts []string) (map[string]string, bool) {
	params := map[string]string{}
	for index, segment := range pattern {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "...}") {
			if index >= len(parts) {
				return nil, false
			}
			rest := parts[index:]
			for _, part := range rest {
				if part == "" || part == "." || part == ".." {
					return nil, false
				}
			}
			params[segment[1:len(segment)-4]] = strings.Join(rest, "/")
			return params, true
		}
		if index >= len(parts) {
			return nil, false
		}
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			if parts[index] == "" {
				return nil, false
			}
			params[segment[1:len(segment)-1]] = parts[index]
			continue
		}
		if segment != parts[index] {
			return nil, false
		}
	}
	return params, len(pattern) == len(parts)
}

// auditRecord is one JSON line per call. Never: env values, output, file contents, tokens, keys,
// file names (only their hash).
type auditRecord struct {
	Time          string `json:"time"`
	Kind          string `json:"kind"`
	RequestID     string `json:"requestId"`
	Role          string `json:"role"`
	Tenant        string `json:"tenant,omitempty"`
	KeyID         string `json:"keyId,omitempty"`
	TokenID       string `json:"jti,omitempty"`
	SandboxID     string `json:"sandboxId,omitempty"`
	Method        string `json:"method"`
	Route         string `json:"route"`
	Status        int    `json:"status"`
	ErrorCode     string `json:"error,omitempty"`
	DurationMs    int64  `json:"durationMs"`
	BytesIn       int64  `json:"bytesIn"`
	BytesOut      int64  `json:"bytesOut"`
	Source        string `json:"source,omitempty"`
	GatewayID     string `json:"gatewayTokenId,omitempty"`
	ExecID        string `json:"execId,omitempty"`
	CommandSHA256 string `json:"commandSha256,omitempty"`
	CommandText   string `json:"commandText,omitempty"`
	PathSHA256    string `json:"pathSha256,omitempty"`
	Pool          string `json:"pool,omitempty"`
	Event         string `json:"event,omitempty"`
	CanceledByCli bool   `json:"clientCanceled,omitempty"`

	started time.Time
}

type auditKey struct{}

func auditOf(request *http.Request) *auditRecord {
	record, _ := request.Context().Value(auditKey{}).(*auditRecord)
	return record
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// countingWriter counts status and bytes and lets flushes through (http.ResponseController reaches Flush and the
// underlying writer by Unwrap). Before every write it renews the connection's write deadline by idle: a client that
// reads nothing for that long is cut, a slow but moving one is not.
type countingWriter struct {
	http.ResponseWriter
	controller *http.ResponseController
	idle       time.Duration
	status     int
	bytes      int64
}

func (writer *countingWriter) renew() {
	if writer.idle > 0 {
		writer.controller.SetWriteDeadline(time.Now().Add(writer.idle))
	}
}

func (writer *countingWriter) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
	writer.renew()
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *countingWriter) Write(data []byte) (int, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	writer.renew()
	written, err := writer.ResponseWriter.Write(data)
	writer.bytes += int64(written)
	return written, err
}

func (writer *countingWriter) Flush() {
	writer.renew()
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (writer *countingWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

// countingReader counts the body's bytes (atomic: the transport may still read a forwarded body while the handler
// ends) and renews the connection's read deadline by idle before every read; at the body's end it clears the
// deadline again, so the server's background read of a long answer is never cut.
type countingReader struct {
	io.ReadCloser
	controller *http.ResponseController
	idle       time.Duration
	bytes      atomic.Int64
}

func (reader *countingReader) Read(data []byte) (int, error) {
	if reader.idle > 0 {
		reader.controller.SetReadDeadline(time.Now().Add(reader.idle))
	}
	read, err := reader.ReadCloser.Read(data)
	reader.bytes.Add(int64(read))
	if err == io.EOF && reader.idle > 0 {
		// the whole body is in: the server's background read (client gone?) must not hit the deadline. After any
		// other error the expired deadline stays, so the server closes the connection instead of reading on
		reader.controller.SetReadDeadline(time.Time{})
	}
	return read, err
}

// withAudit wraps a role's handler: request id, counting, one audit line at the end, metrics.
func (broker *Broker) withAudit(role string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestID := request.Header.Get("X-Request-Id")
		if !requestIDPattern.MatchString(requestID) {
			requestID = randomToken(12)
		}
		record := &auditRecord{Kind: "call", RequestID: requestID, Role: role, Method: request.Method,
			Route: "unmatched", Source: broker.clientAddress(request).String(), started: time.Now()}
		if broker.config.GatewayIDHeader != "" {
			if value := request.Header.Get(broker.config.GatewayIDHeader); requestIDPattern.MatchString(value) {
				record.GatewayID = value
			}
		}
		writer.Header().Set("X-Request-Id", requestID)
		controller := http.NewResponseController(writer)
		counting := &countingWriter{ResponseWriter: writer, controller: controller, idle: broker.streamIdle}
		// a keep-alive connection may carry the write deadline of its last call
		counting.renew()
		var body *countingReader
		if request.Body != nil && request.Body != http.NoBody {
			body = &countingReader{ReadCloser: request.Body, controller: controller, idle: broker.streamIdle}
			request.Body = body
		}
		request = request.WithContext(context.WithValue(request.Context(), auditKey{}, record))
		// the line is written when the handler ends, however it ends: a normal return, a client that broke off a
		// stream (the copy loop returns on the failed write), or a panic such as http.ErrAbortHandler (re-raised)
		defer func() {
			recovered := recover()
			record.Status = counting.status
			if request.Context().Err() != nil {
				record.CanceledByCli = true
			}
			if record.Status == 0 {
				record.Status = http.StatusOK
				if recovered != nil {
					record.Status = http.StatusInternalServerError
				}
				if record.CanceledByCli {
					record.Status = 499
				}
			}
			record.BytesOut = counting.bytes
			if body != nil {
				record.BytesIn = body.bytes.Load()
			}
			record.DurationMs = time.Since(record.started).Milliseconds()
			broker.audit.write(record)
			broker.metrics.observeCall(record.Role, record.Route, record.Status, record.Tenant, record.ErrorCode)
			if recovered != nil {
				panic(recovered)
			}
		}()
		next.ServeHTTP(counting, request)
	})
}

type ingressKey struct{}

// viaIngress marks the calls of the ingress listener (BROKER_INGRESS_LISTEN): only they may name the client by
// X-Forwarded-For / X-Forwarded-Proto once that listener is configured.
func viaIngress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		next.ServeHTTP(writer, request.WithContext(context.WithValue(request.Context(), ingressKey{}, true)))
	})
}

func peerAddress(request *http.Request) net.IP {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	return net.ParseIP(host)
}

// trustsForwardedHeaders tells whether the X-Forwarded-* headers of this call count. Without an ingress listener: when
// the peer lies in BROKER_TRUSTED_PROXIES (as in 0.7). With one: only on the ingress listener (the main listener never
// believes them, there the peer is the client), and there only from a peer in BROKER_TRUSTED_PROXIES if that is set
// (else from any peer: a NetworkPolicy admits only the ingress controller to that port).
func (broker *Broker) trustsForwardedHeaders(request *http.Request, peer net.IP) bool {
	if peer == nil {
		return false
	}
	if broker.config.IngressListen != "" {
		if onIngress, _ := request.Context().Value(ingressKey{}).(bool); !onIngress {
			return false
		}
		return len(broker.config.TrustedProxies) == 0 || broker.isTrustedProxy(peer)
	}
	return broker.isTrustedProxy(peer)
}

// clientAddress answers the caller's address: the peer, or, when the call's forwarded headers count
// (trustsForwardedHeaders), the first X-Forwarded-For entry from the right that is not a trusted proxy.
func (broker *Broker) clientAddress(request *http.Request) net.IP {
	peer := peerAddress(request)
	if !broker.trustsForwardedHeaders(request, peer) {
		return peer
	}
	forwarded := request.Header.Values("X-Forwarded-For")
	var hops []string
	for _, value := range forwarded {
		for _, hop := range strings.Split(value, ",") {
			hops = append(hops, strings.TrimSpace(hop))
		}
	}
	for index := len(hops) - 1; index >= 0; index-- {
		address := net.ParseIP(hops[index])
		if address == nil {
			return peer
		}
		if !broker.isTrustedProxy(address) {
			return address
		}
	}
	return peer
}

func (broker *Broker) isTrustedProxy(address net.IP) bool {
	for _, network := range broker.config.TrustedProxies {
		if network.Contains(address) {
			return true
		}
	}
	return false
}

// decodeJSONBody reads a JSON body of at most limit bytes and refuses unknown fields.
func decodeJSONBody(writer http.ResponseWriter, request *http.Request, limit int64, target any) *apiError {
	if request.ContentLength > limit {
		return newAPIError(413, "BODY_TOO_LARGE", "the body exceeds "+strconv.FormatInt(limit, 10)+" bytes").with("limitBytes", limit)
	}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		var maxBytesError *http.MaxBytesError
		if asMaxBytes(err, &maxBytesError) {
			return newAPIError(413, "BODY_TOO_LARGE", "the body exceeds "+strconv.FormatInt(limit, 10)+" bytes").with("limitBytes", limit)
		}
		if err == io.EOF {
			return newAPIError(400, "INVALID_BODY", "a JSON object is required")
		}
		return newAPIError(400, "INVALID_BODY", "the body is not valid JSON for this route: "+sanitizeDecodeError(err))
	}
	// exactly one value: the next read must be the end (Decoder.More is no end check)
	var trailing json.RawMessage
	switch err := decoder.Decode(&trailing); {
	case err == io.EOF:
		return nil
	case err != nil:
		var maxBytesError *http.MaxBytesError
		if asMaxBytes(err, &maxBytesError) {
			return newAPIError(413, "BODY_TOO_LARGE", "the body exceeds "+strconv.FormatInt(limit, 10)+" bytes").with("limitBytes", limit)
		}
	}
	return newAPIError(400, "INVALID_BODY", "the body holds more than one JSON value")
}

func asMaxBytes(err error, target **http.MaxBytesError) bool {
	for err != nil {
		if maxBytes, ok := err.(*http.MaxBytesError); ok {
			*target = maxBytes
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}

// sanitizeDecodeError keeps the decoder's reason (unknown field names, types) but never echoes values.
func sanitizeDecodeError(err error) string {
	message := err.Error()
	if strings.HasPrefix(message, "json: unknown field ") || strings.HasPrefix(message, "json: cannot unmarshal") {
		return strings.TrimPrefix(message, "json: ")
	}
	return "malformed JSON"
}
