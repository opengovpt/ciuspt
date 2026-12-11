package ciuspt_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
		Delivery: &ciuspt.Delivery{
			Address: &ciuspt.PostalAddress{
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
		MessagesURL: srv.URL,
		Username:    "PT599999993",
		Password:    "secret",
		BasicUser:   "PT599999993",
		BasicPass:   "secret",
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

	// B3: Messages API must NOT silently fall back to Document API URL or JWT credentials.
	docOnly, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: ciuspt.EnvPreProd,
		BaseURL:     srv.URL,
		Username:    "PT599999993",
		Password:    "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docOnly.ListQueuedMessages(ctx, "PT599999993", ""); !errors.Is(err, ciuspt.ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured when MessagesURL/BasicAuth omitted, got %v", err)
	}
}

func fullOptionalInvoice() *ciuspt.Document {
	doc := sampleInvoice()
	doc.TaxPointDate = "2026-06-15"
	doc.TaxCurrencyCode = "EUR"
	doc.InvoicePeriod = &ciuspt.Period{StartDate: "2026-06-01", EndDate: "2026-06-30"}
	doc.BillingReferences = []ciuspt.BillingReference{{ID: "FT 2026/000", IssueDate: "2026-05-15"}}
	doc.DespatchDocumentReferenceID = "GR-2026-01"
	doc.ReceiptDocumentReferenceID = "REC-2026-01"
	doc.OriginatorDocumentRefID = "PROC-2026-09"
	doc.ProjectReferenceID = "PROJ-2026-01"
	doc.AdditionalDocumentReferences = []ciuspt.AdditionalReference{
		{
			ID:                  "DOC-1",
			DocumentDescription: "Guia assinada",
			Attachment: &ciuspt.Attachment{
				EmbeddedBase64: base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n%%EOF\n")),
				MimeCode:       "application/pdf",
				Filename:       "guia.pdf",
			},
		},
	}
	doc.Payee = &ciuspt.PayeeParty{Name: "Entidade Beneficiária, S.A.", IdentificationID: "PAYEE-1", CompanyID: "PT500000018"}
	doc.TaxRepresentative = &ciuspt.TaxRepresentative{
		Name:        "Representante Fiscal, Lda.",
		VATID:       "PT599999993",
		TaxSchemeID: "VAT",
		PostalAddress: ciuspt.PostalAddress{
			StreetName:  "Av. da Liberdade, 100",
			CityName:    "Lisboa",
			PostalZone:  "1250-145",
			CountryCode: "PT",
		},
	}
	doc.Delivery = &ciuspt.Delivery{
		ActualDeliveryDate: "2026-06-14",
		LocationID:         "LOC-01",
		Address: &ciuspt.PostalAddress{
			StreetName:  "Rua de Entrega, 5",
			CityName:    "Porto",
			PostalZone:  "4000-002",
			CountryCode: "PT",
		},
		PartyName: "Armazém Municipal",
	}
	doc.PaymentTermsNote = "Pagamento a 30 dias"
	return doc
}

func fullOptionalCreditNote() *ciuspt.Document {
	cn := fullOptionalInvoice()
	cn.Kind = ciuspt.KindCreditNote
	cn.ID = "NC 2026/001"
	cn.TypeCode = "381"
	cn.DueDate = ""
	cn.ProjectReferenceID = ""
	cn.PaymentMeans[0].PaymentDueDate = "2026-07-15"
	return cn
}

func TestCreditNoteAndAdversarialRegressions(t *testing.T) {
	// B1: CreditNote with all optional fields round-trips cleanly and rejects DueDate/ProjectReference.
	cn := fullOptionalCreditNote()
	if probs := ciuspt.CheckWithOptions(cn, ciuspt.CheckOptions{StrictFEAP: true}); len(probs) > 0 {
		t.Fatalf("fullOptionalCreditNote failed strict check: %v", probs)
	}
	var cnBuf bytes.Buffer
	if err := ciuspt.Write(&cnBuf, cn); err != nil {
		t.Fatalf("Write CreditNote failed: %v", err)
	}
	cnXML := cnBuf.String()
	// TaxPointDate must appear before CreditNoteTypeCode; OriginatorDocumentReference after AdditionalDocumentReference.
	if strings.Index(cnXML, "<cbc:TaxPointDate>") > strings.Index(cnXML, "<cbc:CreditNoteTypeCode>") {
		t.Fatalf("CreditNote element order wrong: TaxPointDate after CreditNoteTypeCode")
	}
	if strings.Index(cnXML, "<cac:AdditionalDocumentReference>") > strings.Index(cnXML, "<cac:OriginatorDocumentReference>") {
		t.Fatalf("CreditNote element order wrong: OriginatorDocumentReference before AdditionalDocumentReference")
	}
	cnGot, err := ciuspt.Read(strings.NewReader(cnXML))
	if err != nil {
		t.Fatalf("Read CreditNote failed: %v", err)
	}
	if probs := ciuspt.CheckWithOptions(cnGot, ciuspt.CheckOptions{StrictFEAP: true}); len(probs) > 0 {
		t.Fatalf("round-tripped CreditNote failed check: %v", probs)
	}

	cnBad := fullOptionalCreditNote()
	cnBad.DueDate = "2026-07-15"
	cnBad.ProjectReferenceID = "P1"
	cnBadProbs := ciuspt.Check(cnBad)
	for _, want := range []string{"CIUSPT-XSD-CN-DUEDATE", "CIUSPT-XSD-CN-PROJECTREF"} {
		if !hasRule(cnBadProbs, want) {
			t.Fatalf("expected %s on invalid CreditNote, got %v", want, cnBadProbs)
		}
	}

	// SF1: XSD-invalid XML mutations (root AND nested) must be rejected by Read().
	var invBuf bytes.Buffer
	if err := ciuspt.Write(&invBuf, sampleInvoice()); err != nil {
		t.Fatal(err)
	}
	baseXML := invBuf.String()

	if _, err := ciuspt.Read(strings.NewReader(strings.Replace(baseXML, "</Invoice>", "<cbc:UnknownJunk>x</cbc:UnknownJunk></Invoice>", 1))); err == nil {
		t.Fatal("expected unknown child element to be rejected")
	}
	if _, err := ciuspt.Read(strings.NewReader(strings.Replace(baseXML, "<cbc:ID>FT 2026/001</cbc:ID>", "<cbc:ID>FT 2026/001</cbc:ID><cbc:ID>DUP</cbc:ID>", 1))); err == nil {
		t.Fatal("expected duplicate cbc:ID to be rejected")
	}
	// Nested duplicate, unknown, and missing required element mutations.
	if _, err := ciuspt.Read(strings.NewReader(strings.Replace(baseXML, "<cbc:StreetName>Rua do Comércio, 10</cbc:StreetName>", "<cbc:StreetName>Rua do Comércio, 10</cbc:StreetName><cbc:StreetName>Dup</cbc:StreetName>", 1))); err == nil {
		t.Fatal("expected nested duplicate cbc:StreetName to be rejected")
	}
	if _, err := ciuspt.Read(strings.NewReader(strings.Replace(baseXML, "</cac:PostalAddress>", "<cbc:Bogus>x</cbc:Bogus></cac:PostalAddress>", 1))); err == nil {
		t.Fatal("expected nested unknown element inside PostalAddress to be rejected")
	}
	if _, err := ciuspt.Read(strings.NewReader(strings.Replace(baseXML, "<cac:TaxScheme><cbc:ID>VAT</cbc:ID></cac:TaxScheme>", "", 1))); err == nil {
		// Try pretty-printed form if compact didn't match.
		if idx := strings.Index(baseXML, "<cac:TaxScheme>"); idx > 0 {
			end := strings.Index(baseXML[idx:], "</cac:TaxScheme>") + len("</cac:TaxScheme>")
			withoutScheme := baseXML[:idx] + baseXML[idx+end:]
			if _, err2 := ciuspt.Read(strings.NewReader(withoutScheme)); err2 == nil {
				t.Fatal("expected nested missing required cac:TaxScheme to be rejected")
			}
		}
	}
	// Attribute flood protection.
	var attrFlood strings.Builder
	attrFlood.WriteString(`<Invoice xmlns="urn:oasis:names:specification:ubl:schema:xsd:Invoice-2" xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"><cbc:Note`)
	for i := 0; i < 100; i++ {
		attrFlood.WriteString(` a` + string(rune('a'+i%26)) + string(rune('0'+i/26)) + `=""`)
	}
	attrFlood.WriteString(`/></Invoice>`)
	if _, err := ciuspt.Read(strings.NewReader(attrFlood.String())); err == nil {
		t.Fatal("expected attribute flood to be rejected")
	}

	reordered := strings.Replace(baseXML, "<cbc:ID>FT 2026/001</cbc:ID><cbc:IssueDate>2026-06-15</cbc:IssueDate>", "<cbc:IssueDate>2026-06-15</cbc:IssueDate><cbc:ID>FT 2026/001</cbc:ID>", 1)
	if reordered == baseXML {
		// Pretty-printed with newline/indent
		reordered = strings.Replace(baseXML, "<cbc:ID>FT 2026/001</cbc:ID>\n  <cbc:IssueDate>2026-06-15</cbc:IssueDate>", "<cbc:IssueDate>2026-06-15</cbc:IssueDate>\n  <cbc:ID>FT 2026/001</cbc:ID>", 1)
	}
	if reordered == baseXML {
		t.Fatal("failed to construct reordered XML")
	}
	if _, err := ciuspt.Read(strings.NewReader(reordered)); err == nil {
		t.Fatal("expected out-of-order cbc:IssueDate before cbc:ID to be rejected")
	}

	// SF2: Strict decimal/percent/quantity formats with no whitespace trimming.
	badFmt := sampleInvoice()
	badFmt.LegalMonetaryTotal.PayableAmount.Value = " 1430.00 "
	badFmt.TaxTotals[0].Subtotals[0].TaxCategory.Percent = "23"
	badFmt.Lines[0].Quantity = "10.12345"
	badFmt.Lines[0].Price.PriceAmount.Value = "+100.00"
	probs := ciuspt.Check(badFmt)
	if len(probs) < 4 {
		t.Fatalf("expected >=4 strict format problems, got %v", probs)
	}

	// Rule ID accuracy: BR-07, BR-CIUS-PT-21/22/23 on Deliver-to BG-15, BR-CIUS-PT-66 when Delivery missing,
	// and Buyer street/city/postalZone optional (not flagged as BR-CIUS-PT-21..23).
	buyerOptional := sampleInvoice()
	buyerOptional.Customer.PostalAddress.StreetName = ""
	buyerOptional.Customer.PostalAddress.CityName = ""
	buyerOptional.Customer.PostalAddress.PostalZone = ""
	if p := ciuspt.Check(buyerOptional); len(p) > 0 {
		t.Fatalf("Buyer without optional street/city/postalZone should pass Check, got %v", p)
	}

	noDeliv := sampleInvoice()
	noDeliv.Delivery = nil
	if p := ciuspt.Check(noDeliv); !hasRule(p, "BR-CIUS-PT-66") {
		t.Fatalf("missing Delivery expected BR-CIUS-PT-66, got %v", p)
	}

	badParty := sampleInvoice()
	badParty.Supplier.EndpointSchemeID = ""
	badParty.Customer.RegistrationName = ""
	badParty.Customer.EndpointSchemeID = ""
	badParty.Customer.Contact = &ciuspt.Contact{}
	badParty.Delivery.Address.StreetName = ""
	badParty.Delivery.Address.CityName = ""
	badParty.Delivery.Address.PostalZone = ""
	partyProbs := ciuspt.Check(badParty)
	for _, want := range []string{"BR-62", "BR-07", "BR-63", "BR-CIUS-PT-21", "BR-CIUS-PT-22", "BR-CIUS-PT-23", "BR-CIUS-PT-40"} {
		if !hasRule(partyProbs, want) {
			t.Fatalf("expected rule %s, got %v", want, partyProbs)
		}
	}

	// SF5 + R2-SF2: SendDocument must reject unexpected HTTP 200 JSON (null Data, unexpected shape, string IsValid).
	for _, badBody := range []string{
		`{"IsValid":true,"Data":null,"Errors":[]}`,
		`{"unexpected":"shape"}`,
		`{"IsValid":"false","Data":"5879EE64-01C3-4E16-BF48-427CD8950492"}`,
		`""`,
	} {
		oddSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/Account/token" {
				_, _ = w.Write([]byte(`{"IsValid":true,"Data":"tok-odd"}`))
				return
			}
			_, _ = w.Write([]byte(badBody))
		}))
		oc, err := ciuspt.NewClient(ciuspt.ClientConfig{Environment: ciuspt.EnvPreProd, BaseURL: oddSrv.URL, Username: "u", Password: "p"})
		if err != nil {
			oddSrv.Close()
			t.Fatal(err)
		}
		if _, err := oc.SendDocument(context.Background(), ciuspt.KindInvoice, []byte("<Invoice/>"), true); err == nil {
			oddSrv.Close()
			t.Fatalf("SendDocument accepted unexpected 200 JSON %s as RequestId", badBody)
		}
		oddSrv.Close()
	}

	// SF5: HTTP 200 with IsValid:false must fail instead of returning empty/nil.
	badFEAP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"IsValid":false,"ResultCode":500,"ResultMessage":"upstream failure"}`))
	}))
	defer badFEAP.Close()
	c, err := ciuspt.NewClient(ciuspt.ClientConfig{
		Environment: ciuspt.EnvPreProd,
		BaseURL:     badFEAP.URL,
		MessagesURL: badFEAP.URL,
		Username:    "u",
		Password:    "p",
		BasicUser:   "bu",
		BasicPass:   "bp",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListQueuedMessages(context.Background(), "PT599999993", ""); err == nil {
		t.Fatal("expected ListQueuedMessages to fail on HTTP 200 IsValid:false")
	}
	if _, err := c.GetMessageData(context.Background(), "PT599999993", "FEAP_PT", "m1"); err == nil {
		t.Fatal("expected GetMessageData to fail on HTTP 200 IsValid:false")
	}
	if err := c.MarkMessageProcessed(context.Background(), "FEAP_PT", "PT599999993", "m1"); err == nil {
		t.Fatal("expected MarkMessageProcessed to fail on HTTP 200 IsValid:false")
	}

	// SF6: LineResponse inside DocumentResponse must not overwrite document-level ResponseCode.
	statusWithLine := []byte(`<?xml version="1.0" encoding="UTF-8"?><DocumentStatus xmlns="urn:oasis:names:specification:ubl:schema:xsd:DocumentStatus-2" xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2" xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"><cac:DocumentResponse><cac:Response><cbc:ResponseCode>11</cbc:ResponseCode><cbc:Description>Aceite</cbc:Description></cac:Response><cac:DocumentReference><cbc:ID>FT 2026/001</cbc:ID></cac:DocumentReference><cac:LineResponse><cac:Response><cbc:ResponseCode>99</cbc:ResponseCode><cbc:Description>Line note</cbc:Description></cac:Response></cac:LineResponse></cac:DocumentResponse></DocumentStatus>`)
	st, ok := ciuspt.ParseDocumentStatus(statusWithLine)
	if !ok {
		t.Fatal("ParseDocumentStatus returned false")
	}
	if st.ResponseCode != "11" || st.Description != "Aceite" || st.DocumentID != "FT 2026/001" {
		t.Fatalf("LineResponse clobbered DocumentResponse: %+v", st)
	}

	// SF11: Huge flood of unknown elements rejected early without full tree allocation; encoding="utf8" & MaxInt64 safe.
	flood := "<Invoice xmlns=\"urn:oasis:names:specification:ubl:schema:xsd:Invoice-2\">" + strings.Repeat("<a/>", 200000) + "</Invoice>"
	if _, err := ciuspt.Read(strings.NewReader(flood)); err == nil {
		t.Fatal("expected element flood to fail")
	}
	utf8XML := strings.Replace(baseXML, `encoding="UTF-8"`, `encoding="utf8"`, 1)
	if _, err := ciuspt.ReadMax(strings.NewReader(utf8XML), math.MaxInt64); err != nil {
		t.Fatalf("ReadMax with encoding=utf8 and MaxInt64 failed: %v", err)
	}
}

func TestTheSchema(t *testing.T) {
	xsdDir := os.Getenv("UBL_XSD_DIR")
	if xsdDir == "" {
		t.Skip("set UBL_XSD_DIR to the OASIS UBL 2.1 xsd/maindoc directory to run xmllint validation")
	}
	xmllint, err := exec.LookPath("xmllint")
	if err != nil {
		t.Skip("xmllint not installed")
	}
	invXSD := filepath.Join(xsdDir, "UBL-Invoice-2.1.xsd")
	cnXSD := filepath.Join(xsdDir, "UBL-CreditNote-2.1.xsd")

	validateXSD := func(name, xsd string, raw []byte) {
		t.Helper()
		tmp := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(xmllint, "--noout", "--nonet", "--schema", xsd, tmp).CombinedOutput()
		if err != nil {
			t.Fatalf("xmllint failed for %s: %v\n%s", name, err, out)
		}
	}

	var invBuf bytes.Buffer
	if err := ciuspt.Write(&invBuf, fullOptionalInvoice()); err != nil {
		t.Fatal(err)
	}
	validateXSD("full-invoice.xml", invXSD, invBuf.Bytes())

	var cnBuf bytes.Buffer
	if err := ciuspt.Write(&cnBuf, fullOptionalCreditNote()); err != nil {
		t.Fatal(err)
	}
	validateXSD("full-creditnote.xml", cnXSD, cnBuf.Bytes())

	if exDir := os.Getenv("CIUSPT_EXAMPLES_DIR"); exDir != "" {
		files, err := filepath.Glob(filepath.Join(exDir, "*.xml"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no XML files in %s", exDir)
		}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := ciuspt.Read(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("%s: Read failed: %v", filepath.Base(f), err)
			}
			var out bytes.Buffer
			if err := ciuspt.Write(&out, doc); err != nil {
				t.Fatalf("%s: Write failed: %v", filepath.Base(f), err)
			}
			xsd := invXSD
			if doc.Kind == ciuspt.KindCreditNote {
				xsd = cnXSD
			}
			validateXSD("rt-"+filepath.Base(f), xsd, out.Bytes())
		}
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
