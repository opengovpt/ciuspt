package ciuspt

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

// CheckOptions controls optional FE-AP Section 5 portal quality checks beyond core Schematron rules.
type CheckOptions struct {
	// StrictFEAP enables FE-AP Guide v1.6.0 Section 5 rules: BR-CIUS-PT-67 (valid PDF bytes),
	// BR-CIUS-PT-68 (valid contact email), BR-CIUS-PT-69 (DueDate mandatory), BR-CIUS-PT-72 (IBAN mod-97),
	// and Portuguese mod-11 NIF check-digit verification on PT-prefixed VAT IDs.
	StrictFEAP bool
}

var (
	validInvoiceTypes = map[string]bool{
		"380": true, "383": true, "386": true, "389": true,
		"FT": true, "FS": true, "FR": true, "ND": true,
		"RP": true, "RE": true, "CS": true, "LD": true, "RA": true,
	}
	validCreditNoteTypes = map[string]bool{"381": true, "NC": true}
	validTaxCategories   = map[string]bool{
		"AA": true, "S": true, "E": true, "RED": true, "INT": true, "NOR": true,
		"ISE": true, "OUT": true, "NA": true, "Z": true, "AE": true, "IC": true,
		"G": true, "O": true,
	}
	validAttachmentMimes = map[string]bool{
		"text/plain": true, "image/png": true, "image/jpeg": true, "application/pdf": true,
		"application/msword": true,
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true,
		"application/vnd.ms-excel": true,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": true,
		"application/xml": true, "text/xml": true, "text/csv": true,
	}
)

// ValidateNIF checks whether s is a valid 9-digit Portuguese NIF/NIPC (mod-11 check digit).
func ValidateNIF(s string) bool {
	if len(s) != 9 {
		return false
	}
	var d [9]int
	for i := 0; i < 9; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		d[i] = int(s[i] - '0')
	}
	switch d[0] {
	case 1, 2, 3, 5, 6, 8:
	case 4:
		if d[1] != 5 {
			return false
		}
	case 7:
		switch d[1] {
		case 0, 1, 2, 4, 5, 7, 8, 9:
		default:
			return false
		}
	case 9:
		switch d[1] {
		case 0, 1, 8, 9:
		default:
			return false
		}
	default:
		return false
	}
	sum := 0
	for i := 0; i < 8; i++ {
		sum += d[i] * (9 - i)
	}
	rem := sum % 11
	check := 0
	if rem >= 2 {
		check = 11 - rem
	}
	return d[8] == check
}

// ValidateIBAN verifies an ISO 13616 IBAN (ignoring spaces) using the mod-97 algorithm (BR-CIUS-PT-72).
func ValidateIBAN(raw string) bool {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if len(s) < 15 || len(s) > 34 {
		return false
	}
	if s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' || s[2] < '0' || s[2] > '9' || s[3] < '0' || s[3] > '9' {
		return false
	}
	if strings.HasPrefix(s, "PT") && len(s) != 25 {
		return false
	}
	rearranged := s[4:] + s[:4]
	rem := 0
	for i := 0; i < len(rearranged); i++ {
		c := rearranged[i]
		switch {
		case c >= '0' && c <= '9':
			rem = (rem*10 + int(c-'0')) % 97
		case c >= 'A' && c <= 'Z':
			v := int(c-'A') + 10
			rem = (rem*100 + v) % 97
		default:
			return false
		}
	}
	return rem == 1
}

// ValidateEmail checks basic syntax for FE-AP BR-CIUS-PT-68.
func ValidateEmail(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at >= len(s)-1 {
		return false
	}
	domain := s[at+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

// Check validates doc against core CIUS-PT 2.1.1 / EN 16931 rules (at most DefaultMaxProblems returned).
func Check(doc *Document) Problems {
	return CheckWithOptions(doc, CheckOptions{})
}

// CheckWithOptions validates doc against core CIUS-PT 2.1.1 rules and optional FE-AP Section 5 checks.
func CheckWithOptions(doc *Document, opts CheckOptions) Problems {
	ps, _ := CheckLimit(doc, opts, DefaultMaxProblems)
	return ps
}

// CheckLimit validates doc and returns up to maxProblems violations together with the total count.
func CheckLimit(doc *Document, opts CheckOptions, maxProblems int) (Problems, int) {
	if maxProblems <= 0 {
		maxProblems = DefaultMaxProblems
	}
	var ps Problems
	total := 0
	if doc == nil {
		return Problems{{Field: "document", Message: "document is nil"}}, 1
	}
	add := func(rule, field, msg string) {
		total++
		if len(ps) < maxProblems {
			ps = append(ps, Problem{Rule: rule, Field: field, Message: msg})
		}
	}

	if doc.Kind != KindInvoice && doc.Kind != KindCreditNote {
		add("BR-04", "kind", `must be "INVOICE" or "CREDIT_NOTE"`)
	}
	if !strings.HasPrefix(doc.CustomizationID, CustomizationPrefix) || len(doc.CustomizationID) <= len(CustomizationPrefix) || len(doc.CustomizationID) > len(CustomizationPrefix)+10 {
		add("DT-CIUS-PT-022", "customizationId", "must start with "+CustomizationPrefix+" followed by a 1-10 character version")
	}
	checkText(add, "DT-CIUS-PT-001", "id", doc.ID, 1, 50)
	if err := checkDate(doc.IssueDate); err != nil {
		add("DT-CIUS-PT-002", "issueDate", err.Error())
	}
	if doc.DueDate != "" {
		if err := checkDate(doc.DueDate); err != nil {
			add("DT-CIUS-PT-008", "dueDate", err.Error())
		}
	}
	if doc.TaxPointDate != "" {
		if err := checkDate(doc.TaxPointDate); err != nil {
			add("DT-CIUS-PT-006", "taxPointDate", err.Error())
		}
		if doc.InvoicePeriod != nil && doc.InvoicePeriod.DescriptionCode != "" {
			add("BR-CO-03", "taxPointDate", "cannot be used together with invoicePeriod.descriptionCode")
		}
	}

	if doc.Kind == KindCreditNote {
		if !validCreditNoteTypes[doc.TypeCode] {
			add("DT-CIUS-PT-003", "typeCode", "credit note typeCode must be 381 or NC")
		}
		if len(doc.BillingReferences) == 0 {
			add("BR-CIUS-PT-25", "billingReferences", "credit notes must reference at least one preceding invoice")
		}
		if doc.DueDate != "" {
			add("CIUSPT-XSD-CN-DUEDATE", "dueDate", "UBL 2.1 CreditNote does not allow cbc:DueDate; use paymentMeans[].paymentDueDate or paymentTermsNote")
		}
		if doc.ProjectReferenceID != "" {
			add("CIUSPT-XSD-CN-PROJECTREF", "projectReferenceId", "UBL 2.1 CreditNote does not allow cac:ProjectReference")
		}
	} else {
		if !validInvoiceTypes[doc.TypeCode] {
			add("DT-CIUS-PT-003", "typeCode", "invoice typeCode must be one of 380, 383, 386, 389, FT, FS, FR, ND, RP, RE, CS, LD, RA")
		}
		if (doc.TypeCode == "383" || doc.TypeCode == "ND") && len(doc.BillingReferences) == 0 {
			add("BR-CIUS-PT-65", "billingReferences", "debit notes (383/ND) must reference at least one preceding invoice")
		}
	}

	if !isISO4217(doc.DocumentCurrencyCode) {
		add("DT-CIUS-PT-151", "documentCurrencyCode", "must be a 3-letter ISO 4217 currency code (e.g. EUR)")
	}
	if doc.TaxCurrencyCode != "" && !isISO4217(doc.TaxCurrencyCode) {
		add("DT-CIUS-PT-152", "taxCurrencyCode", "must be a 3-letter ISO 4217 currency code")
	}

	// Validate structured CIUS-PT Notes (AT certification pair, currency rate pair, lengths).
	var hasSrcCur, hasCalcRate, hasATNum, hasATHash, hasATDesc bool
	for i, note := range doc.Notes {
		f := fmt.Sprintf("notes[%d]", i)
		checkText(add, "DT-CIUS-PT-020", f, note, 1, 500)
		trimmed := strings.TrimSpace(note)
		switch {
		case strings.HasPrefix(trimmed, "#SOURCECURRENCYCODE#"):
			hasSrcCur = true
		case strings.HasPrefix(trimmed, "#CALCULATIONRATE#"):
			hasCalcRate = true
		case strings.HasPrefix(trimmed, "#NUMBER@ATCERTIFIEDPROGRAM#"):
			hasATNum = true
		case strings.HasPrefix(trimmed, "#HASHCODE@ATCERTIFIEDPROGRAM#"):
			hasATHash = true
		case strings.HasPrefix(trimmed, "#DESCRIPTION@ATCERTIFIEDPROGRAM#"):
			hasATDesc = true
		}
	}
	if hasSrcCur != hasCalcRate {
		add("DT-CIUS-PT-020_2.3", "notes", "#SOURCECURRENCYCODE# and #CALCULATIONRATE# must appear together")
	}
	if (hasATNum || hasATHash || hasATDesc) && (!hasATNum || !hasATHash) {
		add("DT-CIUS-PT-020_6.3", "notes", "#NUMBER@ATCERTIFIEDPROGRAM# and #HASHCODE@ATCERTIFIEDPROGRAM# must appear together")
	}

	if doc.InvoicePeriod != nil {
		checkPeriod(add, "invoicePeriod", doc.InvoicePeriod)
	}
	for i, br := range doc.BillingReferences {
		if strings.TrimSpace(br.ID) == "" {
			add("BR-55", fmt.Sprintf("billingReferences[%d].id", i), "preceding invoice ID is required")
		}
		if br.IssueDate != "" {
			if err := checkDate(br.IssueDate); err != nil {
				add("DT-CIUS-PT-024", fmt.Sprintf("billingReferences[%d].issueDate", i), err.Error())
			}
		}
	}

	// Validate attachments (DT-CIUS-PT-111..113, BR-CIUS-PT-30, BR-CIUS-PT-67).
	for i, ar := range doc.AdditionalDocumentReferences {
		pf := fmt.Sprintf("additionalDocumentReferences[%d]", i)
		checkText(add, "DT-CIUS-PT-017.1", pf+".id", ar.ID, 1, 50)
		if ar.Attachment != nil {
			if ar.Attachment.EmbeddedBase64 == "" && ar.Attachment.ExternalURI == "" {
				add("BR-CIUS-PT-30", pf+".attachment", "attachment must contain embeddedBase64 or externalUri")
			}
			if ar.Attachment.EmbeddedBase64 != "" {
				if !validAttachmentMimes[ar.Attachment.MimeCode] {
					add("DT-CIUS-PT-112", pf+".attachment.mimeCode", "unsupported attachment MIME type")
				}
				checkText(add, "DT-CIUS-PT-113", pf+".attachment.filename", ar.Attachment.Filename, 1, 50)
				if float64(len(ar.Attachment.EmbeddedBase64))*0.75/1024.0 >= 5000 {
					add("DT-CIUS-PT-111.2", pf+".attachment.embeddedBase64", "attachment exceeds 5 MiB CIUS-PT limit")
				}
				if opts.StrictFEAP {
					decoded, err := base64.StdEncoding.DecodeString(ar.Attachment.EmbeddedBase64)
					if err != nil {
						add("BR-CIUS-PT-67", pf+".attachment.embeddedBase64", "attachment is not valid base64")
					} else if ar.Attachment.MimeCode == "application/pdf" && !bytes.HasPrefix(decoded, []byte("%PDF-")) {
						add("BR-CIUS-PT-67", pf+".attachment.embeddedBase64", "PDF attachment must start with %PDF- header")
					}
				}
			}
		}
	}

	// Supplier & Customer parties, plus Deliver-to address (BG-15: BR-CIUS-PT-66, BR-CIUS-PT-21..23, BR-57).
	checkParty(add, "supplier", &doc.Supplier, opts, true)
	checkParty(add, "customer", &doc.Customer, opts, false)
	if doc.Delivery == nil || doc.Delivery.Address == nil {
		add("BR-CIUS-PT-66", "delivery.address", "at least one Deliver-to address (BG-15) is required in CIUS-PT 2.1.1")
	} else {
		if doc.Delivery.ActualDeliveryDate != "" {
			if err := checkDate(doc.Delivery.ActualDeliveryDate); err != nil {
				add("DT-CIUS-PT-069", "delivery.actualDeliveryDate", err.Error())
			}
		}
		addr := doc.Delivery.Address
		checkText(add, "BR-CIUS-PT-21", "delivery.address.streetName", addr.StreetName, 1, 200)
		checkText(add, "BR-CIUS-PT-22", "delivery.address.cityName", addr.CityName, 1, 200)
		checkText(add, "BR-CIUS-PT-23", "delivery.address.postalZone", addr.PostalZone, 1, 200)
		if !isISO3166(addr.CountryCode) {
			add("BR-57", "delivery.address.countryCode", "must be a 2-letter ISO 3166-1 country code (e.g. PT)")
		}
	}

	// PaymentMeans checks (BR-49, BR-61, BR-CIUS-PT-72).
	hasPaymentDue := doc.DueDate != "" || doc.PaymentTermsNote != ""
	for i, pm := range doc.PaymentMeans {
		pf := fmt.Sprintf("paymentMeans[%d]", i)
		if strings.TrimSpace(pm.Code) == "" {
			add("BR-49", pf+".code", "payment means code is required")
		}
		if pm.PaymentDueDate != "" {
			if err := checkDate(pm.PaymentDueDate); err != nil {
				add("DT-CIUS-PT-008", pf+".paymentDueDate", err.Error())
			} else {
				hasPaymentDue = true
			}
		}
		if (pm.Code == "30" || pm.Code == "58") && (pm.PayeeFinancialAccount == nil || strings.TrimSpace(pm.PayeeFinancialAccount.ID) == "") {
			add("BR-61", pf+".payeeFinancialAccount.id", "IBAN / financial account ID is required for credit transfers (30/58)")
		}
		if opts.StrictFEAP && pm.PayeeFinancialAccount != nil && pm.PayeeFinancialAccount.ID != "" {
			if !ValidateIBAN(pm.PayeeFinancialAccount.ID) {
				add("BR-CIUS-PT-72", pf+".payeeFinancialAccount.id", "invalid IBAN check digits")
			}
		}
	}

	// Document-level allowances & charges.
	docCur := doc.DocumentCurrencyCode
	taxCur := docCur
	if doc.TaxCurrencyCode != "" {
		taxCur = doc.TaxCurrencyCode
	}
	sumDocAllow := new(big.Rat)
	sumDocCharge := new(big.Rat)
	hasDocAllow := false
	hasDocCharge := false
	for i, ac := range doc.AllowanceCharges {
		pf := fmt.Sprintf("allowanceCharges[%d]", i)
		amt, ok := checkAmount(add, "DT-CIUS-PT-088", pf+".amount", ac.Amount, docCur, false, 2, 2)
		if ac.Reason == "" && ac.ReasonCode == "" {
			rule := "BR-33"
			if ac.ChargeIndicator {
				rule = "BR-38"
			}
			add(rule, pf+".reason", "allowance/charge reason or reasonCode is required")
		}
		if ac.TaxCategory == nil || !validTaxCategories[ac.TaxCategory.ID] {
			rule := "BR-32"
			if ac.ChargeIndicator {
				rule = "BR-37"
			}
			add(rule, pf+".taxCategory.id", "valid tax category is required on document allowance/charge")
		} else {
			if ac.TaxCategory.TaxSchemeID == "" {
				rule := "BR-CIUS-PT-19"
				if ac.ChargeIndicator {
					rule = "BR-CIUS-PT-20"
				}
				add(rule, pf+".taxCategory.taxSchemeId", "tax scheme ID is required")
			}
			if ac.TaxCategory.Percent == "" && opts.StrictFEAP {
				rule := "BR-CIUS-PT-70"
				if ac.ChargeIndicator {
					rule = "BR-CIUS-PT-71"
				}
				add(rule, pf+".taxCategory.percent", "tax percentage is required on document allowance/charge")
			}
		}
		if ok {
			if ac.ChargeIndicator {
				hasDocCharge = true
				sumDocCharge.Add(sumDocCharge, amt)
			} else {
				hasDocAllow = true
				sumDocAllow.Add(sumDocAllow, amt)
			}
		}
	}

	// Lines validation + exact rational summation.
	if len(doc.Lines) == 0 {
		add("BR-16", "lines", "document must have at least one line")
	}
	seenLineIDs := make(map[string]int, len(doc.Lines))
	sumLineExt := new(big.Rat)
	lineExemptCodes := map[string]bool{}
	for i, ln := range doc.Lines {
		pf := fmt.Sprintf("lines[%d]", i)
		checkText(add, "DT-CIUS-PT-114.1", pf+".id", ln.ID, 1, 50)
		if ln.ID != "" {
			if prev, dup := seenLineIDs[ln.ID]; dup {
				add("DT-CIUS-PT-114.2", pf+".id", fmt.Sprintf("duplicate line ID (first seen at lines[%d])", prev))
			} else {
				seenLineIDs[ln.ID] = i
			}
		}
		qty, qtyOK := checkDecimalField(add, "DT-CIUS-PT-117.1", pf+".quantity", ln.Quantity, true, 2, 3)
		if strings.TrimSpace(ln.UnitCode) == "" {
			add("BR-23", pf+".unitCode", "unitCode (UN/ECE Rec 20) is required")
		}
		ext, extOK := checkAmount(add, "DT-CIUS-PT-118", pf+".lineExtensionAmount", ln.LineExtensionAmount, docCur, true, 2, 8)
		if extOK {
			sumLineExt.Add(sumLineExt, ext)
		}
		if ln.InvoicePeriod != nil {
			checkPeriod(add, pf+".invoicePeriod", ln.InvoicePeriod)
		}

		// Line-level allowances & charges.
		lineAllow := new(big.Rat)
		lineCharge := new(big.Rat)
		for j, ac := range ln.AllowanceCharges {
			apf := fmt.Sprintf("%s.allowanceCharges[%d]", pf, j)
			amt, ok := checkAmount(add, "DT-CIUS-PT-123", apf+".amount", ac.Amount, docCur, false, 2, 2)
			if ac.Reason == "" && ac.ReasonCode == "" {
				add("BR-42", apf+".reason", "line allowance/charge reason or reasonCode is required")
			}
			if ok {
				if ac.ChargeIndicator {
					lineCharge.Add(lineCharge, amt)
				} else {
					lineAllow.Add(lineAllow, amt)
				}
			}
		}

		checkText(add, "DT-CIUS-PT-133", pf+".item.name", ln.Item.Name, 1, 200)
		if !validTaxCategories[ln.Item.TaxCategory.ID] {
			add("DT-CIUS-PT-131", pf+".item.taxCategory.id", "invalid line tax category")
		}
		if strings.TrimSpace(ln.Item.TaxCategory.TaxSchemeID) == "" {
			add("BR-CIUS-PT-09", pf+".item.taxCategory.taxSchemeId", "line tax scheme ID is required")
		}
		if ln.Item.TaxCategory.Percent != "" {
			pct, pctOK := checkPercentField(add, "DT-CIUS-PT-132", pf+".item.taxCategory.percent", ln.Item.TaxCategory.Percent)
			if pctOK {
				if isExemptCat(ln.Item.TaxCategory.ID) && pct.Sign() != 0 {
					add("BR-E-05", pf+".item.taxCategory.percent", "exempt tax category must have 0.00 percent")
				}
				if (isStandardCat(ln.Item.TaxCategory.ID) || isReducedCat(ln.Item.TaxCategory.ID)) && pct.Sign() <= 0 {
					add("BR-S-05", pf+".item.taxCategory.percent", "standard/reduced VAT category must have percent > 0")
				}
			}
		}
		if isExemptCat(ln.Item.TaxCategory.ID) {
			hasExemption := false
			for _, ap := range ln.Item.AdditionalProperties {
				name := strings.TrimSpace(ap.Name)
				val := strings.TrimSpace(ap.Value)
				if name == "#TAXEXEMPTIONREASONCODE@CLASSIFIEDTAXCATEGORY#" && val != "" {
					hasExemption = true
					lineExemptCodes[val] = true
				} else if name == "#TAXEXEMPTIONREASON@CLASSIFIEDTAXCATEGORY#" && val != "" {
					hasExemption = true
				}
			}
			if !hasExemption {
				add("BR-CIUS-PT-18", pf+".item.additionalProperties", "exempt line (E/ISE) requires #TAXEXEMPTIONREASONCODE@CLASSIFIEDTAXCATEGORY# or #TAXEXEMPTIONREASON@CLASSIFIEDTAXCATEGORY#")
			}
		}

		priceAmt, priceOK := checkAmount(add, "DT-CIUS-PT-127", pf+".price.priceAmount", ln.Price.PriceAmount, docCur, false, 2, 8)
		var baseQty *big.Rat
		if ln.Price.BaseQuantity != "" {
			bq, ok := checkDecimalField(add, "DT-CIUS-PT-130.1", pf+".price.baseQuantity", ln.Price.BaseQuantity, false, 2, 3)
			if ok {
				if bq.Sign() <= 0 {
					add("DT-CIUS-PT-177", pf+".price.baseQuantity", "baseQuantity must be > 0")
				} else {
					baseQty = bq
				}
			}
		}
		// DT-CIUS-PT-157: line net amount arithmetic check (±1.00 CIUS-PT tolerance).
		if qtyOK && priceOK && extOK {
			expected := new(big.Rat).Mul(qty, priceAmt)
			if baseQty != nil {
				expected.Quo(expected, baseQty)
			}
			expected.Add(expected, lineCharge)
			expected.Sub(expected, lineAllow)
			if !withinTolerance(expected, ext, oneUnit) {
				add("DT-CIUS-PT-157", pf+".lineExtensionAmount", fmt.Sprintf("line amount %s does not match quantity*price + charges - allowances (%s)", ln.LineExtensionAmount.Value, ratString(expected, 2)))
			}
		}
	}

	// TaxTotals validation.
	if len(doc.TaxTotals) == 0 {
		add("BR-CIUS-PT-11", "taxTotals", "at least one TaxTotal is required")
	}
	var primaryTaxTotal *big.Rat
	subtotalExemptCodes := map[string]int{}
	for i, tt := range doc.TaxTotals {
		pf := fmt.Sprintf("taxTotals[%d]", i)
		taxAmt, taxOK := checkAmount(add, "DT-CIUS-PT-098", pf+".taxAmount", tt.TaxAmount, taxCur, true, 2, 2)
		if i == 0 && taxOK {
			primaryTaxTotal = taxAmt
		}
		if i == 0 && len(tt.Subtotals) == 0 {
			add("BR-CO-18", pf+".subtotals", "at least one VAT TaxSubtotal is required")
		}
		sumSubTax := new(big.Rat)
		for j, sub := range tt.Subtotals {
			spf := fmt.Sprintf("%s.subtotals[%d]", pf, j)
			taxable, taxableOK := checkAmount(add, "DT-CIUS-PT-103", spf+".taxableAmount", sub.TaxableAmount, docCur, true, 2, 3)
			subTax, subTaxOK := checkAmount(add, "DT-CIUS-PT-104", spf+".taxAmount", sub.TaxAmount, taxCur, true, 2, 2)
			if subTaxOK {
				sumSubTax.Add(sumSubTax, subTax)
			}
			if !validTaxCategories[sub.TaxCategory.ID] {
				add("DT-CIUS-PT-105", spf+".taxCategory.id", "invalid tax subtotal category")
			}
			if strings.TrimSpace(sub.TaxCategory.TaxSchemeID) == "" {
				add("BR-CIUS-PT-08", spf+".taxCategory.taxSchemeId", "tax scheme ID is required")
			}
			if sub.TaxCategory.Percent == "" {
				add("BR-48", spf+".taxCategory.percent", "tax category percent is required")
			} else {
				pct, pctOK := checkPercentField(add, "DT-CIUS-PT-106", spf+".taxCategory.percent", sub.TaxCategory.Percent)
				if pctOK && taxableOK && subTaxOK {
					expectedTax := new(big.Rat).Mul(taxable, pct)
					expectedTax.Quo(expectedTax, hundred)
					if !withinTolerance(expectedTax, subTax, oneUnit) {
						add("DT-CIUS-PT-167", spf+".taxAmount", fmt.Sprintf("taxAmount %s does not match taxableAmount * percent / 100 (%s)", sub.TaxAmount.Value, ratString(expectedTax, 2)))
					}
				}
				if pctOK && isExemptCat(sub.TaxCategory.ID) {
					if pct.Sign() != 0 {
						add("BR-CIUS-PT-16", spf+".taxCategory.percent", "exempt VAT subtotal must have 0.00 percent")
					}
					if subTaxOK && subTax.Sign() != 0 {
						add("BR-E-09", spf+".taxAmount", "exempt VAT subtotal must have 0.00 taxAmount")
					}
					if sub.TaxCategory.ExemptionReason == "" && sub.TaxCategory.ExemptionReasonCode == "" {
						add("BR-E-10", spf+".taxCategory.exemptionReasonCode", "exempt VAT subtotal requires exemptionReason or exemptionReasonCode")
					}
					if code := strings.TrimSpace(sub.TaxCategory.ExemptionReasonCode); code != "" {
						subtotalExemptCodes[code]++
					}
				}
			}
		}
		if len(tt.Subtotals) > 0 && taxOK && !withinTolerance(sumSubTax, taxAmt, oneUnit) {
			add("DT-CIUS-PT-164", pf+".taxAmount", fmt.Sprintf("TaxTotal.taxAmount %s does not match sum of TaxSubtotal.taxAmount (%s)", tt.TaxAmount.Value, ratString(sumSubTax, 2)))
		}
	}
	for code := range lineExemptCodes {
		if subtotalExemptCodes[code] != 1 {
			add("DT-CIUS-PT-176", "taxTotals[0].subtotals", fmt.Sprintf("exempt line reason code %q must match exactly one exempt TaxSubtotal", code))
		}
	}

	// LegalMonetaryTotal reconciliation (DT-CIUS-PT-160..166).
	lmt := doc.LegalMonetaryTotal
	lmtLineExt, lmtLineOK := checkAmount(add, "DT-CIUS-PT-094", "legalMonetaryTotal.lineExtensionAmount", lmt.LineExtensionAmount, docCur, true, 2, 2)
	lmtTaxExcl, lmtTaxExclOK := checkAmount(add, "DT-CIUS-PT-097", "legalMonetaryTotal.taxExclusiveAmount", lmt.TaxExclusiveAmount, docCur, false, 2, 2)
	lmtTaxIncl, lmtTaxInclOK := checkAmount(add, "DT-CIUS-PT-099", "legalMonetaryTotal.taxInclusiveAmount", lmt.TaxInclusiveAmount, docCur, false, 2, 2)
	lmtPayable, lmtPayableOK := checkAmount(add, "DT-CIUS-PT-102", "legalMonetaryTotal.payableAmount", lmt.PayableAmount, docCur, false, 2, 2)

	if hasDocAllow && lmt.AllowanceTotalAmount == nil {
		add("BR-CIUS-PT-62", "legalMonetaryTotal.allowanceTotalAmount", "allowanceTotalAmount is required when document allowances are present")
	}
	if hasDocCharge && lmt.ChargeTotalAmount == nil {
		add("BR-CIUS-PT-63", "legalMonetaryTotal.chargeTotalAmount", "chargeTotalAmount is required when document charges are present")
	}

	var lmtAllow, lmtCharge, lmtPrepaid, lmtRounding *big.Rat
	if lmt.AllowanceTotalAmount != nil {
		if r, ok := checkAmount(add, "DT-CIUS-PT-095", "legalMonetaryTotal.allowanceTotalAmount", *lmt.AllowanceTotalAmount, docCur, false, 2, 2); ok {
			lmtAllow = r
			if !withinTolerance(sumDocAllow, r, oneUnit) {
				add("DT-CIUS-PT-161", "legalMonetaryTotal.allowanceTotalAmount", "does not match sum of document allowances")
			}
		}
	}
	if lmt.ChargeTotalAmount != nil {
		if r, ok := checkAmount(add, "DT-CIUS-PT-096", "legalMonetaryTotal.chargeTotalAmount", *lmt.ChargeTotalAmount, docCur, false, 2, 2); ok {
			lmtCharge = r
			if !withinTolerance(sumDocCharge, r, oneUnit) {
				add("DT-CIUS-PT-162", "legalMonetaryTotal.chargeTotalAmount", "does not match sum of document charges")
			}
		}
	}
	if lmt.PrepaidAmount != nil {
		if r, ok := checkAmount(add, "DT-CIUS-PT-100", "legalMonetaryTotal.prepaidAmount", *lmt.PrepaidAmount, docCur, false, 2, 2); ok {
			lmtPrepaid = r
		}
	}
	if lmt.PayableRoundingAmount != nil {
		if r, ok := checkAmount(add, "DT-CIUS-PT-101", "legalMonetaryTotal.payableRoundingAmount", *lmt.PayableRoundingAmount, docCur, true, 2, 2); ok {
			lmtRounding = r
		}
	}

	if lmtLineOK && len(doc.Lines) > 0 && !withinTolerance(sumLineExt, lmtLineExt, oneUnit) {
		add("DT-CIUS-PT-160", "legalMonetaryTotal.lineExtensionAmount", fmt.Sprintf("does not match sum of lines (%s)", ratString(sumLineExt, 2)))
	}
	if lmtTaxExclOK && len(doc.Lines) > 0 {
		expected := new(big.Rat).Set(sumLineExt)
		if lmtCharge != nil {
			expected.Add(expected, lmtCharge)
		}
		if lmtAllow != nil {
			expected.Sub(expected, lmtAllow)
		}
		if !withinTolerance(expected, lmtTaxExcl, oneUnit) {
			add("DT-CIUS-PT-163", "legalMonetaryTotal.taxExclusiveAmount", fmt.Sprintf("does not match lines + charges - allowances (%s)", ratString(expected, 2)))
		}
	}
	if lmtTaxExclOK && lmtTaxInclOK && primaryTaxTotal != nil && (doc.TaxCurrencyCode == "" || doc.TaxCurrencyCode == docCur) {
		expected := new(big.Rat).Add(lmtTaxExcl, primaryTaxTotal)
		if !withinTolerance(expected, lmtTaxIncl, oneUnit) {
			add("DT-CIUS-PT-165", "legalMonetaryTotal.taxInclusiveAmount", fmt.Sprintf("does not match taxExclusiveAmount + taxTotal (%s)", ratString(expected, 2)))
		}
	}
	if lmtTaxInclOK && lmtPayableOK {
		expected := new(big.Rat).Set(lmtTaxIncl)
		if lmtPrepaid != nil {
			expected.Sub(expected, lmtPrepaid)
		}
		if lmtRounding != nil {
			expected.Add(expected, lmtRounding)
		}
		if !withinTolerance(expected, lmtPayable, oneUnit) {
			add("DT-CIUS-PT-166", "legalMonetaryTotal.payableAmount", fmt.Sprintf("does not match taxInclusiveAmount - prepaid + rounding (%s)", ratString(expected, 2)))
		}
		if lmtPayable.Sign() > 0 && !hasPaymentDue {
			add("BR-CO-25", "dueDate", "dueDate, paymentMeans.paymentDueDate, or paymentTermsNote is required when payableAmount > 0")
		}
		if opts.StrictFEAP && doc.Kind == KindInvoice && doc.DueDate == "" && lmtPayable.Sign() > 0 {
			add("BR-CIUS-PT-69", "dueDate", "dueDate is mandatory for FE-AP invoices")
		}
	}

	return ps, total
}

func checkParty(add func(string, string, string), prefix string, p *Party, opts CheckOptions, supplier bool) {
	nameRule, countryRule := "BR-07", "BR-11"
	contactRule, endpointRule := "BR-CIUS-PT-40", "BR-63"
	if supplier {
		nameRule, countryRule = "BR-06", "BR-09"
		contactRule, endpointRule = "BR-CIUS-PT-36", "BR-62"
	}
	checkText(add, nameRule, prefix+".registrationName", p.RegistrationName, 1, 200)
	if p.EndpointID != "" && strings.TrimSpace(p.EndpointSchemeID) == "" {
		add(endpointRule, prefix+".endpointSchemeId", "electronic address (EndpointID) requires a schemeID")
	}
	if strings.TrimSpace(p.VATID) == "" {
		rule := "BR-CIUS-PT-03"
		if supplier {
			rule = "BR-CIUS-PT-01"
		}
		add(rule, prefix+".vatId", "VAT ID (CountryCode + NIF, e.g. PT599999993) is required")
	} else {
		if len(p.VATID) < 3 || !isISO3166(p.VATID[:2]) {
			add("DT-CIUS-PT-046.1", prefix+".vatId", "must be prefixed with a 2-letter ISO 3166-1 country code (e.g. PT)")
		} else if opts.StrictFEAP && strings.HasPrefix(p.VATID, "PT") && !ValidateNIF(p.VATID[2:]) {
			add("PT-NIF", prefix+".vatId", "PT VAT ID must be PT followed by a valid 9-digit Portuguese NIF")
		}
	}
	if strings.TrimSpace(p.TaxSchemeID) != "VAT" {
		rule := "BR-CIUS-PT-04"
		if supplier {
			rule = "BR-CIUS-PT-02"
		}
		add(rule, prefix+".taxSchemeId", `must be "VAT"`)
	}
	if supplier {
		checkText(add, "BR-CIUS-PT-05", prefix+".postalAddress.streetName", p.PostalAddress.StreetName, 1, 200)
		checkText(add, "BR-CIUS-PT-06", prefix+".postalAddress.cityName", p.PostalAddress.CityName, 1, 200)
		checkText(add, "BR-CIUS-PT-07", prefix+".postalAddress.postalZone", p.PostalAddress.PostalZone, 1, 200)
	} else {
		// Buyer street, city, and postal code are optional in CIUS-PT 2.1.1; when present, check format/length.
		if p.PostalAddress.StreetName != "" {
			checkText(add, "DT-CIUS-PT-048", prefix+".postalAddress.streetName", p.PostalAddress.StreetName, 1, 200)
		}
		if p.PostalAddress.CityName != "" {
			checkText(add, "DT-CIUS-PT-051", prefix+".postalAddress.cityName", p.PostalAddress.CityName, 1, 200)
		}
		if p.PostalAddress.PostalZone != "" {
			checkText(add, "DT-CIUS-PT-052", prefix+".postalAddress.postalZone", p.PostalAddress.PostalZone, 1, 200)
		}
	}
	if !isISO3166(p.PostalAddress.CountryCode) {
		add(countryRule, prefix+".postalAddress.countryCode", "must be a 2-letter ISO 3166-1 country code (e.g. PT)")
	}
	if p.Contact != nil {
		if p.Contact.Name == "" && p.Contact.Telephone == "" && p.Contact.ElectronicMail == "" {
			add(contactRule, prefix+".contact", "contact must have at least name, telephone, or electronicMail")
		}
		if opts.StrictFEAP && p.Contact.ElectronicMail != "" && !ValidateEmail(p.Contact.ElectronicMail) {
			add("BR-CIUS-PT-68", prefix+".contact.electronicMail", "invalid contact email address")
		}
	}
}

func checkPeriod(add func(string, string, string), prefix string, p *Period) {
	if p.StartDate == "" && p.EndDate == "" {
		add("BR-CO-19", prefix, "period must specify startDate or endDate")
		return
	}
	var start, end time.Time
	var okS, okE bool
	if p.StartDate != "" {
		if err := checkDate(p.StartDate); err != nil {
			add("DT-CIUS-PT-071", prefix+".startDate", err.Error())
		} else {
			start, _ = time.Parse("2006-01-02", p.StartDate)
			okS = true
		}
	}
	if p.EndDate != "" {
		if err := checkDate(p.EndDate); err != nil {
			add("DT-CIUS-PT-072", prefix+".endDate", err.Error())
		} else {
			end, _ = time.Parse("2006-01-02", p.EndDate)
			okE = true
		}
	}
	if okS && okE && end.Before(start) {
		add("BR-29", prefix+".endDate", "endDate must be on or after startDate")
	}
}

var (
	oneUnit = big.NewRat(1, 1)
	hundred = big.NewRat(100, 1)
)

func withinTolerance(a, b, tol *big.Rat) bool {
	diff := new(big.Rat).Sub(a, b)
	diff.Abs(diff)
	return diff.Cmp(tol) <= 0
}

func checkAmount(add func(string, string, string), rule, field string, a Amount, wantCur string, allowNeg bool, minFrac, maxFrac int) (*big.Rat, bool) {
	if a.CurrencyID != "" && wantCur != "" && a.CurrencyID != wantCur {
		add(rule+".2", field+".currencyId", fmt.Sprintf("currencyID %q must match document/tax currency %q", a.CurrencyID, wantCur))
	}
	return checkDecimalField(add, rule+".1", field, a.Value, allowNeg, minFrac, maxFrac)
}

func checkPercentField(add func(string, string, string), rule, field, s string) (*big.Rat, bool) {
	r, ok := checkDecimalField(add, rule+".1", field, s, false, 2, 2)
	if !ok {
		return nil, false
	}
	dot := strings.IndexByte(s, '.')
	if dot <= 0 || dot > 3 {
		add(rule+".1", field, "percent must have 1 to 3 integer digits and exactly 2 decimal places (e.g. 23.00)")
		return nil, false
	}
	if r.Sign() < 0 || r.Cmp(hundred) > 0 {
		add(rule+".2", field, "percent must be between 0.00 and 100.00")
		return nil, false
	}
	return r, true
}

func checkDecimalField(add func(string, string, string), rule, field, s string, allowNeg bool, minFrac, maxFrac int) (*big.Rat, bool) {
	if s == "" {
		add(rule, field, "decimal value is required")
		return nil, false
	}
	if len(s) > 32 {
		add(rule, field, "decimal value exceeds maximum length")
		return nil, false
	}
	i := 0
	if s[0] == '-' {
		if !allowNeg {
			add(rule, field, "negative value is not allowed")
			return nil, false
		}
		i = 1
	}
	intDigits, fracDigits := 0, 0
	seenDot := false
	for ; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			if seenDot {
				fracDigits++
			} else {
				intDigits++
			}
		} else if c == '.' && !seenDot {
			seenDot = true
		} else {
			add(rule, field, "must be a valid decimal number using '.'")
			return nil, false
		}
	}
	if intDigits == 0 || intDigits > 13 {
		add(rule, field, "must have between 1 and 13 integer digits")
		return nil, false
	}
	if minFrac > 0 && fracDigits < minFrac {
		add(rule, field, fmt.Sprintf("must have at least %d decimal places", minFrac))
		return nil, false
	}
	if maxFrac >= 0 && fracDigits > maxFrac {
		add(rule, field, fmt.Sprintf("must have at most %d decimal places", maxFrac))
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		add(rule, field, "invalid decimal value")
		return nil, false
	}
	return r, true
}

func checkDate(s string) error {
	if len(s) != 10 {
		return fmt.Errorf("must be YYYY-MM-DD")
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Format("2006-01-02") != s {
		return fmt.Errorf("must be a valid YYYY-MM-DD calendar date")
	}
	return nil
}

func checkText(add func(string, string, string), rule, field, s string, minLen, maxLen int) {
	if !utf8.ValidString(s) {
		add(rule, field, "must be valid UTF-8")
		return
	}
	n := utf8.RuneCountInString(s)
	if n < minLen {
		add(rule, field, fmt.Sprintf("is required (minimum %d character)", minLen))
		return
	}
	if n > maxLen {
		add(rule, field, fmt.Sprintf("exceeds maximum length of %d characters", maxLen))
		return
	}
	for _, r := range s {
		if !(r == 0x09 || r == 0x0A || r == 0x0D ||
			(r >= 0x20 && r <= 0xD7FF) ||
			(r >= 0xE000 && r <= 0xFFFD) ||
			(r >= 0x10000 && r <= 0x10FFFF)) {
			add(rule, field, "contains forbidden XML 1.0 characters")
			return
		}
	}
}

func isISO4217(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func isISO3166(s string) bool {
	if len(s) != 2 {
		return false
	}
	return s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

func isExemptCat(c string) bool   { return c == "E" || c == "ISE" }
func isStandardCat(c string) bool { return c == "S" || c == "NOR" }
func isReducedCat(c string) bool  { return c == "AA" || c == "RED" || c == "INT" }

func ratString(r *big.Rat, scale int) string {
	if r == nil {
		return "0.00"
	}
	return r.FloatString(scale)
}
