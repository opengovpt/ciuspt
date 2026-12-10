// Package fake provides an in-memory eSPap FE-AP REST simulator for local testing (ciusptd fake).
package fake

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/opengovpt/ciuspt"
)

// Options configures the local FE-AP simulator.
type Options struct {
	Username  string
	Password  string
	BasicUser string // optional distinct Basic-Auth user (defaults to Username)
	BasicPass string // optional distinct Basic-Auth password (defaults to Password)
	TokenTTL  time.Duration
}

// Server simulates FE-AP JWT authentication, ProcessDocument, AsyncProcessesMonitor,
// and Basic-Auth status messages (ListQueuedMessageIds, GetMessageData, ChangeQueuedToProcessed).
type Server struct {
	mu          sync.Mutex
	username    string
	password    string
	basicUser   string
	basicPass   string
	tokenTTL    time.Duration
	token       string
	tokenExpiry time.Time
	results     map[string]string
	messages    map[string]*queuedMsg
}

type queuedMsg struct {
	ID       string
	Receiver string
	Sender   string
	Status   string
	XML      string
}

// New returns an HTTP handler simulating FE-AP. If username/password are empty, any non-empty pair works.
func New(username, password string) *Server {
	return NewWithOptions(Options{Username: username, Password: password})
}

// NewWithOptions creates a simulator with separate Basic-Auth credentials and optional JWT TTL.
func NewWithOptions(opts Options) *Server {
	bUser := opts.BasicUser
	if bUser == "" {
		bUser = opts.Username
	}
	bPass := opts.BasicPass
	if bPass == "" {
		bPass = opts.Password
	}
	return &Server{
		username:  opts.Username,
		password:  opts.Password,
		basicUser: bUser,
		basicPass: bPass,
		tokenTTL:  opts.TokenTTL,
		results:   map[string]string{},
		messages:  map[string]*queuedMsg{},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/Account/token", s.handleToken)
	mux.HandleFunc("POST /api/async/plain/ProcessDocument/country/PT/{type}/{dryRun}", s.handleProcess)
	mux.HandleFunc("GET /api/AsyncProcessesMonitor/processDocument/result/{id}", s.handleResult)
	mux.HandleFunc("GET /ListQueuedMessageIds", s.handleListMessages)
	mux.HandleFunc("GET /GetMessageData", s.handleGetMessage)
	mux.HandleFunc("POST /ChangeQueuedToProcessed", s.handleMarkProcessed)
	mux.HandleFunc("GET /ChangeQueuedToProcessed", s.handleMarkProcessed)
	// Also expose status messages under /messages/* to simulate a distinct svcadmin messages base URL.
	mux.HandleFunc("GET /messages/ListQueuedMessageIds", s.handleListMessages)
	mux.HandleFunc("GET /messages/GetMessageData", s.handleGetMessage)
	mux.HandleFunc("POST /messages/ChangeQueuedToProcessed", s.handleMarkProcessed)
	mux.HandleFunc("GET /messages/ChangeQueuedToProcessed", s.handleMarkProcessed)
	return mux
}

func (s *Server) checkUser(u, p string) bool {
	if strings.TrimSpace(u) == "" || p == "" {
		return false
	}
	if s.username != "" && u != s.username {
		return false
	}
	if s.password != "" && p != s.password {
		return false
	}
	return true
}

func (s *Server) checkBasicUser(u, p string) bool {
	if strings.TrimSpace(u) == "" || p == "" {
		return false
	}
	if s.basicUser != "" && u != s.basicUser {
		return false
	}
	if s.basicPass != "" && p != s.basicPass {
		return false
	}
	return true
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"Username"`
		Password string `json:"Password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if !s.checkUser(in.Username, in.Password) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"IsValid": false, "Errors": []string{"Invalid credentials"}})
		return
	}
	s.mu.Lock()
	s.token = "fake-feap-jwt-" + randomHex(12)
	if s.tokenTTL > 0 {
		s.tokenExpiry = time.Now().Add(s.tokenTTL)
	} else {
		s.tokenExpiry = time.Time{}
	}
	tok := s.token
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"CorrelationId": randomUUID(),
		"IsValid":       true,
		"Errors":        []string{},
		"Data":          tok,
	})
}

func (s *Server) checkBearer(r *http.Request) bool {
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" || got != s.token {
		return false
	}
	if !s.tokenExpiry.IsZero() && time.Now().After(s.tokenExpiry) {
		return false
	}
	return true
}

func (s *Server) handleProcess(w http.ResponseWriter, r *http.Request) {
	if !s.checkBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	docType := r.PathValue("type")
	dryRun := strings.EqualFold(r.PathValue("dryRun"), "true")
	if docType != string(ciuspt.KindInvoice) && docType != string(ciuspt.KindCreditNote) {
		http.Error(w, "invalid document type", http.StatusBadRequest)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, ciuspt.DefaultMaxBytes+1))
	if err != nil || len(raw) == 0 || int64(len(raw)) > ciuspt.DefaultMaxBytes {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	reqID := randomUUID()
	doc, err := ciuspt.Read(bytes.NewReader(raw))
	status := "FINISHED"
	respCode := "ACCEPTED"
	desc := "Validação CIUS-PT concluída com sucesso (simulador local)"
	docID := "UNKNOWN"
	supplierVAT := "PT599999993"
	if err != nil {
		status = "ERROR"
		respCode = "ERROR"
		desc = "XML inválido: " + err.Error()
	} else {
		docID = doc.ID
		if doc.Supplier.VATID != "" {
			supplierVAT = doc.Supplier.VATID
		}
		if probs := ciuspt.Check(doc); len(probs) > 0 {
			status = "ERROR"
			respCode = "ERROR"
			desc = probs.Error()
		}
	}

	s.mu.Lock()
	s.results[reqID] = status
	if !dryRun {
		msgID := "fake-" + randomHex(8) + "@feap.local"
		var escDoc, escDesc bytes.Buffer
		_ = xml.EscapeText(&escDoc, []byte(docID))
		_ = xml.EscapeText(&escDesc, []byte(desc))
		statusXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<DocumentStatus xmlns="urn:oasis:names:specification:ubl:schema:xsd:DocumentStatus-2" xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2" xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">
  <cac:DocumentResponse>
    <cac:Response>
      <cbc:ResponseCode>%s</cbc:ResponseCode>
      <cbc:Description>%s</cbc:Description>
    </cac:Response>
    <cac:DocumentReference>
      <cbc:ID>%s</cbc:ID>
    </cac:DocumentReference>
  </cac:DocumentResponse>
</DocumentStatus>`, respCode, escDesc.String(), escDoc.String())
		s.messages[msgID] = &queuedMsg{
			ID:       msgID,
			Receiver: supplierVAT,
			Sender:   "PPR_FEAP_PT",
			Status:   "QUEUE",
			XML:      statusXML,
		}
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, reqID)
}

func (s *Server) handleResult(w http.ResponseWriter, r *http.Request) {
	if !s.checkBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	st, ok := s.results[id]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{id: st})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || !s.checkBasicUser(u, p) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	receiver := strings.TrimSpace(r.URL.Query().Get("Receiver"))
	s.mu.Lock()
	var list []map[string]string
	for _, m := range s.messages {
		if m.Status == "QUEUE" && (receiver == "" || m.Receiver == receiver) {
			list = append(list, map[string]string{
				"MessageId": m.ID,
				"Receiver":  m.Receiver,
				"Sender":    m.Sender,
				"Status":    m.Status,
			})
		}
	}
	s.mu.Unlock()
	if list == nil {
		list = []map[string]string{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"CorrelationId": randomUUID(),
		"IsValid":       true,
		"ResultCode":    200,
		"Errors":        []string{},
		"Warnings":      []string{},
		"ResultData":    map[string]any{"MessageIds": list},
	})
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || !s.checkBasicUser(u, p) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	msgID := strings.TrimSpace(r.URL.Query().Get("MessageId"))
	s.mu.Lock()
	m, found := s.messages[msgID]
	s.mu.Unlock()
	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"CorrelationId": randomUUID(),
		"IsValid":       true,
		"ResultCode":    200,
		"Errors":        []string{},
		"ResultData": map[string]any{
			"Base64Data":  base64.StdEncoding.EncodeToString([]byte(m.XML)),
			"ContentType": "application/xml",
			"Filename":    m.ID + ".xml",
			"MessageId":   m.ID,
			"Receiver":    m.Receiver,
			"Sender":      m.Sender,
			"Status":      m.Status,
		},
	})
}

func (s *Server) handleMarkProcessed(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || !s.checkBasicUser(u, p) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var in struct {
		MessageID string `json:"MessageId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if m, ok := s.messages[in.MessageID]; ok {
		m.Status = "PROCESSED"
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"IsValid": true, "ResultCode": 200, "Errors": []string{}})
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
