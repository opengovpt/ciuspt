package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/ciuspt"
)

const (
	submitTimeout         = 60 * time.Second
	maxStoredSubs         = 100
	maxCompletedSubs      = 200
	maxStoredPayloadBytes = 64 << 20 // 64 MiB total across all pending previews
)

// Submission is a validated mutating FE-AP request waiting in memory for human confirmation.
type Submission struct {
	Seq          uint64               `json:"seq"`
	ID           string               `json:"id"`
	Operation    string               `json:"operation"`
	Environment  string               `json:"environment"`
	DryRun       bool                 `json:"dryRun"`
	SHA256       string               `json:"sha256"`
	Status       string               `json:"status" enum:"pending,sending,sent,failed"`
	Expires      time.Time            `json:"expires"`
	PayloadURL   string               `json:"payloadUrl,omitempty"`
	ConfirmURL   string               `json:"confirmUrl"`
	Summary      *ciuspt.Summary      `json:"summary,omitempty"`
	SendResult   *ciuspt.SendResponse `json:"sendResult,omitempty"`
	Acknowledged bool                 `json:"acknowledged,omitempty"`
	Error        string               `json:"error,omitempty"`
}

type sendOutcome struct {
	sendResult   *ciuspt.SendResponse
	acknowledged bool
}

type sendFunc func(ctx context.Context, c *ciuspt.Client, payload []byte) (sendOutcome, error)

type submissionEntry struct {
	Submission
	contentType string
	payload     []byte
	send        sendFunc
}

type submissionStore struct {
	mu  sync.Mutex
	seq uint64
	m   map[string]*submissionEntry
	ttl time.Duration
}

func newSubmissionStore() *submissionStore {
	return &submissionStore{m: map[string]*submissionEntry{}, ttl: 24 * time.Hour}
}

func (st *submissionStore) sweepLocked() {
	now := time.Now()
	for id, e := range st.m {
		if now.After(e.Expires) && e.Status != "sending" {
			delete(st.m, id)
		}
	}
}

func (st *submissionStore) evictCompletedLocked() {
	var completed []*submissionEntry
	for _, e := range st.m {
		if e.Status == "sent" || e.Status == "failed" {
			completed = append(completed, e)
		}
	}
	if len(completed) <= maxCompletedSubs {
		return
	}
	slices.SortFunc(completed, func(a, b *submissionEntry) int {
		if a.Seq < b.Seq {
			return -1
		}
		if a.Seq > b.Seq {
			return 1
		}
		return 0
	})
	for _, e := range completed[:len(completed)-maxCompletedSubs] {
		delete(st.m, e.ID)
	}
}

func (st *submissionStore) add(op, env string, dryRun bool, contentType string, payload []byte, summary *ciuspt.Summary, send sendFunc) (Submission, error) {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	sum := sha256.Sum256(payload)

	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	activeCount := 0
	var totalBytes int64
	for _, existing := range st.m {
		if existing.Status == "pending" || existing.Status == "sending" {
			activeCount++
		}
		totalBytes += int64(len(existing.payload))
	}
	if activeCount >= maxStoredSubs {
		return Submission{}, huma.Error429TooManyRequests("too many pending submissions in memory; confirm or cancel existing previews first")
	}
	if totalBytes+int64(len(payload)) > maxStoredPayloadBytes {
		return Submission{}, huma.Error429TooManyRequests("pending submission memory limit (64 MiB) reached; confirm or cancel existing previews first")
	}
	st.seq++
	e := &submissionEntry{
		Submission: Submission{
			Seq:         st.seq,
			ID:          id,
			Operation:   op,
			Environment: env,
			DryRun:      dryRun,
			SHA256:      hex.EncodeToString(sum[:]),
			Status:      "pending",
			Expires:     time.Now().Add(st.ttl).UTC().Truncate(time.Second),
			PayloadURL:  "/v1/submissions/" + id + "/payload",
			ConfirmURL:  "/v1/submissions/" + id + "/confirm",
			Summary:     summary,
		},
		contentType: contentType,
		payload:     append([]byte(nil), payload...),
		send:        send,
	}
	st.m[id] = e
	st.evictCompletedLocked()
	return e.Submission, nil
}

func (st *submissionStore) get(id string) (*submissionEntry, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	e, ok := st.m[id]
	if !ok {
		return nil, huma.Error404NotFound("no such submission preview")
	}
	cp := *e
	if e.payload != nil {
		cp.payload = append([]byte(nil), e.payload...)
	}
	return &cp, nil
}

func (st *submissionStore) list() []Submission {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	out := make([]Submission, 0, len(st.m))
	for _, e := range st.m {
		out = append(out, e.Submission)
	}
	// Sort strictly by immutable creation sequence so cards never jump when confirmed or finished.
	slices.SortFunc(out, func(a, b Submission) int {
		if a.Seq < b.Seq {
			return -1
		}
		if a.Seq > b.Seq {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (st *submissionStore) remove(id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	e, ok := st.m[id]
	if !ok {
		return huma.Error404NotFound("no such submission preview")
	}
	if e.Status == "sending" {
		return huma.Error409Conflict("cannot cancel a submission while it is actively sending to FE-AP")
	}
	delete(st.m, id)
	return nil
}

func (st *submissionStore) sending() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, e := range st.m {
		if e.Status == "sending" {
			return true
		}
	}
	return false
}

func (st *submissionStore) clearCompleted() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	n := 0
	for id, e := range st.m {
		if e.Status == "sent" || e.Status == "failed" {
			delete(st.m, id)
			n++
		}
	}
	return n
}

func (st *submissionStore) clearPending() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	n := 0
	for id, e := range st.m {
		if e.Status == "pending" {
			delete(st.m, id)
			n++
		}
	}
	return n
}

func (st *submissionStore) clearAllNonSending() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	n := 0
	for id, e := range st.m {
		if e.Status != "sending" {
			delete(st.m, id)
			n++
		}
	}
	return n
}

func (st *submissionStore) take(id string) (*submissionEntry, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	e, ok := st.m[id]
	if !ok {
		return nil, huma.Error404NotFound("no such submission preview")
	}
	if e.Status != "pending" {
		return nil, huma.Error409Conflict("this submission is " + e.Status + "; a submission can only be confirmed once")
	}
	e.Status = "sending"
	cp := *e
	if e.payload != nil {
		cp.payload = append([]byte(nil), e.payload...)
	}
	return &cp, nil
}

func (st *submissionStore) finish(id string, out sendOutcome, err error) Submission {
	st.mu.Lock()
	defer st.mu.Unlock()
	e, ok := st.m[id]
	if !ok {
		return Submission{ID: id, Status: "failed", Error: "submission expired while sending"}
	}
	e.payload = nil
	e.PayloadURL = ""
	e.Expires = time.Now().Add(st.ttl).UTC().Truncate(time.Second)
	if err != nil {
		e.Status = "failed"
		e.Error = err.Error()
	} else {
		e.Status = "sent"
		e.SendResult = out.sendResult
		e.Acknowledged = out.acknowledged
	}
	st.evictCompletedLocked()
	return e.Submission
}

func (s *service) registerSubmissions() {
	subTags := []string{"Submissions"}

	type prepareSendIn struct {
		Body struct {
			XML    string `json:"xml" doc:"Validated CIUS-PT 2.1.1 UBL 2.1 Invoice or CreditNote XML."`
			DryRun bool   `json:"dryRun,omitempty" doc:"If true, runs FE-AP simulation mode without persisting the invoice."`
			Strict bool   `json:"strict,omitempty" doc:"Also enforce FE-AP Section 5 checks (IBAN mod-97, PT NIF mod-11, email, PDF header) before preparing."`
		}
	}
	type submissionOut struct {
		Body Submission
	}
	add(s, huma.Operation{
		OperationID: "prepare-send",
		Method:      http.MethodPost,
		Path:        "/v1/feap/prepare-send",
		Tags:        subTags,
		Summary:     "Prepare a validated CIUS-PT XML transmission to FE-AP for human confirmation",
		Description: "Validates a CIUS-PT UBL 2.1 XML document and stages an in-memory submission preview. Nothing is sent to FE-AP until a human confirms it with the approver token.",
	}, true, false, false, func(ctx context.Context, in *prepareSendIn) (*submissionOut, error) {
		doc, err := ciuspt.ReadMax(strings.NewReader(in.Body.XML), maxBody)
		if err != nil {
			return nil, err
		}
		if probs := ciuspt.CheckWithOptions(doc, ciuspt.CheckOptions{StrictFEAP: in.Body.Strict}); len(probs) > 0 {
			return nil, probs
		}
		sum := ciuspt.Summarize(doc)
		kind := doc.Kind
		dryRun := in.Body.DryRun
		sub, err := s.addPrepared("ProcessDocument("+string(kind)+")", dryRun, "application/xml; charset=utf-8", []byte(in.Body.XML), &sum,
			func(ctx context.Context, c *ciuspt.Client, payload []byte) (sendOutcome, error) {
				res, err := c.SendDocument(ctx, kind, payload, dryRun)
				if err != nil {
					return sendOutcome{}, err
				}
				return sendOutcome{sendResult: &res}, nil
			})
		if err != nil {
			return nil, err
		}
		return &submissionOut{Body: sub}, nil
	})

	type prepareMarkIn struct {
		Body struct {
			Sender      string `json:"sender" doc:"Sender ID from list-queued-messages (e.g. FEAP_PT)."`
			ReceiverVAT string `json:"receiverVat" doc:"Supplier VAT ID (e.g. PT599999993)."`
			MessageID   string `json:"messageId" doc:"MessageId from list-queued-messages."`
		}
	}
	add(s, huma.Operation{
		OperationID: "prepare-mark-processed",
		Method:      http.MethodPost,
		Path:        "/v1/feap/prepare-mark-processed",
		Tags:        subTags,
		Summary:     "Prepare acknowledging a FE-AP status message as processed for human confirmation",
		Description: "Stages a ChangeQueuedToProcessed request for human confirmation with the approver token.",
	}, true, false, false, func(ctx context.Context, in *prepareMarkIn) (*submissionOut, error) {
		if strings.TrimSpace(in.Body.Sender) == "" || strings.TrimSpace(in.Body.ReceiverVAT) == "" || strings.TrimSpace(in.Body.MessageID) == "" {
			return nil, huma.Error422UnprocessableEntity("sender, receiverVat, and messageId are required")
		}
		raw, _ := json.MarshalIndent(in.Body, "", "  ")
		sender, recv, mid := in.Body.Sender, in.Body.ReceiverVAT, in.Body.MessageID
		sub, err := s.addPrepared("ChangeQueuedToProcessed", false, "application/json; charset=utf-8", raw, nil,
			func(ctx context.Context, c *ciuspt.Client, _ []byte) (sendOutcome, error) {
				if err := c.MarkMessageProcessed(ctx, sender, recv, mid); err != nil {
					return sendOutcome{}, err
				}
				return sendOutcome{acknowledged: true}, nil
			})
		if err != nil {
			return nil, err
		}
		return &submissionOut{Body: sub}, nil
	})

	type idIn struct {
		ID string `path:"id" json:"id" doc:"Submission preview ID returned by prepare-*."`
	}
	add(s, huma.Operation{
		OperationID: "get-submission",
		Method:      http.MethodGet,
		Path:        "/v1/submissions/{id}",
		Tags:        subTags,
		Summary:     "Check the status and FE-AP response of a prepared submission",
	}, true, true, false, func(ctx context.Context, in *idIn) (*submissionOut, error) {
		e, err := s.submissions.get(in.ID)
		if err != nil {
			return nil, err
		}
		return &submissionOut{Body: e.Submission}, nil
	})

	// Raw payload inspection endpoint (reader or approver token; not exposed as MCP tool).
	s.mux.Handle("GET /v1/submissions/{id}/payload", s.requireReader(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e, err := s.submissions.get(r.PathValue("id"))
		if err != nil {
			http.Error(w, "no such submission preview", http.StatusNotFound)
			return
		}
		if len(e.payload) == 0 {
			http.Error(w, "payload already cleared after transmission", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", e.contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(e.payload)
	})))

	// Human-only confirmation endpoint (approver token ONLY, never exposed via MCP).
	type confirmIn struct {
		ID     string `path:"id" json:"id"`
		SHA256 string `query:"sha256" doc:"Optional expected SHA-256 hex digest to bind confirmation to the exact inspected payload."`
	}
	add(s, huma.Operation{
		OperationID: "confirm-submission",
		Method:      http.MethodPost,
		Path:        "/v1/submissions/{id}/confirm",
		Tags:        subTags,
		Summary:     "Confirm and transmit a prepared submission to FE-AP (approver token only)",
		Metadata:    map[string]any{approveMeta: true},
	}, false, false, true, func(ctx context.Context, in *confirmIn) (*submissionOut, error) {
		if in.SHA256 != "" {
			e, err := s.submissions.get(in.ID)
			if err != nil {
				return nil, err
			}
			if e.SHA256 != in.SHA256 {
				return nil, huma.Error409Conflict("submission SHA-256 does not match expected digest")
			}
		}
		client, entry, err := s.beginConfirm(in.ID)
		if err != nil {
			return nil, err
		}
		// Detach from caller HTTP cancellation (e.g. closing browser tab) so an in-flight FE-AP
		// transmission finishes cleanly and records its RequestId instead of risking duplicates.
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), submitTimeout)
		defer cancel()
		out, serr := entry.send(sendCtx, client, entry.payload)
		done := s.submissions.finish(in.ID, out, serr)
		return &submissionOut{Body: done}, nil
	})

	type deletedOut struct {
		Body struct {
			Deleted int `json:"deleted"`
		}
	}
	add(s, huma.Operation{
		OperationID: "cancel-submission",
		Method:      http.MethodDelete,
		Path:        "/v1/submissions/{id}",
		Tags:        subTags,
		Summary:     "Cancel or delete a prepared submission (approver token only)",
		Metadata:    map[string]any{approveMeta: true},
	}, false, false, false, func(ctx context.Context, in *idIn) (*deletedOut, error) {
		if err := s.submissions.remove(in.ID); err != nil {
			return nil, err
		}
		out := &deletedOut{}
		out.Body.Deleted = 1
		return out, nil
	})

	type clearIn struct {
		All       bool `query:"all" doc:"Remove all non-sending submissions (pending + completed)."`
		Completed bool `query:"completed" doc:"Remove only completed (sent/failed) submissions, preserving pending previews."`
	}
	add(s, huma.Operation{
		OperationID: "clear-submissions",
		Method:      http.MethodDelete,
		Path:        "/v1/submissions",
		Tags:        subTags,
		Summary:     "Clear pending or completed submissions (approver token only)",
		Metadata:    map[string]any{approveMeta: true},
	}, false, false, false, func(ctx context.Context, in *clearIn) (*deletedOut, error) {
		out := &deletedOut{}
		switch {
		case in.All:
			out.Body.Deleted = s.submissions.clearAllNonSending()
		case in.Completed:
			out.Body.Deleted = s.submissions.clearCompleted()
		default:
			out.Body.Deleted = s.submissions.clearPending()
		}
		return out, nil
	})
}
