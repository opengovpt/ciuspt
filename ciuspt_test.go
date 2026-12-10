package ciuspt_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/opengovpt/ciuspt"
)

func sampleInvoice() *ciuspt.Document {
	return &ciuspt.Document{
		Kind:                        ciuspt.KindInvoice,
		CustomizationID:             ciuspt.DefaultCustomizationID,
		ID:                          "FT 2026/001",
		IssueDate:                   "2026-06-15",
		DueDate:                     "2026-07-15",
		TypeCode:                    "380",
		Notes:                       []string{"#ADDITIONALPROPERTY#CABIMENTO#CAB-2026-0042#", "#NUMBER@ATCERTIFIEDPROGRAM#1234#", "#HASHCODE@ATCERTIFIEDPROGRAM#ABCD#"},
		DocumentCurrencyCode:        "EUR",
		AccountingCost:              "COMP-2026-9988",
		BuyerReference:              "REQ-42",
		OrderReference:              &ciuspt.OrderReference{ID: "NE-2026-77"},
		ContractDocumentReferenceID: "CONT-2026-10",
		Supplier: ciuspt.Party{
			EndpointID:       "faturacao@fornecedor.pt",
			EndpointSchemeID: "EM",
			RegistrationName: "Fornecedor Exemplo, Lda.",
			VATID:            "PT599999993",
			TaxSchemeID:      "VAT",
			PostalAddress: ciuspt.PostalAddress{
				StreetName:  "Rua do Comércio, 10",
				CityName:    "Lisboa",
				PostalZone:  "1100-148",
				CountryCode: "PT",
			},
			Contact: &ciuspt.Contact{
				Name:           "Maria Silva",
				ElectronicMail: "maria@fornecedor.pt",
			},
		},
		Customer: ciuspt.Party{
			EndpointID:       "feap@municipio.pt",
			EndpointSchemeID: "EM",
			RegistrationName: "Município de Exemplo",
			VATID:            "PT500000018",
			TaxSchemeID:      "VAT",
			PostalAddress: ciuspt.PostalAddress{
				StreetName:  "Praça do Município, 1",
				CityName:    "Porto",
				PostalZone:  "4000-001",
				CountryCode: "PT",
			},
		},
		PaymentMeans: []ciuspt.PaymentMeans{
			{
				Code: "30",
				PayeeFinancialAccount: &ciuspt.FinancialAcct{
					ID: "PT50000201231234567890154",
				},
			},
		},
		TaxTotals: []ciuspt.TaxTotal{
			{
				TaxAmount: ciuspt.Amount{Value: "230.00", CurrencyID: "EUR"},
				Subtotals: []ciuspt.TaxSubtotal{
					{
						TaxableAmount: ciuspt.Amount{Value: "1000.00", CurrencyID: "EUR"},
						TaxAmount:     ciuspt.Amount{Value: "230.00", CurrencyID: "EUR"},
						TaxCategory: ciuspt.TaxCategory{
							ID:          "S",
							Percent:     "23.00",
							TaxSchemeID: "VAT",
						},
					},
					{
						TaxableAmount: ciuspt.Amount{Value: "200.00", CurrencyID: "EUR"},
						TaxAmount:     ciuspt.Amount{Value: "0.00", CurrencyID: "EUR"},
						TaxCategory: ciuspt.TaxCategory{
							ID:                  "E",
							Percent:             "0.00",
							ExemptionReasonCode: "M07",
							ExemptionReason:     "Isento artigo 9.º do CIVA",
							TaxSchemeID:         "VAT",
						},
					},
				},
			},
		},
		LegalMonetaryTotal: ciuspt.MonetaryTotal{
			LineExtensionAmount: ciuspt.Amount{Value: "1200.00", CurrencyID: "EUR"},
			TaxExclusiveAmount:  ciuspt.Amount{Value: "1200.00", CurrencyID: "EUR"},
			TaxInclusiveAmount:  ciuspt.Amount{Value: "1430.00", CurrencyID: "EUR"},
			PayableAmount:       ciuspt.Amount{Value: "1430.00", CurrencyID: "EUR"},
		},
		Lines: []ciuspt.Line{
			{
				ID:                  "1",
				Quantity:            "10.00",
				UnitCode:            "HUR",
				LineExtensionAmount: ciuspt.Amount{Value: "1000.00", CurrencyID: "EUR"},
				Item: ciuspt.Item{
					Name: "Serviços de consultoria informática",
					TaxCategory: ciuspt.TaxCategory{
						ID:          "S",
						Percent:     "23.00",
						TaxSchemeID: "VAT",
					},
				},
				Price: ciuspt.Price{
					PriceAmount: ciuspt.Amount{Value: "100.00", CurrencyID: "EUR"},
				},
			},
			{
				ID:                  "2",
				Quantity:            "1.00",
				UnitCode:            "C62",
				LineExtensionAmount: ciuspt.Amount{Value: "200.00", CurrencyID: "EUR"},
				Item: ciuspt.Item{
					Name: "Formação profissional certificada DGERT",
					TaxCategory: ciuspt.TaxCategory{
						ID:          "E",
						Percent:     "0.00",
						TaxSchemeID: "VAT",
					},
					AdditionalProperties: []ciuspt.AdditionalProperty{
						{Name: "#TAXEXEMPTIONREASONCODE@CLASSIFIEDTAXCATEGORY#", Value: "M07"},
						{Name: "#TAXEXEMPTIONREASON@CLASSIFIEDTAXCATEGORY#", Value: "Isento artigo 9.º do CIVA"},
					},
				},
				Price: ciuspt.Price{
					PriceAmount: ciuspt.Amount{Value: "200.00", CurrencyID: "EUR"},
				},
			},
		},
	}
}

func TestWriteReadRoundTripAndStrictFEAP(t *testing.T) {
	doc := sampleInvoice()
	if probs := ciuspt.CheckWithOptions(doc, ciuspt.CheckOptions{StrictFEAP: true}); len(probs) > 0 {
		t.Fatalf("sampleInvoice failed strict check: %v", probs)
	}
	var buf bytes.Buffer
	if err := ciuspt.Write(&buf, doc); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	got, err := ciuspt.Read(&buf)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if probs := ciuspt.CheckWithOptions(got, ciuspt.CheckOptions{StrictFEAP: true}); len(probs) > 0 {
		t.Fatalf("round-tripped invoice failed strict check: %v", probs)
	}
	sum := ciuspt.Summarize(got)
	if sum.Compromisso != "COMP-2026-9988" || sum.Cabimento != "CAB-2026-0042" || sum.ATHashCode != "ABCD" || sum.PayableAmount != "1430.00" {
		t.Fatalf("unexpected summary: %+v", sum)
	}
}

func TestValidationCatchesViolations(t *testing.T) {
	// Credit note missing BillingReference.
	cn := sampleInvoice()
	cn.Kind = ciuspt.KindCreditNote
	cn.TypeCode = "381"
	probs := ciuspt.Check(cn)
	if !hasRule(probs, "BR-CIUS-PT-25") {
		t.Fatalf("expected BR-CIUS-PT-25, got %v", probs)
	}

	// Totals mismatch.
	bad := sampleInvoice()
	bad.LegalMonetaryTotal.PayableAmount.Value = "9999.00"
	probs = ciuspt.Check(bad)
	if !hasRule(probs, "DT-CIUS-PT-166") {
		t.Fatalf("expected DT-CIUS-PT-166, got %v", probs)
	}

	// StrictFEAP catches bad IBAN, bad NIF, bad email, and non-PDF attachment.
	badStrict := sampleInvoice()
	badStrict.PaymentMeans[0].PayeeFinancialAccount.ID = "PT50000000000000000000000"
	badStrict.Customer.VATID = "PT111111111"
	badStrict.Supplier.Contact.ElectronicMail = "not-an-email"
	badStrict.AdditionalDocumentReferences = []ciuspt.AdditionalReference{
		{
			ID: "ATT-1",
			Attachment: &ciuspt.Attachment{
				EmbeddedBase64: base64.StdEncoding.EncodeToString([]byte("not a pdf")),
				MimeCode:       "application/pdf",
				Filename:       "doc.pdf",
			},
		},
	}
	probs = ciuspt.CheckWithOptions(badStrict, ciuspt.CheckOptions{StrictFEAP: true})
	for _, want := range []string{"BR-CIUS-PT-72", "PT-NIF", "BR-CIUS-PT-68", "BR-CIUS-PT-67"} {
		if !hasRule(probs, want) {
			t.Fatalf("expected %s, got %v", want, probs)
		}
	}

	// XXE / DOCTYPE must be rejected.
	_, err := ciuspt.Read(strings.NewReader(`<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY x "y">]><Invoice xmlns="urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"/>`))
	if err == nil {
		t.Fatal("expected DOCTYPE to be rejected")
	}
}

func TestOfficialESPapExamples(t *testing.T) {
	dir := os.Getenv("CIUSPT_EXAMPLES_DIR")
	if dir == "" {
		t.Skip("set CIUSPT_EXAMPLES_DIR to validate official eSPap CIUS-PT 2.1.1 XML examples")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no XML files in %s: %v", dir, err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ciuspt.Read(bytes.NewReader(raw))
		if err != nil {
			t.Errorf("%s: Read failed: %v", filepath.Base(f), err)
			continue
		}
		if probs := ciuspt.Check(doc); len(probs) > 0 {
			t.Errorf("%s: Check failed: %v", filepath.Base(f), probs)
		}
		var out bytes.Buffer
		if err := ciuspt.Write(&out, doc); err != nil {
			t.Errorf("%s: Write round-trip failed: %v", filepath.Base(f), err)
		}
	}
}

func TestFEAPClientJWTAndMessages(t *testing.T) {
	var tokenCalls atomic.Int32
	var processCalls atomic.Int32
	statusXML := `<?xml version="1.0" encoding="UTF-8"?><DocumentStatus xmlns="urn:oasis:names:specification:ubl:schema:xsd:DocumentStatus-2" xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2" xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"><cac:DocumentResponse><cac:Response><cbc:ResponseCode>11</cbc:ResponseCode><cbc:Description>Processado</cbc:Description></cac:Response><cac:DocumentReference><cbc:ID>FT 2026/001</cbc:ID></cac:DocumentReference></cac:DocumentResponse></DocumentStatus>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/Account/token":
			n := tokenCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"IsValid": true,
				"Data":    "tok-" + string(rune('0'+n)),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/async/plain/ProcessDocument/country/PT/INVOICE/true":
			if processCalls.Add(1) == 1 {
				// Force 401 once to verify automatic JWT re-authentication.
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte("5879EE64-01C3-4E16-BF48-427CD8950492"))
		case r.Method == http.MethodGet && r.URL.Path == "/api/AsyncProcessesMonitor/processDocument/result/5879EE64-01C3-4E16-BF48-427CD8950492":
			_, _ = w.Write([]byte(`{"5879EE64-01C3-4E16-BF48-427CD8950492":"FINISHED"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/ListQueuedMessageIds":
			u, p, ok := r.BasicAuth()
			if !ok || u != "PT599999993" || p != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"IsValid":true,"ResultCode":200,"ResultData":{"MessageIds":[{"MessageId":"msg-1","Receiver":"PT599999993","Sender":"FEAP_PT","Status":"QUEUE"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/GetMessageData":
			b64 := base64.StdEncoding.EncodeToString([]byte(statusXML))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"IsValid": true,
				"ResultData": map[string]any{
					"MessageId":   "msg-1",
					"Receiver":    "PT599999993",
					"Sender":      "FEAP_PT",
					"ContentType": "application/xml",
					"Base64Data":  b64,
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/ChangeQueuedToProcessed":
			_, _ = w.Write([]byte(`{"IsValid":true,"ResultCode":200}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: ciuspt.EnvPreProd,
		BaseURL:     srv.URL,
		Username:    "PT599999993",
		Password:    "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	resp, err := c.SendDocument(ctx, ciuspt.KindInvoice, []byte("<Invoice/>"), true)
	if err != nil {
		t.Fatalf("SendDocument failed: %v", err)
	}
	if resp.RequestID != "5879EE64-01C3-4E16-BF48-427CD8950492" || tokenCalls.Load() != 2 {
		t.Fatalf("unexpected resp=%+v tokenCalls=%d", resp, tokenCalls.Load())
	}
	pr, err := c.GetProcessResult(ctx, resp.RequestID)
	if err != nil || pr.Status != "FINISHED" {
		t.Fatalf("GetProcessResult: %+v err=%v", pr, err)
	}
	msgs, err := c.ListQueuedMessages(ctx, "PT599999993", "2026-06-01")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("ListQueuedMessages: %+v err=%v", msgs, err)
	}
	md, err := c.GetMessageData(ctx, "PT599999993", "FEAP_PT", "msg-1")
	if err != nil || md.Parsed == nil || md.Parsed.ResponseCode != "11" || md.Parsed.DocumentID != "FT 2026/001" {
		t.Fatalf("GetMessageData: %+v err=%v", md, err)
	}
	if err := c.MarkMessageProcessed(ctx, "FEAP_PT", "PT599999993", "msg-1"); err != nil {
		t.Fatalf("MarkMessageProcessed: %v", err)
	}
}

func hasRule(ps ciuspt.Problems, rule string) bool {
	for _, p := range ps {
		if p.Rule == rule {
			return true
		}
	}
	return false
}
