package ciuspt

import "strings"

// TaxBreakdownRow summarizes one VAT/tax rate bucket in a CIUS-PT document.
type TaxBreakdownRow struct {
	Category            string `json:"category"`
	TaxScheme           string `json:"taxScheme"`
	Percent             string `json:"percent"`
	TaxableAmount       string `json:"taxableAmount"`
	TaxAmount           string `json:"taxAmount"`
	ExemptionReasonCode string `json:"exemptionReasonCode,omitempty"`
}

// Summary provides a concise overview of a CIUS-PT 2.1.1 document for humans and MCP tools.
type Summary struct {
	Valid               bool              `json:"valid"`
	Kind                Kind              `json:"kind"`
	TypeCode            string            `json:"typeCode"`
	ID                  string            `json:"id"`
	IssueDate           string            `json:"issueDate"`
	DueDate             string            `json:"dueDate,omitempty"`
	Currency            string            `json:"currency"`
	SupplierName        string            `json:"supplierName"`
	SupplierVAT         string            `json:"supplierVat"`
	CustomerName        string            `json:"customerName"`
	CustomerVAT         string            `json:"customerVat"`
	Compromisso         string            `json:"compromisso,omitempty"`
	Cabimento           string            `json:"cabimento,omitempty"`
	ContractReference   string            `json:"contractReference,omitempty"`
	OrderReference      string            `json:"orderReference,omitempty"`
	ATCertifiedProgram  string            `json:"atCertifiedProgram,omitempty"`
	ATHashCode          string            `json:"atHashCode,omitempty"`
	LineCount           int               `json:"lineCount"`
	AttachmentCount     int               `json:"attachmentCount"`
	LineExtensionAmount string            `json:"lineExtensionAmount"`
	TaxExclusiveAmount  string            `json:"taxExclusiveAmount"`
	TaxAmount           string            `json:"taxAmount"`
	TaxInclusiveAmount  string            `json:"taxInclusiveAmount"`
	PayableAmount       string            `json:"payableAmount"`
	TaxBreakdown        []TaxBreakdownRow `json:"taxBreakdown"`
}

// Summarize extracts key fiscal, public-procurement, and monetary totals from doc.
func Summarize(doc *Document) Summary {
	if doc == nil {
		return Summary{TaxBreakdown: []TaxBreakdownRow{}}
	}
	sum := Summary{
		Valid:               len(Check(doc)) == 0,
		Kind:                doc.Kind,
		TypeCode:            doc.TypeCode,
		ID:                  doc.ID,
		IssueDate:           doc.IssueDate,
		DueDate:             doc.DueDate,
		Currency:            doc.DocumentCurrencyCode,
		SupplierName:        doc.Supplier.RegistrationName,
		SupplierVAT:         doc.Supplier.VATID,
		CustomerName:        doc.Customer.RegistrationName,
		CustomerVAT:         doc.Customer.VATID,
		Compromisso:         doc.AccountingCost,
		ContractReference:   doc.ContractDocumentReferenceID,
		LineCount:           len(doc.Lines),
		LineExtensionAmount: doc.LegalMonetaryTotal.LineExtensionAmount.Value,
		TaxExclusiveAmount:  doc.LegalMonetaryTotal.TaxExclusiveAmount.Value,
		TaxInclusiveAmount:  doc.LegalMonetaryTotal.TaxInclusiveAmount.Value,
		PayableAmount:       doc.LegalMonetaryTotal.PayableAmount.Value,
		TaxBreakdown:        []TaxBreakdownRow{},
	}
	if doc.OrderReference != nil {
		sum.OrderReference = doc.OrderReference.ID
	}
	for _, ar := range doc.AdditionalDocumentReferences {
		if ar.Attachment != nil {
			sum.AttachmentCount++
		}
	}
	for _, note := range doc.Notes {
		t := strings.TrimSpace(note)
		if v, ok := extractTaggedNote(t, "#NUMBER@ATCERTIFIEDPROGRAM#"); ok {
			sum.ATCertifiedProgram = v
		}
		if v, ok := extractTaggedNote(t, "#HASHCODE@ATCERTIFIEDPROGRAM#"); ok {
			sum.ATHashCode = v
		}
		if strings.HasPrefix(t, "#ADDITIONALPROPERTY#CABIMENTO#") && strings.HasSuffix(t, "#") {
			inner := strings.TrimPrefix(t, "#ADDITIONALPROPERTY#CABIMENTO#")
			sum.Cabimento = strings.TrimSuffix(inner, "#")
		}
	}
	if len(doc.TaxTotals) > 0 {
		sum.TaxAmount = doc.TaxTotals[0].TaxAmount.Value
		for _, sub := range doc.TaxTotals[0].Subtotals {
			sum.TaxBreakdown = append(sum.TaxBreakdown, TaxBreakdownRow{
				Category:            sub.TaxCategory.ID,
				TaxScheme:           sub.TaxCategory.TaxSchemeID,
				Percent:             sub.TaxCategory.Percent,
				TaxableAmount:       sub.TaxableAmount.Value,
				TaxAmount:           sub.TaxAmount.Value,
				ExemptionReasonCode: sub.TaxCategory.ExemptionReasonCode,
			})
		}
	}
	return sum
}

func extractTaggedNote(note, prefix string) (string, bool) {
	if !strings.HasPrefix(note, prefix) || !strings.HasSuffix(note, "#") {
		return "", false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(note, prefix), "#")
	return inner, inner != ""
}
