package ciuspt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxFEAPResponseBytes = 8 << 20

// ClientConfig configures a Client talking to eSPap FE-AP REST endpoints.
type ClientConfig struct {
	Environment Environment
	BaseURL     string // optional override (e.g. local simulator); defaults to PreProdBaseURL or ProdBaseURL
	MessagesURL string // base URL for Basic-Auth status message endpoints (FE-AP Guide §8.4-8.6, e.g. svcadmin.feap.gov.pt)
	Username    string // JWT username for /api/Account/token
	Password    string // JWT password for /api/Account/token
	BasicUser   string // Basic Auth username for status message polling (FE-AP Guide §8.1, distinct from JWT)
	BasicPass   string // Basic Auth password for status message polling (FE-AP Guide §8.1, distinct from JWT)
	HTTPClient  *http.Client
}

// Client communicates with eSPap FE-AP's Document Server API (JWT auth) and status message queue (Basic auth).
type Client struct {
	env         Environment
	baseURL     string
	messagesURL string
	username    string
	password    string
	basicUser   string
	basicPass   string
	http        *http.Client

	mu        sync.Mutex
	jwtToken  string
	jwtExpiry time.Time
}

// NewClient creates a validated FE-AP Client. Plain HTTP is refused for non-loopback hosts.
func NewClient(cfg ClientConfig) (*Client, error) {
	env := cfg.Environment
	if env == "" {
		env = EnvPreProd
	}
	if env != EnvPreProd && env != EnvProd {
		return nil, fmt.Errorf("ciuspt: unknown environment %q (use preprod or prod)", env)
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		if env == EnvProd {
			base = ProdBaseURL
		} else {
			base = PreProdBaseURL
		}
	}
	if err := checkEndpointURL(base); err != nil {
		return nil, fmt.Errorf("ciuspt: base URL: %w", err)
	}
	msgBase := strings.TrimRight(strings.TrimSpace(cfg.MessagesURL), "/")
	if msgBase != "" {
		if err := checkEndpointURL(msgBase); err != nil {
			return nil, fmt.Errorf("ciuspt: messages URL: %w", err)
		}
	}
	if strings.TrimSpace(cfg.Username) == "" || cfg.Password == "" {
		return nil, errors.New("ciuspt: username and password are required")
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout: 45 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{
		env:         env,
		baseURL:     base,
		messagesURL: msgBase,
		username:    cfg.Username,
		password:    cfg.Password,
		basicUser:   strings.TrimSpace(cfg.BasicUser),
		basicPass:   cfg.BasicPass,
		http:        hc,
	}, nil
}

// Environment returns the client's configured target environment.
func (c *Client) Environment() Environment { return c.env }

// Authenticate obtains and caches a fresh JWT token via POST /api/Account/token (FE-AP Guide 8.1.1).
func (c *Client) Authenticate(ctx context.Context) error {
	_, err := c.fetchToken(ctx)
	return err
}

func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.jwtToken != "" && time.Now().Before(c.jwtExpiry) {
		tok := c.jwtToken
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()
	return c.fetchToken(ctx)
}

func (c *Client) invalidateToken() {
	c.mu.Lock()
	c.jwtToken = ""
	c.jwtExpiry = time.Time{}
	c.mu.Unlock()
}

func (c *Client) fetchToken(ctx context.Context) (string, error) {
	body, err := json.Marshal(struct {
		Username string `json:"Username"`
		Password string `json:"Password"`
	}{Username: c.username, Password: c.password})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/Account/token", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("ciuspt: FE-AP token request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("ciuspt: read FE-AP token response: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errors.New("ciuspt: FE-AP rejected credentials")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ciuspt: FE-AP token endpoint returned HTTP %d", resp.StatusCode)
	}
	var env struct {
		IsValid bool   `json:"IsValid"`
		Data    string `json:"Data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", errors.New("ciuspt: invalid JSON from FE-AP token endpoint")
	}
	if !env.IsValid || strings.TrimSpace(env.Data) == "" {
		return "", errors.New("ciuspt: FE-AP authentication failed (no JWT returned)")
	}
	exp := jwtExpiryOrDefault(env.Data, time.Now().Add(50*time.Minute))
	c.mu.Lock()
	c.jwtToken = env.Data
	c.jwtExpiry = exp
	c.mu.Unlock()
	return env.Data, nil
}

// SendResponse is returned synchronously by FE-AP ProcessDocument (Guide 8.2).
type SendResponse struct {
	RequestID   string      `json:"requestId"`
	Kind        Kind        `json:"kind"`
	DryRun      bool        `json:"dryRun"`
	Environment Environment `json:"environment"`
}

// SendDocument transmits a validated CIUS-PT UBL 2.1 XML document to FE-AP
// (POST /api/async/plain/ProcessDocument/country/PT/{type}/{dryRun}).
func (c *Client) SendDocument(ctx context.Context, kind Kind, xmlBytes []byte, dryRun bool) (SendResponse, error) {
	if kind != KindInvoice && kind != KindCreditNote {
		return SendResponse{}, fmt.Errorf("ciuspt: unsupported FE-AP document kind %q (use INVOICE or CREDIT_NOTE)", kind)
	}
	if len(xmlBytes) == 0 {
		return SendResponse{}, errors.New("ciuspt: XML payload is empty")
	}
	dryStr := "false"
	if dryRun {
		dryStr = "true"
	}
	endpoint := fmt.Sprintf("%s/api/async/plain/ProcessDocument/country/PT/%s/%s", c.baseURL, string(kind), dryStr)
	raw, err := c.doBearer(ctx, http.MethodPost, endpoint, "application/xml", xmlBytes)
	if err != nil {
		return SendResponse{}, err
	}
	trimmed := strings.TrimSpace(string(raw))
	var reqID string
	// Handle plain GUID text, JSON-quoted GUID string, or {"IsValid":true,"Data":"<guid>"} envelope.
	switch {
	case strings.HasPrefix(trimmed, "{"):
		var env struct {
			IsValid *bool    `json:"IsValid"`
			Data    string   `json:"Data"`
			Errors  []string `json:"Errors"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return SendResponse{}, errors.New("ciuspt: unexpected JSON response from FE-AP ProcessDocument")
		}
		if env.IsValid != nil && !*env.IsValid {
			return SendResponse{}, feapEnvelopeErr("ProcessDocument", env.Errors)
		}
		reqID = strings.TrimSpace(env.Data)
	case strings.HasPrefix(trimmed, `"`):
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return SendResponse{}, errors.New("ciuspt: unexpected quoted response from FE-AP ProcessDocument")
		}
		reqID = strings.TrimSpace(s)
	default:
		reqID = trimmed
	}
	if !isSafePathSegment(reqID) {
		return SendResponse{}, errors.New("ciuspt: FE-AP ProcessDocument did not return a valid RequestId")
	}
	return SendResponse{
		RequestID:   reqID,
		Kind:        kind,
		DryRun:      dryRun,
		Environment: c.env,
	}, nil
}

// ProcessResult holds the asynchronous FE-AP processing status for a RequestId (Guide 8.3).
type ProcessResult struct {
	RequestID string `json:"requestId"`
	Status    string `json:"status"` // RUNNING, FINISHED, ERROR
}

// GetProcessResult polls GET /api/AsyncProcessesMonitor/processDocument/result/{requestID}.
func (c *Client) GetProcessResult(ctx context.Context, requestID string) (ProcessResult, error) {
	requestID = strings.TrimSpace(requestID)
	if !isSafePathSegment(requestID) {
		return ProcessResult{}, fmt.Errorf("%w: invalid requestID", ErrInvalidInput)
	}
	endpoint := c.baseURL + "/api/AsyncProcessesMonitor/processDocument/result/" + url.PathEscape(requestID)
	raw, err := c.doBearer(ctx, http.MethodGet, endpoint, "", nil)
	if err != nil {
		return ProcessResult{}, err
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err == nil {
		for k, v := range m {
			if strings.EqualFold(k, requestID) || len(m) == 1 {
				return ProcessResult{RequestID: requestID, Status: strings.TrimSpace(v)}, nil
			}
		}
	}
	var env struct {
		Data any `json:"Data"`
	}
	if err := json.Unmarshal(raw, &env); err == nil {
		if s, ok := env.Data.(string); ok && s != "" {
			return ProcessResult{RequestID: requestID, Status: strings.TrimSpace(s)}, nil
		}
	}
	return ProcessResult{}, errors.New("ciuspt: unexpected response format from FE-AP processDocument/result")
}

// QueuedMessage describes an unread FE-AP status message (Guide 8.4).
type QueuedMessage struct {
	MessageID string `json:"messageId"`
	Receiver  string `json:"receiver"`
	Sender    string `json:"sender"`
	Status    string `json:"status"`
}

// MessageData holds the decoded status message retrieved via GetMessageData (Guide 8.5).
type MessageData struct {
	MessageID   string          `json:"messageId"`
	Receiver    string          `json:"receiver"`
	Sender      string          `json:"sender"`
	Filename    string          `json:"filename,omitempty"`
	ContentType string          `json:"contentType,omitempty"`
	Status      string          `json:"status,omitempty"`
	RawXML      string          `json:"rawXml,omitempty"`
	Parsed      *DocumentStatus `json:"parsed,omitempty"`
}

// DocumentStatus is parsed from ubl:DocumentStatus XML returned by FE-AP entities (Guide Section 3).
type DocumentStatus struct {
	DocumentID   string `json:"documentId,omitempty"`
	ResponseCode string `json:"responseCode,omitempty"`
	Description  string `json:"description,omitempty"`
}

func (c *Client) requireMessagesConfig() error {
	if c.messagesURL == "" {
		return fmt.Errorf("%w: status message endpoints require MessagesURL (FE-AP Guide §8.4-8.6 uses a separate svcadmin host, not the Document Server API URL)", ErrNotConfigured)
	}
	if c.basicUser == "" || c.basicPass == "" {
		return fmt.Errorf("%w: status message endpoints require dedicated BasicUser and BasicPass credentials (FE-AP Guide §8.1)", ErrNotConfigured)
	}
	return nil
}

func feapEnvelopeErr(op string, errs []string) error {
	if len(errs) > 0 && strings.TrimSpace(errs[0]) != "" {
		msg := strings.TrimSpace(errs[0])
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("ciuspt: FE-AP %s rejected request: %s", op, msg)
	}
	return fmt.Errorf("ciuspt: FE-AP %s returned IsValid=false", op)
}

// ListQueuedMessages calls GET /ListQueuedMessageIds (FE-AP Guide 8.4, Basic Auth).
func (c *Client) ListQueuedMessages(ctx context.Context, receiverVAT, startDate string) ([]QueuedMessage, error) {
	if err := c.requireMessagesConfig(); err != nil {
		return nil, err
	}
	receiverVAT = strings.TrimSpace(receiverVAT)
	if receiverVAT == "" {
		return nil, fmt.Errorf("%w: receiverVAT is required (e.g. PT599999993)", ErrInvalidInput)
	}
	q := url.Values{}
	q.Set("Receiver", receiverVAT)
	if strings.TrimSpace(startDate) != "" {
		if err := checkDate(strings.TrimSpace(startDate)); err != nil {
			return nil, fmt.Errorf("%w: startDate %v", ErrInvalidInput, err)
		}
		q.Set("StartDate", strings.TrimSpace(startDate))
	}
	raw, err := c.doBasic(ctx, http.MethodGet, c.messagesURL+"/ListQueuedMessageIds?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		IsValid    bool     `json:"IsValid"`
		Errors     []string `json:"Errors"`
		ResultData struct {
			MessageIds []struct {
				MessageID string `json:"MessageId"`
				Receiver  string `json:"Receiver"`
				Sender    string `json:"Sender"`
				Status    string `json:"Status"`
			} `json:"MessageIds"`
		} `json:"ResultData"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, errors.New("ciuspt: invalid JSON from ListQueuedMessageIds")
	}
	if !env.IsValid {
		return nil, feapEnvelopeErr("ListQueuedMessageIds", env.Errors)
	}
	out := make([]QueuedMessage, 0, len(env.ResultData.MessageIds))
	for _, m := range env.ResultData.MessageIds {
		out = append(out, QueuedMessage{
			MessageID: strings.TrimSpace(m.MessageID),
			Receiver:  strings.TrimSpace(m.Receiver),
			Sender:    strings.TrimSpace(m.Sender),
			Status:    strings.TrimSpace(m.Status),
		})
	}
	return out, nil
}

// GetMessageData retrieves one queued FE-AP status message via GET /GetMessageData (Guide 8.5, Basic Auth).
func (c *Client) GetMessageData(ctx context.Context, receiverVAT, sender, messageID string) (MessageData, error) {
	if err := c.requireMessagesConfig(); err != nil {
		return MessageData{}, err
	}
	if strings.TrimSpace(receiverVAT) == "" || strings.TrimSpace(sender) == "" || strings.TrimSpace(messageID) == "" {
		return MessageData{}, fmt.Errorf("%w: receiverVAT, sender, and messageID are required", ErrInvalidInput)
	}
	q := url.Values{}
	q.Set("Receiver", strings.TrimSpace(receiverVAT))
	q.Set("Sender", strings.TrimSpace(sender))
	q.Set("MessageId", strings.TrimSpace(messageID))
	raw, err := c.doBasic(ctx, http.MethodGet, c.messagesURL+"/GetMessageData?"+q.Encode(), nil)
	if err != nil {
		return MessageData{}, err
	}
	var env struct {
		IsValid    bool     `json:"IsValid"`
		Errors     []string `json:"Errors"`
		ResultData struct {
			Base64Data  string `json:"Base64Data"`
			ContentType string `json:"ContentType"`
			Filename    string `json:"Filename"`
			MessageID   string `json:"MessageId"`
			Receiver    string `json:"Receiver"`
			Sender      string `json:"Sender"`
			Status      string `json:"Status"`
		} `json:"ResultData"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return MessageData{}, errors.New("ciuspt: invalid JSON from GetMessageData")
	}
	if !env.IsValid {
		return MessageData{}, feapEnvelopeErr("GetMessageData", env.Errors)
	}
	md := MessageData{
		MessageID:   strings.TrimSpace(env.ResultData.MessageID),
		Receiver:    strings.TrimSpace(env.ResultData.Receiver),
		Sender:      strings.TrimSpace(env.ResultData.Sender),
		Filename:    env.ResultData.Filename,
		ContentType: env.ResultData.ContentType,
		Status:      env.ResultData.Status,
	}
	if b64 := strings.TrimSpace(env.ResultData.Base64Data); b64 != "" {
		if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
			md.RawXML = string(decoded)
			if ds, ok := ParseDocumentStatus(decoded); ok {
				md.Parsed = &ds
			}
		}
	}
	return md, nil
}

// MarkMessageProcessed acknowledges a FE-AP status message via /ChangeQueuedToProcessed (Guide 8.6, Basic Auth).
// Note: Guide §8.6's printed HTTP sample shows GET with a JSON body, while REST clients commonly send POST;
// this client sends POST with JSON body and inspects the IsValid envelope field.
func (c *Client) MarkMessageProcessed(ctx context.Context, sender, receiverVAT, messageID string) error {
	if err := c.requireMessagesConfig(); err != nil {
		return err
	}
	if strings.TrimSpace(sender) == "" || strings.TrimSpace(receiverVAT) == "" || strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("%w: sender, receiverVAT, and messageID are required", ErrInvalidInput)
	}
	payload, err := json.Marshal(struct {
		Sender    string `json:"Sender"`
		Receiver  string `json:"Receiver"`
		MessageID string `json:"MessageId"`
	}{
		Sender:    strings.TrimSpace(sender),
		Receiver:  strings.TrimSpace(receiverVAT),
		MessageID: strings.TrimSpace(messageID),
	})
	if err != nil {
		return err
	}
	raw, err := c.doBasic(ctx, http.MethodPost, c.messagesURL+"/ChangeQueuedToProcessed", payload)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		var env struct {
			IsValid *bool    `json:"IsValid"`
			Errors  []string `json:"Errors"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return errors.New("ciuspt: invalid JSON from ChangeQueuedToProcessed")
		}
		if env.IsValid != nil && !*env.IsValid {
			return feapEnvelopeErr("ChangeQueuedToProcessed", env.Errors)
		}
	}
	return nil
}

// ParseDocumentStatus extracts document-level ResponseCode, Description, and DocumentID from a
// FE-AP ubl:DocumentStatus XML message (ignoring nested LineResponse elements so line statuses
// never overwrite the document-level status).
func ParseDocumentStatus(raw []byte) (DocumentStatus, bool) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true
	dec.Entity = map[string]string{}
	var ds DocumentStatus
	var stack []string
	parentIs := func(grandparent, parent string) bool {
		n := len(stack)
		return n >= 2 && stack[n-2] == grandparent && stack[n-1] == parent
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			switch {
			case local == "ResponseCode" && parentIs("DocumentResponse", "Response") && ds.ResponseCode == "":
				var v string
				if dec.DecodeElement(&v, &t) == nil {
					ds.ResponseCode = strings.TrimSpace(v)
				}
				continue
			case local == "Description" && parentIs("DocumentResponse", "Response") && ds.Description == "":
				var v string
				if dec.DecodeElement(&v, &t) == nil {
					ds.Description = strings.TrimSpace(v)
				}
				continue
			case local == "ID" && parentIs("DocumentResponse", "DocumentReference") && ds.DocumentID == "":
				var v string
				if dec.DecodeElement(&v, &t) == nil {
					ds.DocumentID = strings.TrimSpace(v)
				}
				continue
			}
			stack = append(stack, local)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return ds, ds.ResponseCode != "" || ds.DocumentID != ""
}

func (c *Client) doBearer(ctx context.Context, method, endpoint, contentType string, body []byte) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.token(ctx)
		if err != nil {
			return nil, err
		}
		var r io.Reader
		if body != nil {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("ciuspt: FE-AP HTTP request failed: %w", err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxFEAPResponseBytes+1))
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, fmt.Errorf("ciuspt: read FE-AP response: %w", rerr)
		}
		if int64(len(raw)) > maxFEAPResponseBytes {
			return nil, ErrTooLarge
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			c.invalidateToken()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("ciuspt: FE-AP returned HTTP %d", resp.StatusCode)
		}
		return raw, nil
	}
	return nil, errors.New("ciuspt: FE-AP authentication failed after token refresh")
}

func (c *Client) doBasic(ctx context.Context, method, endpoint string, body []byte) ([]byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.basicUser, c.basicPass)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ciuspt: FE-AP message request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFEAPResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("ciuspt: read FE-AP message response: %w", err)
	}
	if int64(len(raw)) > maxFEAPResponseBytes {
		return nil, ErrTooLarge
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("ciuspt: FE-AP message service rejected credentials")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ciuspt: FE-AP message service returned HTTP %d", resp.StatusCode)
	}
	return raw, nil
}

func jwtExpiryOrDefault(tok string, fallback time.Time) time.Time {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return fallback
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fallback
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return fallback
	}
	exp := time.Unix(claims.Exp, 0).Add(-60 * time.Second)
	if exp.Before(time.Now().Add(5 * time.Second)) {
		return time.Now().Add(5 * time.Second)
	}
	return exp
}

func isSafePathSegment(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func checkEndpointURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Host == "" {
		return errors.New("missing host")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		h := u.Hostname()
		if strings.EqualFold(h, "localhost") {
			return nil
		}
		if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("plain HTTP is refused for non-loopback hosts")
	}
	return fmt.Errorf("unsupported scheme %q", u.Scheme)
}
