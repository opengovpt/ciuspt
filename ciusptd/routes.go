package main

import (
	"bytes"
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/ciuspt"
)

func (s *service) registerRoutes() {
	refTags := []string{"Reference"}
	xmlTags := []string{"CIUS-PT"}
	feapTags := []string{"FE-AP"}

	type listNamesOut struct {
		Body struct {
			Lists []string `json:"lists"`
		}
	}
	add(s, huma.Operation{
		OperationID: "list-codes",
		Method:      http.MethodGet,
		Path:        "/v1/lists",
		Tags:        refTags,
		Summary:     "List available CIUS-PT / FE-AP code tables",
	}, true, true, false, func(ctx context.Context, _ *struct{}) (*listNamesOut, error) {
		out := &listNamesOut{}
		out.Body.Lists = ciuspt.ListNames()
		return out, nil
	})

	type getListIn struct {
		Name string `path:"name" json:"name"`
	}
	type getListOut struct {
		Body struct {
			Name  string        `json:"name"`
			Codes []ciuspt.Code `json:"codes"`
		}
	}
	add(s, huma.Operation{
		OperationID: "get-list",
		Method:      http.MethodGet,
		Path:        "/v1/lists/{name}",
		Tags:        refTags,
		Summary:     "Get one CIUS-PT / FE-AP code table",
	}, true, true, false, func(ctx context.Context, in *getListIn) (*getListOut, error) {
		codes, ok := ciuspt.List(in.Name)
		if !ok {
			return nil, huma.Error404NotFound("unknown code list name; call list-codes to see valid names")
		}
		out := &getListOut{}
		out.Body.Name = in.Name
		out.Body.Codes = codes
		return out, nil
	})

	type xmlIn struct {
		Body struct {
			XML    string `json:"xml" doc:"CIUS-PT 2.1.1 UBL 2.1 Invoice or CreditNote XML."`
			Strict bool   `json:"strict,omitempty" doc:"Also enforce FE-AP Section 5 portal quality rules (IBAN mod-97, PT NIF mod-11, email, PDF header)."`
		}
	}
	type validateOut struct {
		Body struct {
			Valid        bool             `json:"valid"`
			ProblemCount int              `json:"problemCount"`
			Truncated    bool             `json:"truncated,omitempty"`
			Problems     []ciuspt.Problem `json:"problems"`
			Summary      ciuspt.Summary   `json:"summary"`
		}
	}
	add(s, huma.Operation{
		OperationID: "validate",
		Method:      http.MethodPost,
		Path:        "/v1/ciuspt/validate",
		Tags:        xmlTags,
		Summary:     "Validate a CIUS-PT 2.1.1 UBL 2.1 XML document",
	}, true, true, false, func(ctx context.Context, in *xmlIn) (*validateOut, error) {
		doc, err := ciuspt.ReadMax(strings.NewReader(in.Body.XML), maxBody)
		if err != nil {
			return nil, err
		}
		probs, total := ciuspt.CheckLimit(doc, ciuspt.CheckOptions{StrictFEAP: in.Body.Strict}, ciuspt.DefaultMaxProblems)
		if probs == nil {
			probs = []ciuspt.Problem{}
		}
		out := &validateOut{}
		out.Body.Valid = total == 0
		out.Body.ProblemCount = total
		out.Body.Truncated = total > len(probs)
		out.Body.Problems = probs
		out.Body.Summary = ciuspt.Summarize(doc)
		return out, nil
	})

	type summarizeOut struct {
		Body ciuspt.Summary
	}
	add(s, huma.Operation{
		OperationID: "summarize",
		Method:      http.MethodPost,
		Path:        "/v1/ciuspt/summarize",
		Tags:        xmlTags,
		Summary:     "Summarize a CIUS-PT 2.1.1 XML document",
	}, true, true, false, func(ctx context.Context, in *xmlIn) (*summarizeOut, error) {
		doc, err := ciuspt.ReadMax(strings.NewReader(in.Body.XML), maxBody)
		if err != nil {
			return nil, err
		}
		return &summarizeOut{Body: ciuspt.Summarize(doc)}, nil
	})

	type parseOut struct {
		Body ciuspt.Document
	}
	add(s, huma.Operation{
		OperationID: "parse",
		Method:      http.MethodPost,
		Path:        "/v1/ciuspt/parse",
		Tags:        xmlTags,
		Summary:     "Parse a CIUS-PT 2.1.1 XML document into typed JSON",
	}, true, true, false, func(ctx context.Context, in *xmlIn) (*parseOut, error) {
		doc, err := ciuspt.ReadMax(strings.NewReader(in.Body.XML), maxBody)
		if err != nil {
			return nil, err
		}
		if doc.Lines == nil {
			doc.Lines = []ciuspt.Line{}
		}
		if doc.TaxTotals == nil {
			doc.TaxTotals = []ciuspt.TaxTotal{}
		}
		return &parseOut{Body: *doc}, nil
	})

	type buildIn struct {
		Body ciuspt.Document
	}
	type buildOut struct {
		Body struct {
			XML string `json:"xml"`
		}
	}
	add(s, huma.Operation{
		OperationID: "build-xml",
		Method:      http.MethodPost,
		Path:        "/v1/ciuspt/build-xml",
		Tags:        xmlTags,
		Summary:     "Build a validated CIUS-PT 2.1.1 UBL 2.1 XML document from JSON",
	}, true, true, false, func(ctx context.Context, in *buildIn) (*buildOut, error) {
		var buf bytes.Buffer
		if err := ciuspt.Write(&buf, &in.Body); err != nil {
			return nil, err
		}
		out := &buildOut{}
		out.Body.XML = buf.String()
		return out, nil
	})

	// Read-only FE-AP endpoints.
	type resultIn struct {
		RequestID string `path:"id" json:"requestId" doc:"FE-AP RequestId (GUID) returned by ProcessDocument."`
	}
	type resultOut struct {
		Body ciuspt.ProcessResult
	}
	add(s, huma.Operation{
		OperationID: "get-process-result",
		Method:      http.MethodGet,
		Path:        "/v1/feap/results/{id}",
		Tags:        feapTags,
		Summary:     "Poll asynchronous FE-AP processing status for a RequestId",
	}, true, true, true, func(ctx context.Context, in *resultIn) (*resultOut, error) {
		c, err := s.activeClient()
		if err != nil {
			return nil, err
		}
		res, err := c.GetProcessResult(ctx, in.RequestID)
		if err != nil {
			return nil, err
		}
		return &resultOut{Body: res}, nil
	})

	type listMsgIn struct {
		ReceiverVAT string `query:"receiverVat" json:"receiverVat" doc:"Supplier VAT ID (e.g. PT599999993)."`
		StartDate   string `query:"startDate" json:"startDate,omitempty" doc:"Optional start date filter (YYYY-MM-DD)."`
	}
	type listMsgOut struct {
		Body struct {
			Messages []ciuspt.QueuedMessage `json:"messages"`
		}
	}
	add(s, huma.Operation{
		OperationID: "list-queued-messages",
		Method:      http.MethodGet,
		Path:        "/v1/feap/messages",
		Tags:        feapTags,
		Summary:     "List unread FE-AP status messages for a supplier VAT ID",
	}, true, true, true, func(ctx context.Context, in *listMsgIn) (*listMsgOut, error) {
		c, err := s.activeClient()
		if err != nil {
			return nil, err
		}
		msgs, err := c.ListQueuedMessages(ctx, in.ReceiverVAT, in.StartDate)
		if err != nil {
			return nil, err
		}
		out := &listMsgOut{}
		out.Body.Messages = msgs
		return out, nil
	})

	type getMsgIn struct {
		ReceiverVAT string `query:"receiverVat" json:"receiverVat"`
		Sender      string `query:"sender" json:"sender"`
		MessageID   string `query:"messageId" json:"messageId"`
	}
	type getMsgOut struct {
		Body ciuspt.MessageData
	}
	add(s, huma.Operation{
		OperationID: "get-message-data",
		Method:      http.MethodGet,
		Path:        "/v1/feap/message-data",
		Tags:        feapTags,
		Summary:     "Fetch and parse one FE-AP ubl:DocumentStatus message",
	}, true, true, true, func(ctx context.Context, in *getMsgIn) (*getMsgOut, error) {
		c, err := s.activeClient()
		if err != nil {
			return nil, err
		}
		md, err := c.GetMessageData(ctx, in.ReceiverVAT, in.Sender, in.MessageID)
		if err != nil {
			return nil, err
		}
		return &getMsgOut{Body: md}, nil
	})
}
