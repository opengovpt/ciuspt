package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/ciuspt"
	"github.com/opengovpt/ciuspt/ciusptd/internal/fake"
)

const (
	testReader   = "0123456789abcdef0123456789abcdef0123456789abcdef"
	testApprover = "fedcba9876543210fedcba9876543210fedcba9876543210"
)

func buildSampleCIUSXML(t *testing.T) string {
	t.Helper()
	doc := &ciuspt.Document{
		Kind:                 ciuspt.KindInvoice,
		CustomizationID:      ciuspt.DefaultCustomizationID,
		ID:                   "FT 2026/009",
		IssueDate:            "2026-06-15",
		DueDate:              "2026-07-15",
		TypeCode:             "380",
		DocumentCurrencyCode: "EUR",
		AccountingCost:       "COMP-2026-42",
		Supplier: ciuspt.Party{
			RegistrationName: "Fornecedor Exemplo, Lda.",
			VATID:            "PT599999993",
			TaxSchemeID:      "VAT",
			PostalAddress: ciuspt.PostalAddress{
				StreetName:  "Rua Exemplo 1",
				CityName:    "Lisboa",
				PostalZone:  "1100-001",
				CountryCode: "PT",
			},
		},
		Customer: ciuspt.Party{
			RegistrationName: "Município de Exemplo",
			VATID:            "PT500000018",
			TaxSchemeID:      "VAT",
			PostalAddress: ciuspt.PostalAddress{
				StreetName:  "Praça Central 1",
				CityName:    "Porto",
				PostalZone:  "4000-001",
				CountryCode: "PT",
			},
		},
		Delivery: &ciuspt.Delivery{
			Address: &ciuspt.PostalAddress{
				StreetName:  "Praça Central 1",
				CityName:    "Porto",
				PostalZone:  "4000-001",
				CountryCode: "PT",
			},
		},
		TaxTotals: []ciuspt.TaxTotal{
			{
				TaxAmount: ciuspt.Amount{Value: "23.00", CurrencyID: "EUR"},
				Subtotals: []ciuspt.TaxSubtotal{
					{
						TaxableAmount: ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"},
						TaxAmount:     ciuspt.Amount{Value: "23.00", CurrencyID: "EUR"},
						TaxCategory:   ciuspt.TaxCategory{ID: "S", Percent: "23.00", TaxSchemeID: "VAT"},
					},
				},
			},
		},
		LegalMonetaryTotal: ciuspt.MonetaryTotal{
			LineExtensionAmount: ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"},
			TaxExclusiveAmount:  ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"},
			TaxInclusiveAmount:  ciuspt.Amount{Value: "123.00", CurrencyID: "EUR"},
			PayableAmount:       ciuspt.Amount{Value: "123.00", CurrencyID: "EUR"},
		},
		Lines: []ciuspt.Line{
			{
				ID:                  "1",
				Quantity:            "1.00",
				UnitCode:            "C62",
				LineExtensionAmount: ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"},
				Item: ciuspt.Item{
					Name:        "Licença anual",
					TaxCategory: ciuspt.TaxCategory{ID: "S", Percent: "23.00", TaxSchemeID: "VAT"},
				},
				Price: ciuspt.Price{PriceAmount: ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"}},
			},
		},
	}
	var buf bytes.Buffer
	if err := ciuspt.Write(&buf, doc); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestHumanInTheLoopFEAPWorkflowAndSecurity(t *testing.T) {
	feapSrv := httptest.NewServer(fake.NewWithOptions(fake.Options{
		Username:  "PT599999993",
		Password:  "feap-pass",
		BasicUser: "msg-user",
		BasicPass: "msg-pass",
	}).Handler())
	defer feapSrv.Close()

	client, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: ciuspt.EnvPreProd,
		BaseURL:     feapSrv.URL,
		MessagesURL: feapSrv.URL,
		Username:    "PT599999993",
		Password:    "feap-pass",
		BasicUser:   "msg-user",
		BasicPass:   "msg-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, h := newService(client, ciuspt.EnvPreProd, testReader, testApprover, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(h)
	defer srv.Close()

	xmlDoc := buildSampleCIUSXML(t)

	// Connect MCP client with reader token: verify confirm tool is NOT exposed!
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := mc.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp",
		HTTPClient: &http.Client{
			Transport: toCiusptd{find: at(srv.URL+"/mcp", testReader)},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	for tool := range cs.Tools(ctx, nil) {
		if strings.Contains(tool.Name, "confirm") || strings.Contains(tool.Name, "cancel") || strings.Contains(tool.Name, "clear") {
			t.Fatalf("human-only tool leaked onto MCP: %s", tool.Name)
		}
	}

	// Prepare send via MCP.
	prepRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "ciuspt_prepare_send",
		Arguments: map[string]any{"xml": xmlDoc, "dryRun": false, "strict": true},
	})
	if err != nil || prepRes.IsError {
		t.Fatalf("prepare_send failed: res=%+v err=%v", prepRes, err)
	}
	var sub Submission
	if err := json.Unmarshal([]byte(prepRes.Content[0].(*mcp.TextContent).Text), &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Status != "pending" || sub.ConfirmURL == "" || sub.PayloadURL == "" {
		t.Fatalf("unexpected prepared submission: %+v", sub)
	}

	// Reader token MUST NOT be allowed to confirm!
	reqBad, _ := http.NewRequest(http.MethodPost, srv.URL+sub.ConfirmURL, nil)
	reqBad.Header.Set("Authorization", "Bearer "+testReader)
	resBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	resBad.Body.Close()
	if resBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reader token confirm want 401, got %d", resBad.StatusCode)
	}

	// Human confirms with approver token.
	reqOK, _ := http.NewRequest(http.MethodPost, srv.URL+sub.ConfirmURL, nil)
	reqOK.Header.Set("Authorization", "Bearer "+testApprover)
	resOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	var confirmed Submission
	if err := json.NewDecoder(resOK.Body).Decode(&confirmed); err != nil {
		t.Fatal(err)
	}
	resOK.Body.Close()
	if resOK.StatusCode != http.StatusOK || confirmed.Status != "sent" || confirmed.SendResult == nil || confirmed.SendResult.RequestID == "" {
		t.Fatalf("confirm failed: status=%d body=%+v", resOK.StatusCode, confirmed)
	}

	// Poll process result via MCP.
	pollRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "ciuspt_get_process_result",
		Arguments: map[string]any{"requestId": confirmed.SendResult.RequestID},
	})
	if err != nil || pollRes.IsError || !strings.Contains(pollRes.Content[0].(*mcp.TextContent).Text, "FINISHED") {
		t.Fatalf("get_process_result failed: res=%+v err=%v", pollRes, err)
	}

	// List queued messages via MCP -> should contain ACCEPTED status from local simulator!
	msgRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "ciuspt_list_queued_messages",
		Arguments: map[string]any{"receiverVat": "PT599999993"},
	})
	if err != nil || msgRes.IsError || !strings.Contains(msgRes.Content[0].(*mcp.TextContent).Text, "QUEUE") {
		t.Fatalf("list_queued_messages failed: res=%+v err=%v", msgRes, err)
	}
}

func TestScrubMCPErrorsStreamingAndSpoofGuard(t *testing.T) {
	// Spoofed Mcp-Method: subscriptions/listen with tools/call must return 400.
	_, h := newService(nil, ciuspt.EnvPreProd, testReader, testApprover, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(h)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`))
	req.Header.Set("Authorization", "Bearer "+testReader)
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("spoofed subscriptions/listen want 400, got %d", resp.StatusCode)
	}

	// Streaming SSE flush test.
	flushed := make(chan struct{})
	release := make(chan struct{})
	sseSrv := httptest.NewServer(scrubMCPErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":9007199254740993,\"error\":{\"code\":-32602,\"message\":\"secret PT599999993\"}}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(flushed)
		<-release
	})))
	defer sseSrv.Close()

	sreq, _ := http.NewRequest(http.MethodPost, sseSrv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen"}`))
	sreq.Header.Set("Mcp-Method", "subscriptions/listen")
	sresp, err := http.DefaultClient.Do(sreq)
	if err != nil {
		t.Fatal(err)
	}
	defer sresp.Body.Close()
	<-flushed
	line, err := bufio.NewReader(sresp.Body).ReadString('\n')
	close(release)
	if err != nil || strings.Contains(line, "PT599999993") || !strings.Contains(line, "9007199254740993") {
		t.Fatalf("SSE scrub failed: line=%q err=%v", line, err)
	}

	// Case-variant "METHOD" spoof must return 400 (S3).
	reqCase, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"METHOD":"subscriptions/listen","method":"tools/call"}`))
	reqCase.Header.Set("Authorization", "Bearer "+testReader)
	reqCase.Header.Set("Mcp-Method", "subscriptions/listen")
	respCase, err := http.DefaultClient.Do(reqCase)
	if err != nil {
		t.Fatal(err)
	}
	respCase.Body.Close()
	if respCase.StatusCode != http.StatusBadRequest {
		t.Fatalf("case-variant METHOD spoof want 400, got %d", respCase.StatusCode)
	}
}

func TestSubmissionStoreByteCapAndErrorMapping(t *testing.T) {
	store := newSubmissionStore()
	// Adding payloads exceeding maxStoredPayloadBytes (64 MiB) is rejected with 429.
	big := bytes.Repeat([]byte("X"), 20<<20)
	for i := 0; i < 3; i++ {
		if _, err := store.add("send_document", "preprod", true, "application/xml", big, nil, nil); err != nil {
			t.Fatalf("add %d unexpected error: %v", i, err)
		}
	}
	if _, err := store.add("send_document", "preprod", true, "application/xml", big, nil, nil); err == nil {
		t.Fatal("expected 4th 20 MiB submission to be refused over 64 MiB cap")
	}

	// App mode disables /docs.
	_, appH := newServiceWithOpts(nil, ciuspt.EnvPreProd, testReader, testApprover, true, slog.New(slog.DiscardHandler))
	appSrv := httptest.NewServer(appH)
	defer appSrv.Close()
	docsRes, err := http.Get(appSrv.URL + "/docs")
	if err != nil {
		t.Fatal(err)
	}
	docsRes.Body.Close()
	if docsRes.StatusCode != http.StatusNotFound {
		t.Fatalf("/docs in app mode want 404, got %d", docsRes.StatusCode)
	}

	// ErrNotConfigured maps to 412 when MessagesURL/BasicAuth not configured.
	feapSrv := httptest.NewServer(fake.New("PT599999993", "feap-pass").Handler())
	defer feapSrv.Close()
	docOnly, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: ciuspt.EnvPreProd,
		BaseURL:     feapSrv.URL,
		Username:    "PT599999993",
		Password:    "feap-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, srvH := newService(docOnly, ciuspt.EnvPreProd, testReader, testApprover, slog.New(slog.DiscardHandler))
	apiSrv := httptest.NewServer(srvH)
	defer apiSrv.Close()
	msgReq, _ := http.NewRequest(http.MethodGet, apiSrv.URL+"/v1/feap/messages?receiverVat=PT599999993", nil)
	msgReq.Header.Set("Authorization", "Bearer "+testReader)
	msgRes, err := http.DefaultClient.Do(msgReq)
	if err != nil {
		t.Fatal(err)
	}
	msgRes.Body.Close()
	if msgRes.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("unconfigured messages endpoint want 412, got %d", msgRes.StatusCode)
	}

	// SF4: readSecretFile loads trimmed secret from disk without exposing env vars.
	sf := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(sf, []byte(testReader+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotSec, err := readSecretFile(sf)
	if err != nil || gotSec != testReader {
		t.Fatalf("readSecretFile got %q err=%v", gotSec, err)
	}
}
