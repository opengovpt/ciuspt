package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/ciuspt"
)

func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

const instructions = `These tools validate, summarize, parse, and build Portugal's CIUS-PT 2.1.1 (UBL 2.1 / EN 16931) B2G electronic invoices and credit notes, and integrate with eSPap's FE-AP platform.

Offline tools (code tables, validate, summarize, parse, build_xml) work immediately with no FE-AP account. Read-only FE-AP tools (get_process_result, list_queued_messages, get_message_data) query FE-AP directly when connected.

Any transmission to FE-AP (ciuspt_prepare_send, even with dryRun=true, and ciuspt_prepare_mark_processed) produces a validated preview with its id, SHA-256, payload URL, and confirm URL. Nothing is transmitted to FE-AP until a human inspects the preview and confirms it with their own approver token on ciusptd's page or at confirmUrl: no MCP tool can confirm, and you must never ask for the approver token.`

const (
	maxBody            = 16 << 20
	mcpMaxBody         = 4 << 20
	mcpListenMaxBody   = 2 << 10
	approveMeta        = "approve"
	maxReentryFailures = 5
	reentryLockout     = time.Minute
)

func init() {
	huma.DefaultArrayNullable = false
	newError := huma.NewError
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		const maxErrDetails = 100
		if len(errs) > maxErrDetails {
			errs = errs[:maxErrDetails]
		}
		for i, e := range errs {
			var d *huma.ErrorDetail
			if errors.As(e, &d) {
				d.Value = nil
				if d.Message == "unexpected property" {
					d.Location = "body"
				} else if isJSONDecodeError(d.Message) {
					d.Message = "invalid JSON value"
				}
			} else if e != nil && isJSONDecodeError(e.Error()) {
				errs[i] = &huma.ErrorDetail{Location: "body", Message: "invalid JSON value"}
			}
		}
		if (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) && isJSONDecodeError(msg) {
			msg = "invalid JSON body"
		}
		return newError(status, msg, errs...)
	}
}

func isJSONDecodeError(s string) bool {
	return strings.HasPrefix(s, "json:") ||
		strings.Contains(s, "cannot unmarshal") ||
		strings.Contains(s, "invalid character") ||
		strings.Contains(s, "invalid escape") ||
		strings.Contains(s, "unexpected end of JSON") ||
		strings.Contains(s, "unexpected EOF")
}

type service struct {
	mu                 sync.RWMutex
	client             *ciuspt.Client
	user               string
	userHash           [32]byte
	passHash           [32]byte
	failedReentries    int
	reentryStreak      int
	reentryLockedUntil time.Time
	approver           string
	appMode            bool
	env                ciuspt.Environment
	reader             string
	submissions        *submissionStore
	mux                *http.ServeMux
	unlogged           func(*http.Request) bool
	api                huma.API
	mcp                *mcp.Server
	log                *slog.Logger
}

func newService(client *ciuspt.Client, env ciuspt.Environment, reader, approver string, log *slog.Logger) (*service, http.Handler) {
	return newServiceWithOpts(client, env, reader, approver, false, log)
}

func newServiceWithOpts(client *ciuspt.Client, env ciuspt.Environment, reader, approver string, appMode bool, log *slog.Logger) (*service, http.Handler) {
	mux := http.NewServeMux()
	cfg := huma.DefaultConfig("ciusptd", version())
	if appMode {
		cfg.DocsPath = ""
	}
	cfg.Info.Description = "HTTP API (OpenAPI) and MCP server for Portugal's CIUS-PT 2.1.1 UBL 2.1 electronic invoices and eSPap FE-AP. Offline validation/building and FE-AP status reads answer directly; transmitting to FE-AP requires human confirmation with the separate approver token."
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearer": {Type: "http", Scheme: "bearer"},
	}
	cfg.Security = []map[string][]string{{"bearer": {}}}
	api := humago.New(mux, cfg)

	s := &service{
		client:      client,
		env:         env,
		reader:      reader,
		approver:    approver,
		appMode:     appMode,
		submissions: newSubmissionStore(),
		mux:         mux,
		api:         api,
		mcp: mcp.NewServer(&mcp.Implementation{Name: "ciusptd", Version: version()},
			&mcp.ServerOptions{Instructions: instructions}),
		log: log,
	}

	s.api.UseMiddleware(s.authMiddleware)
	s.registerRoutes()
	s.registerSubmissions()

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp }, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          mcpMaxBody,
	})
	mux.Handle("/mcp", s.requireReader(scrubMCPErrors(mcpHandler)))

	return s, s.logging(s.limitBuildJSON(mux))
}

// checkJSONContainerCap rejects pathological JSON object/array floods (e.g. millions of empty
// "{}" elements) in O(n) zero-allocation scan before Huma decodes into map[string]any.
func checkJSONContainerCap(raw []byte, maxContainers int) bool {
	inStr := false
	esc := false
	n := 0
	for _, c := range raw {
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
		} else if c == '{' || c == '[' {
			n++
			if n > maxContainers {
				return false
			}
		}
	}
	return true
}

func (s *service) limitBuildJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/ciuspt/build-xml" && r.Body != nil {
			tok := bearerToken(r.Header.Get("Authorization"))
			if !tokenMatch(tok, s.reader) && !tokenMatch(tok, s.person()) {
				next.ServeHTTP(w, r)
				return
			}
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				http.Error(w, "invalid request body", http.StatusBadRequest)
				return
			}
			if int64(len(raw)) > maxBody {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if !checkJSONContainerCap(raw, 10000) {
				http.Error(w, "JSON document exceeds maximum object/array element cap", http.StatusUnprocessableEntity)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *service) person() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.approver
}

func (s *service) hasSession() (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.user, s.client != nil
}

func (s *service) activeClient() (*ciuspt.Client, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		if s.appMode {
			return nil, huma.Error409Conflict("ciusptd is not connected to FE-AP yet: a person sets FE-AP credentials on ciusptd's page")
		}
		return nil, huma.Error409Conflict("ciusptd is running in offline mode with no FE-AP credentials configured")
	}
	return s.client, nil
}

func (s *service) verifyReentry(user, password string) (token string, status int, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return "", http.StatusConflict, "ciusptd is not connected to FE-AP; connect with credentials first"
	}
	return s.verifyReentryLocked(user, password)
}

func (s *service) verifyReentryLocked(user, password string) (token string, status int, detail string) {
	now := time.Now()
	uh := sha256.Sum256([]byte(user))
	ph := sha256.Sum256([]byte(password))
	uOK := subtle.ConstantTimeCompare(uh[:], s.userHash[:])
	pOK := subtle.ConstantTimeCompare(ph[:], s.passHash[:])
	if (uOK & pOK) == 1 {
		// Always allow valid credentials (after the caller's serialized penalty if in cooldown)
		// so an unauthenticated local process cannot permanently lock the user out.
		s.failedReentries = 0
		s.reentryStreak = 0
		s.reentryLockedUntil = time.Time{}
		return s.approver, http.StatusOK, ""
	}
	s.reentryStreak++
	if now.Before(s.reentryLockedUntil) {
		return "", http.StatusTooManyRequests, "too many failed re-entry attempts; wait before trying again"
	}
	s.failedReentries++
	if s.failedReentries >= maxReentryFailures {
		s.reentryLockedUntil = now.Add(reentryLockout)
		s.failedReentries = 0
		return "", http.StatusTooManyRequests, "too many failed re-entry attempts; wait before trying again"
	}
	return "", http.StatusForbidden, "invalid FE-AP credentials for the active session"
}

func (s *service) inReentryCooldown() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return time.Now().Before(s.reentryLockedUntil)
}

func (s *service) reentryPenalty(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	s.mu.RLock()
	streak := s.reentryStreak
	inCooldown := time.Now().Before(s.reentryLockedUntil)
	s.mu.RUnlock()
	if !inCooldown && streak <= 1 {
		return base
	}
	shift := streak - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 5 {
		shift = 5
	}
	d := base << shift
	if inCooldown && d < base*4 {
		d = base * 4
	}
	return d
}

func (s *service) activateSession(c *ciuspt.Client, user, password string) (token string, status int, detail string) {
	if c == nil {
		return "", http.StatusConflict, "ciusptd requires a verified FE-AP client to connect"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		return s.verifyReentryLocked(user, password)
	}
	s.client = c
	s.user = user
	s.userHash = sha256.Sum256([]byte(user))
	s.passHash = sha256.Sum256([]byte(password))
	s.failedReentries = 0
	s.reentryStreak = 0
	s.reentryLockedUntil = time.Time{}
	s.approver = secret()
	return s.approver, http.StatusOK, ""
}

func (s *service) disconnectApp() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.submissions.sending() {
		return huma.Error409Conflict("a submission is actively sending to FE-AP: wait for it to finish before disconnecting")
	}
	s.client = nil
	s.user = ""
	s.userHash = [32]byte{}
	s.passHash = [32]byte{}
	s.failedReentries = 0
	s.reentryStreak = 0
	s.reentryLockedUntil = time.Time{}
	s.approver = secret()
	s.submissions.clearAllNonSending()
	return nil
}

// beginQuit atomically checks that no FE-AP transmission is in flight and detaches the active
// client under s.mu.Lock so no concurrent confirm can start after quit is accepted.
func (s *service) beginQuit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.submissions.sending() {
		return huma.Error409Conflict("a submission is currently being transmitted to FE-AP; wait for it to finish before quitting")
	}
	s.client = nil
	s.approver = secret()
	return nil
}

func (s *service) addPrepared(op string, dryRun bool, contentType string, payload []byte, summary *ciuspt.Summary, send sendFunc) (Submission, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.appMode && s.client == nil {
		return Submission{}, huma.Error409Conflict("ciusptd is not connected to FE-AP yet: a person sets FE-AP credentials on ciusptd's page")
	}
	env := "offline"
	if s.client != nil {
		if s.env == "" {
			env = string(ciuspt.EnvPreProd)
		} else {
			env = string(s.env)
		}
	}
	return s.submissions.add(op, env, dryRun, contentType, payload, summary, send)
}

func (s *service) beginConfirm(id string) (*ciuspt.Client, *submissionEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil {
		if s.appMode {
			return nil, nil, huma.Error409Conflict("ciusptd is not connected to FE-AP yet: a person sets FE-AP credentials on ciusptd's page")
		}
		return nil, nil, huma.Error409Conflict("ciusptd is running in offline mode with no FE-AP credentials configured")
	}
	e, err := s.submissions.take(id)
	if err != nil {
		return nil, nil, err
	}
	return s.client, e, nil
}

func (s *service) authMiddleware(ctx huma.Context, next func(huma.Context)) {
	op := ctx.Operation()
	if op == nil {
		next(ctx)
		return
	}
	got := bearerToken(ctx.Header("Authorization"))
	if op.Metadata != nil && op.Metadata[approveMeta] == true {
		if !tokenMatch(got, s.person()) {
			ctx.SetHeader("WWW-Authenticate", `Bearer realm="ciusptd-approver"`)
			huma.WriteErr(s.api, ctx, http.StatusUnauthorized, "valid approver bearer token required")
			return
		}
		next(ctx)
		return
	}
	if !tokenMatch(got, s.reader) && !tokenMatch(got, s.person()) {
		ctx.SetHeader("WWW-Authenticate", `Bearer realm="ciusptd"`)
		huma.WriteErr(s.api, ctx, http.StatusUnauthorized, "valid bearer token required")
		return
	}
	next(ctx)
}

func (s *service) requireReader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := bearerToken(r.Header.Get("Authorization"))
		if !tokenMatch(got, s.reader) && !tokenMatch(got, s.person()) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ciusptd"`)
			http.Error(w, "valid bearer token required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *service) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		if s.unlogged != nil && s.unlogged(r) && rw.status < 400 {
			return
		}
		s.log.Info("http", "method", r.Method, "path", r.URL.Path, "status", rw.status, "dur", time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func bearerToken(hdr string) string {
	const prefix = "bearer "
	if len(hdr) < len(prefix) || !strings.EqualFold(hdr[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(hdr[len(prefix):])
}

func tokenMatch(got, want string) bool {
	if want == "" {
		return false
	}
	gh := sha256.Sum256([]byte(got))
	wh := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gh[:], wh[:]) == 1
}

func add[I, O any](s *service, op huma.Operation, exposeMCP, readOnly, openWorld bool, run func(context.Context, *I) (*O, error)) {
	op.MaxBodyBytes = maxBody
	huma.Register(s.api, op, func(ctx context.Context, in *I) (*O, error) {
		out, err := run(ctx, in)
		return out, s.httpError(err)
	})
	if !exposeMCP {
		return
	}

	t := reflect.TypeFor[I]()
	body, hasBody := t.FieldByName("Body")
	if hasBody {
		t = body.Type
	}
	reg := s.api.OpenAPI().Components.Schemas
	inHint, outHint := op.OperationID+"Request", op.OperationID+"Response"
	rules := reg.Schema(t, false, inHint)
	result, _ := reflect.TypeFor[O]().FieldByName("Body")

	destructive := false
	inSchema := inlineSchema(reg, t, inHint)
	stripReadOnlyProps(inSchema)
	s.mcp.AddTool(&mcp.Tool{
		Name:         "ciuspt_" + strings.ReplaceAll(op.OperationID, "-", "_"),
		Title:        op.Summary,
		Description:  op.Description,
		InputSchema:  inSchema,
		OutputSchema: inlineSchema(reg, result.Type, outHint),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			IdempotentHint:  readOnly,
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in := new(I)
		target := any(in)
		if hasBody {
			target = reflect.ValueOf(in).Elem().FieldByName("Body").Addr().Interface()
		}
		args := req.Params.Arguments
		if len(args) > maxBody {
			return toolError(huma.Error413RequestEntityTooLarge("request body exceeds maximum allowed size")), nil
		}
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		if !checkJSONContainerCap(args, 10000) {
			return toolError(huma.Error422UnprocessableEntity("JSON arguments exceed maximum object/array element cap")), nil
		}
		var raw any
		if err := json.Unmarshal(args, &raw); err != nil {
			return toolError(huma.Error400BadRequest("the arguments are not valid JSON")), nil
		}
		res := &huma.ValidateResult{}
		huma.Validate(reg, rules, huma.NewPathBuffer(make([]byte, 0, 128), 0), huma.ModeWriteToServer, raw, res)
		if len(res.Errors) > 0 {
			se := huma.Error422UnprocessableEntity("validation failed", res.Errors...)
			var m *huma.ErrorModel
			if errors.As(se, &m) {
				for _, d := range m.Errors {
					if d != nil && d.Message == "unexpected property" {
						d.Location = ""
					}
				}
			}
			return toolError(se), nil
		}
		if err := json.Unmarshal(args, target); err != nil {
			return toolError(huma.Error400BadRequest("the arguments do not fit the tool's input")), nil
		}
		out, err := run(ctx, in)
		if err != nil {
			return toolError(s.httpError(err)), nil
		}
		b := reflect.ValueOf(out).Elem().FieldByName("Body").Interface()
		j, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(j)}},
			StructuredContent: json.RawMessage(j),
		}, nil
	})
}

func toolError(err error) *mcp.CallToolResult {
	text := err.Error()
	var m *huma.ErrorModel
	if errors.As(err, &m) {
		if b, e := json.Marshal(m); e == nil {
			text = string(b)
		}
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func (s *service) httpError(err error) error {
	if err == nil {
		return nil
	}
	var se huma.StatusError
	if errors.As(err, &se) {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return huma.Error400BadRequest("request canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return huma.Error408RequestTimeout("request timed out")
	}
	if errors.Is(err, ciuspt.ErrTooLarge) {
		return huma.Error413RequestEntityTooLarge("CIUS-PT document exceeds maximum allowed size")
	}
	var probs ciuspt.Problems
	if errors.As(err, &probs) {
		details := make([]error, len(probs))
		for i, p := range probs {
			details[i] = &huma.ErrorDetail{Location: p.Field, Message: p.Error()}
		}
		return huma.Error422UnprocessableEntity("CIUS-PT 2.1.1 validation failed", details...)
	}
	if errors.Is(err, ciuspt.ErrInvalidInput) {
		return huma.Error422UnprocessableEntity(err.Error())
	}
	if errors.Is(err, ciuspt.ErrNotConfigured) {
		return huma.Error412PreconditionFailed(err.Error())
	}
	if errors.Is(err, ciuspt.ErrMalformedXML) {
		if strings.Contains(err.Error(), "unsupported XML character encoding") {
			return huma.Error400BadRequest("unsupported XML character encoding")
		}
		return huma.Error400BadRequest("invalid CIUS-PT UBL 2.1 XML: malformed syntax or structure")
	}
	return huma.Error502BadGateway("FE-AP request failed")
}

// scrubMCPErrors enforces mcpMaxBody (or mcpListenMaxBody + method verification on subscriptions/listen)
// and scrubs MCP SDK error messages without delaying SSE streams or breaking -32022 negotiation.
func scrubMCPErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		isListenHeader := r.Header.Get("Mcp-Method") == "subscriptions/listen"
		limit := int64(mcpMaxBody)
		if isListenHeader {
			limit = mcpListenMaxBody
		}
		if r.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
			if err != nil {
				http.Error(w, "invalid request body", http.StatusBadRequest)
				return
			}
			if int64(len(raw)) > limit {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if !json.Valid(raw) {
				http.Error(w, "invalid JSON-RPC request", http.StatusBadRequest)
				return
			}
			if isListenHeader {
				if !isExactListenRequest(raw) {
					http.Error(w, "invalid JSON-RPC request", http.StatusBadRequest)
					return
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		sw := &mcpScrubWriter{dst: w, header: make(http.Header), status: http.StatusOK}
		next.ServeHTTP(sw, r)
		sw.finish()
	})
}

func isExactListenRequest(raw []byte) bool {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	methodCount := 0
	for k := range obj {
		if strings.EqualFold(k, "method") {
			if k != "method" {
				return false
			}
			methodCount++
		}
	}
	if methodCount != 1 {
		return false
	}
	var m string
	if err := json.Unmarshal(obj["method"], &m); err != nil {
		return false
	}
	return m == "subscriptions/listen"
}

type mcpScrubWriter struct {
	dst          http.ResponseWriter
	header       http.Header
	status       int
	wroteHeader  bool
	streamingSSE bool
	lineBuf      bytes.Buffer
	buf          bytes.Buffer
}

func (sw *mcpScrubWriter) Header() http.Header {
	if sw.streamingSSE {
		return sw.dst.Header()
	}
	return sw.header
}

func (sw *mcpScrubWriter) copyHeadersToDst() {
	for k, vv := range sw.header {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		sw.dst.Header()[k] = append([]string(nil), vv...)
	}
}

func (sw *mcpScrubWriter) WriteHeader(code int) {
	if sw.wroteHeader {
		return
	}
	sw.wroteHeader = true
	sw.status = code
	ct := strings.ToLower(sw.header.Get("Content-Type"))
	if code < 400 && strings.Contains(ct, "text/event-stream") {
		sw.streamingSSE = true
		sw.copyHeadersToDst()
		sw.dst.WriteHeader(code)
	}
}

func (sw *mcpScrubWriter) Write(p []byte) (int, error) {
	if !sw.wroteHeader {
		sw.WriteHeader(http.StatusOK)
	}
	if !sw.streamingSSE {
		return sw.buf.Write(p)
	}
	_, _ = sw.lineBuf.Write(p)
	for {
		idx := bytes.IndexByte(sw.lineBuf.Bytes(), '\n')
		if idx < 0 {
			break
		}
		line := append([]byte(nil), sw.lineBuf.Next(idx+1)...)
		if _, err := sw.dst.Write(scrubSSELine(line)); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (sw *mcpScrubWriter) Flush() {
	if sw.streamingSSE {
		if f, ok := sw.dst.(http.Flusher); ok {
			f.Flush()
		}
	}
}

func (sw *mcpScrubWriter) finish() {
	if sw.streamingSSE {
		if sw.lineBuf.Len() > 0 {
			_, _ = sw.dst.Write(scrubSSELine(sw.lineBuf.Bytes()))
			sw.lineBuf.Reset()
		}
		if f, ok := sw.dst.(http.Flusher); ok {
			f.Flush()
		}
		return
	}
	sw.copyHeadersToDst()
	body := sw.buf.Bytes()
	ct := strings.ToLower(sw.header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") {
		if sw.status >= 400 {
			if scrubbed, ok := scrubJSONRPCBytes(body); ok {
				sw.dst.WriteHeader(sw.status)
				_, _ = sw.dst.Write(scrubbed)
				return
			}
			sw.dst.Header().Set("Content-Type", "text/plain; charset=utf-8")
			sw.dst.Header().Set("X-Content-Type-Options", "nosniff")
			sw.dst.WriteHeader(sw.status)
			_, _ = io.WriteString(sw.dst, safeMCPHTTPStatus(sw.status)+"\n")
			return
		}
		if bytes.Contains(body, []byte(`"error"`)) {
			if scrubbed, ok := scrubJSONRPCBytes(body); ok {
				body = scrubbed
			}
		}
		sw.dst.WriteHeader(sw.status)
		_, _ = sw.dst.Write(body)
		return
	}
	if sw.status >= 400 {
		sw.dst.Header().Set("Content-Type", "text/plain; charset=utf-8")
		sw.dst.Header().Set("X-Content-Type-Options", "nosniff")
		sw.dst.WriteHeader(sw.status)
		_, _ = io.WriteString(sw.dst, safeMCPHTTPStatus(sw.status)+"\n")
		return
	}
	sw.dst.WriteHeader(sw.status)
	_, _ = sw.dst.Write(body)
}

func safeMCPHTTPStatus(code int) string {
	switch code {
	case http.StatusBadRequest:
		return "invalid JSON-RPC request"
	case http.StatusMethodNotAllowed:
		return "method not allowed"
	case http.StatusRequestEntityTooLarge:
		return "request body too large"
	case http.StatusUnsupportedMediaType:
		return "unsupported media type"
	case http.StatusNotAcceptable:
		return "not acceptable"
	default:
		if s := http.StatusText(code); s != "" {
			return strings.ToLower(s)
		}
		return "request error"
	}
}

func safeJSONRPCMessage(code int64) string {
	switch code {
	case -32700:
		return "parse error"
	case -32600:
		return "invalid request"
	case -32601:
		return "method not found"
	case -32602:
		return "invalid params"
	case -32603:
		return "internal error"
	case -32022:
		return "unsupported protocol version"
	default:
		return "JSON-RPC error"
	}
}

func scrubJSONRPCBytes(raw []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return raw, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return raw, false
	}
	if !scrubJSONRPCValue(v) {
		return raw, false
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw, false
	}
	return out, true
}

func scrubJSONRPCValue(v any) bool {
	changed := false
	switch x := v.(type) {
	case map[string]any:
		if errObj, ok := x["error"].(map[string]any); ok {
			var code int64
			if num, ok := errObj["code"].(json.Number); ok {
				code, _ = num.Int64()
			}
			errObj["message"] = safeJSONRPCMessage(code)
			if code == -32022 {
				if data, ok := errObj["data"].(map[string]any); ok {
					if sup, ok := data["supported"]; ok {
						errObj["data"] = map[string]any{"supported": sup}
					} else {
						delete(errObj, "data")
					}
				} else {
					delete(errObj, "data")
				}
			} else {
				delete(errObj, "data")
			}
			changed = true
		}
	case []any:
		for _, item := range x {
			if scrubJSONRPCValue(item) {
				changed = true
			}
		}
	}
	return changed
}

func scrubSSELine(line []byte) []byte {
	hasLF := bytes.HasSuffix(line, []byte("\n"))
	body := bytes.TrimSuffix(line, []byte("\n"))
	hasCR := bytes.HasSuffix(body, []byte("\r"))
	body = bytes.TrimSuffix(body, []byte("\r"))
	if !bytes.HasPrefix(body, []byte("data:")) {
		return line
	}
	payload := bytes.TrimSpace(body[len("data:"):])
	if !bytes.Contains(payload, []byte(`"error"`)) {
		return line
	}
	scrubbed, ok := scrubJSONRPCBytes(payload)
	if !ok {
		return line
	}
	out := make([]byte, 0, len(scrubbed)+8)
	out = append(out, "data: "...)
	out = append(out, scrubbed...)
	if hasCR {
		out = append(out, '\r')
	}
	if hasLF {
		out = append(out, '\n')
	}
	return out
}

func stripReadOnlyProps(schema map[string]any) {
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	delete(props, "$schema")
}

func inlineSchema(reg huma.Registry, t reflect.Type, hint string) map[string]any {
	var m map[string]any
	b, _ := json.Marshal(reg.Schema(t, false, hint))
	_ = json.Unmarshal(b, &m)
	defs := reg.Map()
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				if d, ok := defs[strings.TrimPrefix(ref, "#/components/schemas/")]; ok {
					var dm map[string]any
					b, _ := json.Marshal(d)
					_ = json.Unmarshal(b, &dm)
					return walk(dm)
				}
			}
			for k, e := range x {
				x[k] = walk(e)
			}
			return x
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
			return x
		}
		return v
	}
	walk(m)
	return m
}
