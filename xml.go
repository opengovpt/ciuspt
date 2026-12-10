package ciuspt

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ublElemSpec struct {
	space      string
	local      string
	repeatable bool
}

var invoiceRootOrder = []ublElemSpec{
	{NSExt, "UBLExtensions", false},
	{NSCBC, "UBLVersionID", false},
	{NSCBC, "CustomizationID", false},
	{NSCBC, "ProfileID", false},
	{NSCBC, "ProfileExecutionID", false},
	{NSCBC, "ID", false},
	{NSCBC, "CopyIndicator", false},
	{NSCBC, "UUID", false},
	{NSCBC, "IssueDate", false},
	{NSCBC, "IssueTime", false},
	{NSCBC, "DueDate", false},
	{NSCBC, "InvoiceTypeCode", false},
	{NSCBC, "Note", true},
	{NSCBC, "TaxPointDate", false},
	{NSCBC, "DocumentCurrencyCode", false},
	{NSCBC, "TaxCurrencyCode", false},
	{NSCBC, "PricingCurrencyCode", false},
	{NSCBC, "PaymentCurrencyCode", false},
	{NSCBC, "PaymentAlternativeCurrencyCode", false},
	{NSCBC, "AccountingCostCode", false},
	{NSCBC, "AccountingCost", false},
	{NSCBC, "LineCountNumeric", false},
	{NSCBC, "BuyerReference", false},
	{NSCAC, "InvoicePeriod", true},
	{NSCAC, "OrderReference", false},
	{NSCAC, "BillingReference", true},
	{NSCAC, "DespatchDocumentReference", true},
	{NSCAC, "ReceiptDocumentReference", true},
	{NSCAC, "StatementDocumentReference", true},
	{NSCAC, "OriginatorDocumentReference", true},
	{NSCAC, "ContractDocumentReference", true},
	{NSCAC, "AdditionalDocumentReference", true},
	{NSCAC, "ProjectReference", true},
	{NSCAC, "Signature", true},
	{NSCAC, "AccountingSupplierParty", false},
	{NSCAC, "AccountingCustomerParty", false},
	{NSCAC, "PayeeParty", false},
	{NSCAC, "BuyerCustomerParty", false},
	{NSCAC, "SellerSupplierParty", false},
	{NSCAC, "TaxRepresentativeParty", false},
	{NSCAC, "Delivery", true},
	{NSCAC, "DeliveryTerms", false},
	{NSCAC, "PaymentMeans", true},
	{NSCAC, "PaymentTerms", true},
	{NSCAC, "PrepaidPayment", true},
	{NSCAC, "AllowanceCharge", true},
	{NSCAC, "TaxExchangeRate", false},
	{NSCAC, "PricingExchangeRate", false},
	{NSCAC, "PaymentExchangeRate", false},
	{NSCAC, "PaymentAlternativeExchangeRate", false},
	{NSCAC, "TaxTotal", true},
	{NSCAC, "WithholdingTaxTotal", true},
	{NSCAC, "LegalMonetaryTotal", false},
	{NSCAC, "InvoiceLine", true},
}

var creditNoteRootOrder = []ublElemSpec{
	{NSExt, "UBLExtensions", false},
	{NSCBC, "UBLVersionID", false},
	{NSCBC, "CustomizationID", false},
	{NSCBC, "ProfileID", false},
	{NSCBC, "ProfileExecutionID", false},
	{NSCBC, "ID", false},
	{NSCBC, "CopyIndicator", false},
	{NSCBC, "UUID", false},
	{NSCBC, "IssueDate", false},
	{NSCBC, "IssueTime", false},
	{NSCBC, "TaxPointDate", false},
	{NSCBC, "CreditNoteTypeCode", false},
	{NSCBC, "Note", true},
	{NSCBC, "DocumentCurrencyCode", false},
	{NSCBC, "TaxCurrencyCode", false},
	{NSCBC, "PricingCurrencyCode", false},
	{NSCBC, "PaymentCurrencyCode", false},
	{NSCBC, "PaymentAlternativeCurrencyCode", false},
	{NSCBC, "AccountingCostCode", false},
	{NSCBC, "AccountingCost", false},
	{NSCBC, "LineCountNumeric", false},
	{NSCBC, "BuyerReference", false},
	{NSCAC, "InvoicePeriod", true},
	{NSCAC, "DiscrepancyResponse", true},
	{NSCAC, "OrderReference", false},
	{NSCAC, "BillingReference", true},
	{NSCAC, "DespatchDocumentReference", true},
	{NSCAC, "ReceiptDocumentReference", true},
	{NSCAC, "ContractDocumentReference", true},
	{NSCAC, "AdditionalDocumentReference", true},
	{NSCAC, "StatementDocumentReference", true},
	{NSCAC, "OriginatorDocumentReference", true},
	{NSCAC, "Signature", true},
	{NSCAC, "AccountingSupplierParty", false},
	{NSCAC, "AccountingCustomerParty", false},
	{NSCAC, "PayeeParty", false},
	{NSCAC, "BuyerCustomerParty", false},
	{NSCAC, "SellerSupplierParty", false},
	{NSCAC, "TaxRepresentativeParty", false},
	{NSCAC, "Delivery", true},
	{NSCAC, "DeliveryTerms", true},
	{NSCAC, "PaymentMeans", true},
	{NSCAC, "PaymentTerms", true},
	{NSCAC, "TaxExchangeRate", false},
	{NSCAC, "PricingExchangeRate", false},
	{NSCAC, "PaymentExchangeRate", false},
	{NSCAC, "PaymentAlternativeExchangeRate", false},
	{NSCAC, "AllowanceCharge", true},
	{NSCAC, "TaxTotal", true},
	{NSCAC, "LegalMonetaryTotal", false},
	{NSCAC, "CreditNoteLine", true},
}

func lookupRootOrder(kind Kind, name xml.Name) (int, bool, bool) {
	specs := invoiceRootOrder
	if kind == KindCreditNote {
		specs = creditNoteRootOrder
	}
	for i, sp := range specs {
		if sp.local == name.Local && sp.space == name.Space {
			return i, sp.repeatable, true
		}
	}
	return -1, false, false
}

// Read parses a CIUS-PT 2.1.1 UBL 2.1 Invoice or CreditNote XML document up to DefaultMaxBytes.
func Read(r io.Reader) (*Document, error) {
	return ReadMax(r, DefaultMaxBytes)
}

// ReadMax parses a CIUS-PT 2.1.1 UBL 2.1 Invoice or CreditNote XML document with a custom byte cap.
func ReadMax(r io.Reader, maxBytes int64) (*Document, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	limit := maxBytes + 1
	if maxBytes == math.MaxInt64 {
		limit = math.MaxInt64
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedXML, err)
	}
	if maxBytes < math.MaxInt64 && int64(len(raw)) > maxBytes {
		return nil, ErrTooLarge
	}
	utf8Bytes, err := decodeXMLCharset(raw)
	if err != nil {
		return nil, err
	}

	dec := xml.NewDecoder(bytes.NewReader(utf8Bytes))
	dec.Strict = true
	dec.Entity = map[string]string{}

	var root xml.StartElement
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil, fmt.Errorf("%w: empty XML document", ErrMalformedXML)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: invalid XML syntax", ErrMalformedXML)
		}
		switch t := tok.(type) {
		case xml.ProcInst, xml.Comment:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return nil, fmt.Errorf("%w: unexpected text before root element", ErrMalformedXML)
			}
		case xml.Directive:
			return nil, fmt.Errorf("%w: XML directives (DOCTYPE/ENTITY) are forbidden", ErrMalformedXML)
		case xml.StartElement:
			root = t
			goto parsedRoot
		}
	}

parsedRoot:
	doc := &Document{}
	switch {
	case root.Name.Local == "Invoice" && root.Name.Space == NSInvoice:
		doc.Kind = KindInvoice
	case root.Name.Local == "CreditNote" && root.Name.Space == NSCreditNote:
		doc.Kind = KindCreditNote
	default:
		return nil, fmt.Errorf("%w: root element must be UBL 2.1 Invoice or CreditNote", ErrMalformedXML)
	}

	nodeCount := 0
	tree, err := readRootNode(dec, root, doc.Kind, &nodeCount)
	if err != nil {
		return nil, err
	}
	// Ensure no trailing garbage after root element.
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: trailing XML syntax error", ErrMalformedXML)
		}
		switch t := tok.(type) {
		case xml.Comment:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return nil, fmt.Errorf("%w: trailing text after root element", ErrMalformedXML)
			}
		default:
			return nil, fmt.Errorf("%w: unexpected trailing XML content", ErrMalformedXML)
		}
	}

	populateDocument(doc, tree)
	return doc, nil
}

type xmlNode struct {
	name     xml.Name
	attrs    map[string]string
	text     string
	children []*xmlNode
}

func (n *xmlNode) attr(local string) string {
	if n == nil {
		return ""
	}
	return n.attrs[local]
}

func (n *xmlNode) first(space, local string) *xmlNode {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if c.name.Local == local && (space == "" || c.name.Space == space) {
			return c
		}
	}
	return nil
}

func (n *xmlNode) all(space, local string) []*xmlNode {
	if n == nil {
		return nil
	}
	var out []*xmlNode
	for _, c := range n.children {
		if c.name.Local == local && (space == "" || c.name.Space == space) {
			out = append(out, c)
		}
	}
	return out
}

func (n *xmlNode) cbc(local string) string {
	c := n.first(NSCBC, local)
	if c == nil {
		return ""
	}
	return c.text
}

func (n *xmlNode) amount(local string) (Amount, bool) {
	c := n.first(NSCBC, local)
	if c == nil {
		return Amount{}, false
	}
	return Amount{Value: c.text, CurrencyID: c.attr("currencyID")}, true
}

const (
	maxXMLDepth = 32
	maxXMLNodes = 100000
)

func readRootNode(dec *xml.Decoder, start xml.StartElement, kind Kind, count *int) (*xmlNode, error) {
	*count++
	node := &xmlNode{name: start.Name}
	lastOrder := -1
	seen := make(map[int]bool)
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: unexpected EOF inside <%s>", ErrMalformedXML, start.Name.Local)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return node, nil
		case xml.CharData:
			if len(bytes.Trim(t, " \t\r\n")) > 0 {
				return nil, fmt.Errorf("%w: unexpected character data inside <%s>", ErrMalformedXML, start.Name.Local)
			}
		case xml.Comment:
			continue
		case xml.Directive, xml.ProcInst:
			return nil, fmt.Errorf("%w: XML directives and processing instructions are forbidden inside document", ErrMalformedXML)
		case xml.StartElement:
			idx, repeatable, ok := lookupRootOrder(kind, t.Name)
			if !ok {
				return nil, fmt.Errorf("%w: unexpected UBL 2.1 element <%s> inside <%s>", ErrMalformedXML, t.Name.Local, start.Name.Local)
			}
			if idx < lastOrder {
				return nil, fmt.Errorf("%w: out-of-order UBL 2.1 element <%s> inside <%s>", ErrMalformedXML, t.Name.Local, start.Name.Local)
			}
			if !repeatable && seen[idx] {
				return nil, fmt.Errorf("%w: duplicate UBL 2.1 element <%s> inside <%s>", ErrMalformedXML, t.Name.Local, start.Name.Local)
			}
			seen[idx] = true
			lastOrder = idx
			child, err := readNode(dec, t, 1, count)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		}
	}
}

func readNode(dec *xml.Decoder, start xml.StartElement, depth int, count *int) (*xmlNode, error) {
	if depth > maxXMLDepth {
		return nil, fmt.Errorf("%w: XML nesting exceeds maximum depth", ErrMalformedXML)
	}
	*count++
	if *count > maxXMLNodes {
		return nil, fmt.Errorf("%w: XML element count exceeds safety limit", ErrMalformedXML)
	}
	node := &xmlNode{name: start.Name}
	if len(start.Attr) > 0 {
		node.attrs = make(map[string]string, len(start.Attr))
		for _, a := range start.Attr {
			if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
				continue
			}
			node.attrs[a.Name.Local] = a.Value
		}
	}
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: unexpected EOF inside <%s>", ErrMalformedXML, start.Name.Local)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			node.text = text.String()
			return node, nil
		case xml.CharData:
			text.Write(t)
		case xml.Comment:
			continue
		case xml.Directive, xml.ProcInst:
			return nil, fmt.Errorf("%w: XML directives and processing instructions are forbidden inside document", ErrMalformedXML)
		case xml.StartElement:
			child, err := readNode(dec, t, depth+1, count)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		}
	}
}

func populateDocument(doc *Document, root *xmlNode) {
	doc.CustomizationID = root.cbc("CustomizationID")
	doc.ProfileID = root.cbc("ProfileID")
	doc.ID = root.cbc("ID")
	doc.IssueDate = root.cbc("IssueDate")
	doc.DueDate = root.cbc("DueDate")
	if doc.Kind == KindInvoice {
		doc.TypeCode = root.cbc("InvoiceTypeCode")
	} else {
		doc.TypeCode = root.cbc("CreditNoteTypeCode")
	}
	for _, n := range root.all(NSCBC, "Note") {
		doc.Notes = append(doc.Notes, n.text)
	}
	doc.TaxPointDate = root.cbc("TaxPointDate")
	doc.DocumentCurrencyCode = root.cbc("DocumentCurrencyCode")
	doc.TaxCurrencyCode = root.cbc("TaxCurrencyCode")
	doc.AccountingCost = root.cbc("AccountingCost")
	doc.BuyerReference = root.cbc("BuyerReference")

	if p := root.first(NSCAC, "InvoicePeriod"); p != nil {
		doc.InvoicePeriod = parsePeriod(p)
	}
	if o := root.first(NSCAC, "OrderReference"); o != nil {
		doc.OrderReference = &OrderReference{
			ID:           o.cbc("ID"),
			SalesOrderID: o.cbc("SalesOrderID"),
		}
	}
	for _, br := range root.all(NSCAC, "BillingReference") {
		if idr := br.first(NSCAC, "InvoiceDocumentReference"); idr != nil {
			doc.BillingReferences = append(doc.BillingReferences, BillingReference{
				ID:        idr.cbc("ID"),
				IssueDate: strings.TrimSpace(idr.cbc("IssueDate")),
			})
		}
	}
	if dr := root.first(NSCAC, "DespatchDocumentReference"); dr != nil {
		doc.DespatchDocumentReferenceID = dr.cbc("ID")
	}
	if rr := root.first(NSCAC, "ReceiptDocumentReference"); rr != nil {
		doc.ReceiptDocumentReferenceID = rr.cbc("ID")
	}
	if or := root.first(NSCAC, "OriginatorDocumentReference"); or != nil {
		doc.OriginatorDocumentRefID = or.cbc("ID")
	}
	if cr := root.first(NSCAC, "ContractDocumentReference"); cr != nil {
		doc.ContractDocumentReferenceID = cr.cbc("ID")
	}
	for _, ar := range root.all(NSCAC, "AdditionalDocumentReference") {
		ref := AdditionalReference{
			DocumentTypeCode:    strings.TrimSpace(ar.cbc("DocumentTypeCode")),
			DocumentDescription: ar.cbc("DocumentDescription"),
		}
		if idNode := ar.first(NSCBC, "ID"); idNode != nil {
			ref.ID = idNode.text
			ref.SchemeID = strings.TrimSpace(idNode.attr("schemeID"))
		}
		if att := ar.first(NSCAC, "Attachment"); att != nil {
			a := &Attachment{}
			if bin := att.first(NSCBC, "EmbeddedDocumentBinaryObject"); bin != nil {
				a.EmbeddedBase64 = strings.TrimSpace(bin.text)
				a.MimeCode = strings.TrimSpace(bin.attr("mimeCode"))
				a.Filename = bin.attr("filename")
			}
			if ext := att.first(NSCAC, "ExternalReference"); ext != nil {
				a.ExternalURI = ext.cbc("URI")
			}
			ref.Attachment = a
		}
		doc.AdditionalDocumentReferences = append(doc.AdditionalDocumentReferences, ref)
	}
	if pr := root.first(NSCAC, "ProjectReference"); pr != nil {
		doc.ProjectReferenceID = pr.cbc("ID")
	}
	if sup := root.first(NSCAC, "AccountingSupplierParty"); sup != nil {
		if party := sup.first(NSCAC, "Party"); party != nil {
			doc.Supplier = parseParty(party)
		}
	}
	if cus := root.first(NSCAC, "AccountingCustomerParty"); cus != nil {
		if party := cus.first(NSCAC, "Party"); party != nil {
			doc.Customer = parseParty(party)
		}
	}
	if pay := root.first(NSCAC, "PayeeParty"); pay != nil {
		pp := &PayeeParty{}
		if pi := pay.first(NSCAC, "PartyIdentification"); pi != nil {
			if id := pi.first(NSCBC, "ID"); id != nil {
				pp.IdentificationID = id.text
				pp.IdentificationScheme = strings.TrimSpace(id.attr("schemeID"))
			}
		}
		if pn := pay.first(NSCAC, "PartyName"); pn != nil {
			pp.Name = pn.cbc("Name")
		}
		if ple := pay.first(NSCAC, "PartyLegalEntity"); ple != nil {
			if cid := ple.first(NSCBC, "CompanyID"); cid != nil {
				pp.CompanyID = cid.text
				pp.CompanySchemeID = strings.TrimSpace(cid.attr("schemeID"))
			}
		}
		doc.Payee = pp
	}
	if tr := root.first(NSCAC, "TaxRepresentativeParty"); tr != nil {
		rep := &TaxRepresentative{}
		if pn := tr.first(NSCAC, "PartyName"); pn != nil {
			rep.Name = pn.cbc("Name")
		}
		if pa := tr.first(NSCAC, "PostalAddress"); pa != nil {
			rep.PostalAddress = parseAddress(pa)
		}
		if pts := tr.first(NSCAC, "PartyTaxScheme"); pts != nil {
			rep.VATID = strings.TrimSpace(pts.cbc("CompanyID"))
			if ts := pts.first(NSCAC, "TaxScheme"); ts != nil {
				rep.TaxSchemeID = strings.TrimSpace(ts.cbc("ID"))
			}
		}
		doc.TaxRepresentative = rep
	}
	if del := root.first(NSCAC, "Delivery"); del != nil {
		d := &Delivery{ActualDeliveryDate: strings.TrimSpace(del.cbc("ActualDeliveryDate"))}
		if loc := del.first(NSCAC, "DeliveryLocation"); loc != nil {
			if id := loc.first(NSCBC, "ID"); id != nil {
				d.LocationID = id.text
				d.LocationSchemeID = strings.TrimSpace(id.attr("schemeID"))
			}
			if addr := loc.first(NSCAC, "Address"); addr != nil {
				pa := parseAddress(addr)
				d.Address = &pa
			}
		}
		if dp := del.first(NSCAC, "DeliveryParty"); dp != nil {
			if pn := dp.first(NSCAC, "PartyName"); pn != nil {
				d.PartyName = pn.cbc("Name")
			}
		}
		doc.Delivery = d
	}
	for _, pm := range root.all(NSCAC, "PaymentMeans") {
		m := PaymentMeans{
			PaymentDueDate: strings.TrimSpace(pm.cbc("PaymentDueDate")),
			PaymentID:      pm.cbc("PaymentID"),
		}
		if pmc := pm.first(NSCBC, "PaymentMeansCode"); pmc != nil {
			m.Code = strings.TrimSpace(pmc.text)
			m.CodeName = pmc.attr("name")
		}
		if ca := pm.first(NSCAC, "CardAccount"); ca != nil {
			m.CardAccount = &CardAccount{
				PrimaryAccountNumberID: ca.cbc("PrimaryAccountNumberID"),
				NetworkID:              ca.cbc("NetworkID"),
				HolderName:             ca.cbc("HolderName"),
			}
		}
		if pfa := pm.first(NSCAC, "PayeeFinancialAccount"); pfa != nil {
			fa := &FinancialAcct{
				ID:   strings.TrimSpace(pfa.cbc("ID")),
				Name: pfa.cbc("Name"),
			}
			if fib := pfa.first(NSCAC, "FinancialInstitutionBranch"); fib != nil {
				fa.BranchID = strings.TrimSpace(fib.cbc("ID"))
			}
			m.PayeeFinancialAccount = fa
		}
		if mand := pm.first(NSCAC, "PaymentMandate"); mand != nil {
			md := &PaymentMandate{ID: mand.cbc("ID")}
			if pfa := mand.first(NSCAC, "PayerFinancialAccount"); pfa != nil {
				md.PayerIBAN = strings.TrimSpace(pfa.cbc("ID"))
			}
			m.PaymentMandate = md
		}
		doc.PaymentMeans = append(doc.PaymentMeans, m)
	}
	if pt := root.first(NSCAC, "PaymentTerms"); pt != nil {
		doc.PaymentTermsNote = pt.cbc("Note")
	}
	for _, ac := range root.all(NSCAC, "AllowanceCharge") {
		doc.AllowanceCharges = append(doc.AllowanceCharges, parseAllowanceCharge(ac))
	}
	for _, tt := range root.all(NSCAC, "TaxTotal") {
		total := TaxTotal{}
		if a, ok := tt.amount("TaxAmount"); ok {
			total.TaxAmount = a
		}
		for _, sub := range tt.all(NSCAC, "TaxSubtotal") {
			ts := TaxSubtotal{}
			if a, ok := sub.amount("TaxableAmount"); ok {
				ts.TaxableAmount = a
			}
			if a, ok := sub.amount("TaxAmount"); ok {
				ts.TaxAmount = a
			}
			if tc := sub.first(NSCAC, "TaxCategory"); tc != nil {
				ts.TaxCategory = parseTaxCategory(tc)
			}
			total.Subtotals = append(total.Subtotals, ts)
		}
		doc.TaxTotals = append(doc.TaxTotals, total)
	}
	if lmt := root.first(NSCAC, "LegalMonetaryTotal"); lmt != nil {
		if a, ok := lmt.amount("LineExtensionAmount"); ok {
			doc.LegalMonetaryTotal.LineExtensionAmount = a
		}
		if a, ok := lmt.amount("TaxExclusiveAmount"); ok {
			doc.LegalMonetaryTotal.TaxExclusiveAmount = a
		}
		if a, ok := lmt.amount("TaxInclusiveAmount"); ok {
			doc.LegalMonetaryTotal.TaxInclusiveAmount = a
		}
		if a, ok := lmt.amount("AllowanceTotalAmount"); ok {
			doc.LegalMonetaryTotal.AllowanceTotalAmount = &a
		}
		if a, ok := lmt.amount("ChargeTotalAmount"); ok {
			doc.LegalMonetaryTotal.ChargeTotalAmount = &a
		}
		if a, ok := lmt.amount("PrepaidAmount"); ok {
			doc.LegalMonetaryTotal.PrepaidAmount = &a
		}
		if a, ok := lmt.amount("PayableRoundingAmount"); ok {
			doc.LegalMonetaryTotal.PayableRoundingAmount = &a
		}
		if a, ok := lmt.amount("PayableAmount"); ok {
			doc.LegalMonetaryTotal.PayableAmount = a
		}
	}

	lineTag, qtyTag := "InvoiceLine", "InvoicedQuantity"
	if doc.Kind == KindCreditNote {
		lineTag, qtyTag = "CreditNoteLine", "CreditedQuantity"
	}
	for _, ln := range root.all(NSCAC, lineTag) {
		line := Line{
			ID:             ln.cbc("ID"),
			Note:           ln.cbc("Note"),
			AccountingCost: ln.cbc("AccountingCost"),
		}
		if q := ln.first(NSCBC, qtyTag); q != nil {
			line.Quantity = q.text
			line.UnitCode = q.attr("unitCode")
		}
		if a, ok := ln.amount("LineExtensionAmount"); ok {
			line.LineExtensionAmount = a
		}
		if p := ln.first(NSCAC, "InvoicePeriod"); p != nil {
			line.InvoicePeriod = parsePeriod(p)
		}
		if olr := ln.first(NSCAC, "OrderLineReference"); olr != nil {
			line.OrderLineID = olr.cbc("LineID")
		}
		if dr := ln.first(NSCAC, "DocumentReference"); dr != nil {
			if id := dr.first(NSCBC, "ID"); id != nil {
				line.DocumentRefID = id.text
				line.DocumentRefSchemeID = strings.TrimSpace(id.attr("schemeID"))
			}
		}
		for _, ac := range ln.all(NSCAC, "AllowanceCharge") {
			line.AllowanceCharges = append(line.AllowanceCharges, parseAllowanceCharge(ac))
		}
		if it := ln.first(NSCAC, "Item"); it != nil {
			item := Item{
				Description: it.cbc("Description"),
				Name:        it.cbc("Name"),
			}
			if bi := it.first(NSCAC, "BuyersItemIdentification"); bi != nil {
				item.BuyersItemID = bi.cbc("ID")
			}
			if si := it.first(NSCAC, "SellersItemIdentification"); si != nil {
				item.SellersItemID = si.cbc("ID")
			}
			if std := it.first(NSCAC, "StandardItemIdentification"); std != nil {
				if id := std.first(NSCBC, "ID"); id != nil {
					item.StandardItemID = id.text
					item.StandardItemSchemeID = strings.TrimSpace(id.attr("schemeID"))
				}
			}
			if oc := it.first(NSCAC, "OriginCountry"); oc != nil {
				item.OriginCountry = strings.TrimSpace(oc.cbc("IdentificationCode"))
			}
			for _, cc := range it.all(NSCAC, "CommodityClassification") {
				if icc := cc.first(NSCBC, "ItemClassificationCode"); icc != nil {
					item.Classifications = append(item.Classifications, Classification{
						Code:          icc.text,
						ListID:        strings.TrimSpace(icc.attr("listID")),
						ListVersionID: strings.TrimSpace(icc.attr("listVersionID")),
					})
				}
			}
			if ctc := it.first(NSCAC, "ClassifiedTaxCategory"); ctc != nil {
				item.TaxCategory = parseTaxCategory(ctc)
			}
			for _, prop := range it.all(NSCAC, "AdditionalItemProperty") {
				item.AdditionalProperties = append(item.AdditionalProperties, AdditionalProperty{
					Name:  prop.cbc("Name"),
					Value: prop.cbc("Value"),
				})
			}
			line.Item = item
		}
		if pr := ln.first(NSCAC, "Price"); pr != nil {
			price := Price{}
			if a, ok := pr.amount("PriceAmount"); ok {
				price.PriceAmount = a
			}
			if bq := pr.first(NSCBC, "BaseQuantity"); bq != nil {
				price.BaseQuantity = bq.text
				price.BaseQuantityUnitCode = bq.attr("unitCode")
			}
			if ac := pr.first(NSCAC, "AllowanceCharge"); ac != nil {
				parsed := parseAllowanceCharge(ac)
				price.AllowanceCharge = &parsed
			}
			line.Price = price
		}
		doc.Lines = append(doc.Lines, line)
	}
}

func parsePeriod(n *xmlNode) *Period {
	return &Period{
		StartDate:       strings.TrimSpace(n.cbc("StartDate")),
		EndDate:         strings.TrimSpace(n.cbc("EndDate")),
		DescriptionCode: strings.TrimSpace(n.cbc("DescriptionCode")),
	}
}

func parseAddress(n *xmlNode) PostalAddress {
	pa := PostalAddress{
		StreetName:           n.cbc("StreetName"),
		AdditionalStreetName: n.cbc("AdditionalStreetName"),
		CityName:             n.cbc("CityName"),
		PostalZone:           n.cbc("PostalZone"),
		CountrySubentity:     n.cbc("CountrySubentity"),
	}
	if al := n.first(NSCAC, "AddressLine"); al != nil {
		pa.AddressLine = al.cbc("Line")
	}
	if c := n.first(NSCAC, "Country"); c != nil {
		pa.CountryCode = strings.TrimSpace(c.cbc("IdentificationCode"))
	}
	return pa
}

func parseParty(n *xmlNode) Party {
	var p Party
	if ep := n.first(NSCBC, "EndpointID"); ep != nil {
		p.EndpointID = ep.text
		p.EndpointSchemeID = strings.TrimSpace(ep.attr("schemeID"))
	}
	if pi := n.first(NSCAC, "PartyIdentification"); pi != nil {
		if id := pi.first(NSCBC, "ID"); id != nil {
			p.IdentificationID = id.text
			p.IdentificationScheme = strings.TrimSpace(id.attr("schemeID"))
		}
	}
	if pn := n.first(NSCAC, "PartyName"); pn != nil {
		p.Name = pn.cbc("Name")
	}
	if pa := n.first(NSCAC, "PostalAddress"); pa != nil {
		p.PostalAddress = parseAddress(pa)
	}
	if pts := n.first(NSCAC, "PartyTaxScheme"); pts != nil {
		p.VATID = strings.TrimSpace(pts.cbc("CompanyID"))
		if ts := pts.first(NSCAC, "TaxScheme"); ts != nil {
			p.TaxSchemeID = strings.TrimSpace(ts.cbc("ID"))
		}
	}
	if ple := n.first(NSCAC, "PartyLegalEntity"); ple != nil {
		p.RegistrationName = ple.cbc("RegistrationName")
		if cid := ple.first(NSCBC, "CompanyID"); cid != nil {
			p.CompanyID = cid.text
			p.CompanySchemeID = strings.TrimSpace(cid.attr("schemeID"))
		}
		p.CompanyLegalForm = ple.cbc("CompanyLegalForm")
	}
	if ct := n.first(NSCAC, "Contact"); ct != nil {
		p.Contact = &Contact{
			Name:           ct.cbc("Name"),
			Telephone:      ct.cbc("Telephone"),
			ElectronicMail: ct.cbc("ElectronicMail"),
		}
	}
	return p
}

func parseAllowanceCharge(n *xmlNode) AllowanceCharge {
	ac := AllowanceCharge{
		ChargeIndicator: strings.EqualFold(strings.TrimSpace(n.cbc("ChargeIndicator")), "true"),
		ReasonCode:      strings.TrimSpace(n.cbc("AllowanceChargeReasonCode")),
		Reason:          n.cbc("AllowanceChargeReason"),
		Multiplier:      strings.TrimSpace(n.cbc("MultiplierFactorNumeric")),
	}
	if a, ok := n.amount("Amount"); ok {
		ac.Amount = a
	}
	if a, ok := n.amount("BaseAmount"); ok {
		ac.BaseAmount = &a
	}
	if tc := n.first(NSCAC, "TaxCategory"); tc != nil {
		parsed := parseTaxCategory(tc)
		ac.TaxCategory = &parsed
	}
	return ac
}

func parseTaxCategory(n *xmlNode) TaxCategory {
	tc := TaxCategory{
		ID:                  n.cbc("ID"),
		Percent:             n.cbc("Percent"),
		ExemptionReasonCode: n.cbc("TaxExemptionReasonCode"),
		ExemptionReason:     n.cbc("TaxExemptionReason"),
	}
	if ts := n.first(NSCAC, "TaxScheme"); ts != nil {
		tc.TaxSchemeID = ts.cbc("ID")
	}
	return tc
}

// Write validates doc with Check and renders a canonical CIUS-PT 2.1.1 UBL 2.1 XML document.
// If Check reports any problem, nothing is written and the Problems error is returned.
func Write(w io.Writer, doc *Document) error {
	if probs := Check(doc); len(probs) > 0 {
		return probs
	}
	cur := doc.DocumentCurrencyCode
	taxCur := cur
	if doc.TaxCurrencyCode != "" {
		taxCur = doc.TaxCurrencyCode
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	if doc.Kind == KindCreditNote {
		fmt.Fprintf(&buf, `<CreditNote xmlns="%s" xmlns:cac="%s" xmlns:cbc="%s">`+"\n", NSCreditNote, NSCAC, NSCBC)
	} else {
		fmt.Fprintf(&buf, `<Invoice xmlns="%s" xmlns:cac="%s" xmlns:cbc="%s">`+"\n", NSInvoice, NSCAC, NSCBC)
	}

	writeTextElem(&buf, "  ", "cbc:CustomizationID", doc.CustomizationID, nil)
	if doc.ProfileID != "" {
		writeTextElem(&buf, "  ", "cbc:ProfileID", doc.ProfileID, nil)
	}
	writeTextElem(&buf, "  ", "cbc:ID", doc.ID, nil)
	writeTextElem(&buf, "  ", "cbc:IssueDate", doc.IssueDate, nil)
	if doc.Kind == KindCreditNote {
		// UBL 2.1 CreditNote schema requires TaxPointDate BEFORE CreditNoteTypeCode (and has no cbc:DueDate).
		if doc.TaxPointDate != "" {
			writeTextElem(&buf, "  ", "cbc:TaxPointDate", doc.TaxPointDate, nil)
		}
		writeTextElem(&buf, "  ", "cbc:CreditNoteTypeCode", doc.TypeCode, nil)
		for _, note := range doc.Notes {
			writeTextElem(&buf, "  ", "cbc:Note", note, nil)
		}
	} else {
		if doc.DueDate != "" {
			writeTextElem(&buf, "  ", "cbc:DueDate", doc.DueDate, nil)
		}
		writeTextElem(&buf, "  ", "cbc:InvoiceTypeCode", doc.TypeCode, nil)
		for _, note := range doc.Notes {
			writeTextElem(&buf, "  ", "cbc:Note", note, nil)
		}
		if doc.TaxPointDate != "" {
			writeTextElem(&buf, "  ", "cbc:TaxPointDate", doc.TaxPointDate, nil)
		}
	}
	writeTextElem(&buf, "  ", "cbc:DocumentCurrencyCode", cur, nil)
	if doc.TaxCurrencyCode != "" {
		writeTextElem(&buf, "  ", "cbc:TaxCurrencyCode", doc.TaxCurrencyCode, nil)
	}
	if doc.AccountingCost != "" {
		writeTextElem(&buf, "  ", "cbc:AccountingCost", doc.AccountingCost, nil)
	}
	if doc.BuyerReference != "" {
		writeTextElem(&buf, "  ", "cbc:BuyerReference", doc.BuyerReference, nil)
	}
	if doc.InvoicePeriod != nil {
		writePeriod(&buf, "  ", doc.InvoicePeriod)
	}
	if doc.OrderReference != nil && (doc.OrderReference.ID != "" || doc.OrderReference.SalesOrderID != "") {
		buf.WriteString("  <cac:OrderReference>\n")
		if doc.OrderReference.ID != "" {
			writeTextElem(&buf, "    ", "cbc:ID", doc.OrderReference.ID, nil)
		}
		if doc.OrderReference.SalesOrderID != "" {
			writeTextElem(&buf, "    ", "cbc:SalesOrderID", doc.OrderReference.SalesOrderID, nil)
		}
		buf.WriteString("  </cac:OrderReference>\n")
	}
	for _, br := range doc.BillingReferences {
		buf.WriteString("  <cac:BillingReference>\n")
		buf.WriteString("    <cac:InvoiceDocumentReference>\n")
		writeTextElem(&buf, "      ", "cbc:ID", br.ID, nil)
		if br.IssueDate != "" {
			writeTextElem(&buf, "      ", "cbc:IssueDate", br.IssueDate, nil)
		}
		buf.WriteString("    </cac:InvoiceDocumentReference>\n")
		buf.WriteString("  </cac:BillingReference>\n")
	}
	if doc.DespatchDocumentReferenceID != "" {
		buf.WriteString("  <cac:DespatchDocumentReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.DespatchDocumentReferenceID, nil)
		buf.WriteString("  </cac:DespatchDocumentReference>\n")
	}
	if doc.ReceiptDocumentReferenceID != "" {
		buf.WriteString("  <cac:ReceiptDocumentReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.ReceiptDocumentReferenceID, nil)
		buf.WriteString("  </cac:ReceiptDocumentReference>\n")
	}
	if doc.Kind != KindCreditNote && doc.OriginatorDocumentRefID != "" {
		buf.WriteString("  <cac:OriginatorDocumentReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.OriginatorDocumentRefID, nil)
		buf.WriteString("  </cac:OriginatorDocumentReference>\n")
	}
	if doc.ContractDocumentReferenceID != "" {
		buf.WriteString("  <cac:ContractDocumentReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.ContractDocumentReferenceID, nil)
		buf.WriteString("  </cac:ContractDocumentReference>\n")
	}
	for _, ar := range doc.AdditionalDocumentReferences {
		buf.WriteString("  <cac:AdditionalDocumentReference>\n")
		var attrs []xmlAttr
		if ar.SchemeID != "" {
			attrs = []xmlAttr{{k: "schemeID", v: ar.SchemeID}}
		}
		writeTextElem(&buf, "    ", "cbc:ID", ar.ID, attrs)
		if ar.DocumentTypeCode != "" {
			writeTextElem(&buf, "    ", "cbc:DocumentTypeCode", ar.DocumentTypeCode, nil)
		}
		if ar.DocumentDescription != "" {
			writeTextElem(&buf, "    ", "cbc:DocumentDescription", ar.DocumentDescription, nil)
		}
		if ar.Attachment != nil {
			buf.WriteString("    <cac:Attachment>\n")
			if ar.Attachment.EmbeddedBase64 != "" {
				a := []xmlAttr{{k: "mimeCode", v: ar.Attachment.MimeCode}, {k: "filename", v: ar.Attachment.Filename}}
				writeTextElem(&buf, "      ", "cbc:EmbeddedDocumentBinaryObject", ar.Attachment.EmbeddedBase64, a)
			}
			if ar.Attachment.ExternalURI != "" {
				buf.WriteString("      <cac:ExternalReference>\n")
				writeTextElem(&buf, "        ", "cbc:URI", ar.Attachment.ExternalURI, nil)
				buf.WriteString("      </cac:ExternalReference>\n")
			}
			buf.WriteString("    </cac:Attachment>\n")
		}
		buf.WriteString("  </cac:AdditionalDocumentReference>\n")
	}
	if doc.Kind == KindCreditNote && doc.OriginatorDocumentRefID != "" {
		// UBL 2.1 CreditNote schema requires OriginatorDocumentReference AFTER AdditionalDocumentReference.
		buf.WriteString("  <cac:OriginatorDocumentReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.OriginatorDocumentRefID, nil)
		buf.WriteString("  </cac:OriginatorDocumentReference>\n")
	}
	if doc.Kind != KindCreditNote && doc.ProjectReferenceID != "" {
		buf.WriteString("  <cac:ProjectReference>\n")
		writeTextElem(&buf, "    ", "cbc:ID", doc.ProjectReferenceID, nil)
		buf.WriteString("  </cac:ProjectReference>\n")
	}

	buf.WriteString("  <cac:AccountingSupplierParty>\n")
	writeParty(&buf, "    ", &doc.Supplier)
	buf.WriteString("  </cac:AccountingSupplierParty>\n")

	buf.WriteString("  <cac:AccountingCustomerParty>\n")
	writeParty(&buf, "    ", &doc.Customer)
	buf.WriteString("  </cac:AccountingCustomerParty>\n")

	if doc.Payee != nil {
		buf.WriteString("  <cac:PayeeParty>\n")
		if doc.Payee.IdentificationID != "" {
			buf.WriteString("    <cac:PartyIdentification>\n")
			writeTextElem(&buf, "      ", "cbc:ID", doc.Payee.IdentificationID, optAttr("schemeID", doc.Payee.IdentificationScheme))
			buf.WriteString("    </cac:PartyIdentification>\n")
		}
		buf.WriteString("    <cac:PartyName>\n")
		writeTextElem(&buf, "      ", "cbc:Name", doc.Payee.Name, nil)
		buf.WriteString("    </cac:PartyName>\n")
		if doc.Payee.CompanyID != "" {
			buf.WriteString("    <cac:PartyLegalEntity>\n")
			writeTextElem(&buf, "      ", "cbc:CompanyID", doc.Payee.CompanyID, optAttr("schemeID", doc.Payee.CompanySchemeID))
			buf.WriteString("    </cac:PartyLegalEntity>\n")
		}
		buf.WriteString("  </cac:PayeeParty>\n")
	}

	if doc.TaxRepresentative != nil {
		buf.WriteString("  <cac:TaxRepresentativeParty>\n")
		buf.WriteString("    <cac:PartyName>\n")
		writeTextElem(&buf, "      ", "cbc:Name", doc.TaxRepresentative.Name, nil)
		buf.WriteString("    </cac:PartyName>\n")
		writeAddress(&buf, "    ", "cac:PostalAddress", &doc.TaxRepresentative.PostalAddress)
		buf.WriteString("    <cac:PartyTaxScheme>\n")
		writeTextElem(&buf, "      ", "cbc:CompanyID", doc.TaxRepresentative.VATID, nil)
		buf.WriteString("      <cac:TaxScheme>\n")
		writeTextElem(&buf, "        ", "cbc:ID", defaultStr(doc.TaxRepresentative.TaxSchemeID, "VAT"), nil)
		buf.WriteString("      </cac:TaxScheme>\n")
		buf.WriteString("    </cac:PartyTaxScheme>\n")
		buf.WriteString("  </cac:TaxRepresentativeParty>\n")
	}

	if doc.Delivery != nil {
		buf.WriteString("  <cac:Delivery>\n")
		if doc.Delivery.ActualDeliveryDate != "" {
			writeTextElem(&buf, "    ", "cbc:ActualDeliveryDate", doc.Delivery.ActualDeliveryDate, nil)
		}
		if doc.Delivery.LocationID != "" || doc.Delivery.Address != nil {
			buf.WriteString("    <cac:DeliveryLocation>\n")
			if doc.Delivery.LocationID != "" {
				writeTextElem(&buf, "      ", "cbc:ID", doc.Delivery.LocationID, optAttr("schemeID", doc.Delivery.LocationSchemeID))
			}
			if doc.Delivery.Address != nil {
				writeAddress(&buf, "      ", "cac:Address", doc.Delivery.Address)
			}
			buf.WriteString("    </cac:DeliveryLocation>\n")
		}
		if doc.Delivery.PartyName != "" {
			buf.WriteString("    <cac:DeliveryParty>\n")
			buf.WriteString("      <cac:PartyName>\n")
			writeTextElem(&buf, "        ", "cbc:Name", doc.Delivery.PartyName, nil)
			buf.WriteString("      </cac:PartyName>\n")
			buf.WriteString("    </cac:DeliveryParty>\n")
		}
		buf.WriteString("  </cac:Delivery>\n")
	}

	for _, pm := range doc.PaymentMeans {
		buf.WriteString("  <cac:PaymentMeans>\n")
		writeTextElem(&buf, "    ", "cbc:PaymentMeansCode", pm.Code, optAttr("name", pm.CodeName))
		if pm.PaymentDueDate != "" {
			writeTextElem(&buf, "    ", "cbc:PaymentDueDate", pm.PaymentDueDate, nil)
		}
		if pm.PaymentID != "" {
			writeTextElem(&buf, "    ", "cbc:PaymentID", pm.PaymentID, nil)
		}
		if pm.CardAccount != nil {
			buf.WriteString("    <cac:CardAccount>\n")
			writeTextElem(&buf, "      ", "cbc:PrimaryAccountNumberID", pm.CardAccount.PrimaryAccountNumberID, nil)
			writeTextElem(&buf, "      ", "cbc:NetworkID", pm.CardAccount.NetworkID, nil)
			if pm.CardAccount.HolderName != "" {
				writeTextElem(&buf, "      ", "cbc:HolderName", pm.CardAccount.HolderName, nil)
			}
			buf.WriteString("    </cac:CardAccount>\n")
		}
		if pm.PayeeFinancialAccount != nil {
			buf.WriteString("    <cac:PayeeFinancialAccount>\n")
			if pm.PayeeFinancialAccount.ID != "" {
				writeTextElem(&buf, "      ", "cbc:ID", pm.PayeeFinancialAccount.ID, nil)
			}
			if pm.PayeeFinancialAccount.Name != "" {
				writeTextElem(&buf, "      ", "cbc:Name", pm.PayeeFinancialAccount.Name, nil)
			}
			if pm.PayeeFinancialAccount.BranchID != "" {
				buf.WriteString("      <cac:FinancialInstitutionBranch>\n")
				writeTextElem(&buf, "        ", "cbc:ID", pm.PayeeFinancialAccount.BranchID, nil)
				buf.WriteString("      </cac:FinancialInstitutionBranch>\n")
			}
			buf.WriteString("    </cac:PayeeFinancialAccount>\n")
		}
		if pm.PaymentMandate != nil {
			buf.WriteString("    <cac:PaymentMandate>\n")
			if pm.PaymentMandate.ID != "" {
				writeTextElem(&buf, "      ", "cbc:ID", pm.PaymentMandate.ID, nil)
			}
			if pm.PaymentMandate.PayerIBAN != "" {
				buf.WriteString("      <cac:PayerFinancialAccount>\n")
				writeTextElem(&buf, "        ", "cbc:ID", pm.PaymentMandate.PayerIBAN, nil)
				buf.WriteString("      </cac:PayerFinancialAccount>\n")
			}
			buf.WriteString("    </cac:PaymentMandate>\n")
		}
		buf.WriteString("  </cac:PaymentMeans>\n")
	}

	if doc.PaymentTermsNote != "" {
		buf.WriteString("  <cac:PaymentTerms>\n")
		writeTextElem(&buf, "    ", "cbc:Note", doc.PaymentTermsNote, nil)
		buf.WriteString("  </cac:PaymentTerms>\n")
	}

	for _, ac := range doc.AllowanceCharges {
		writeAllowanceCharge(&buf, "  ", &ac, cur, true)
	}

	for _, tt := range doc.TaxTotals {
		buf.WriteString("  <cac:TaxTotal>\n")
		writeAmount(&buf, "    ", "cbc:TaxAmount", tt.TaxAmount, taxCur)
		for _, sub := range tt.Subtotals {
			buf.WriteString("    <cac:TaxSubtotal>\n")
			writeAmount(&buf, "      ", "cbc:TaxableAmount", sub.TaxableAmount, cur)
			writeAmount(&buf, "      ", "cbc:TaxAmount", sub.TaxAmount, taxCur)
			writeTaxCategory(&buf, "      ", "cac:TaxCategory", &sub.TaxCategory)
			buf.WriteString("    </cac:TaxSubtotal>\n")
		}
		buf.WriteString("  </cac:TaxTotal>\n")
	}

	buf.WriteString("  <cac:LegalMonetaryTotal>\n")
	writeAmount(&buf, "    ", "cbc:LineExtensionAmount", doc.LegalMonetaryTotal.LineExtensionAmount, cur)
	writeAmount(&buf, "    ", "cbc:TaxExclusiveAmount", doc.LegalMonetaryTotal.TaxExclusiveAmount, cur)
	writeAmount(&buf, "    ", "cbc:TaxInclusiveAmount", doc.LegalMonetaryTotal.TaxInclusiveAmount, cur)
	if doc.LegalMonetaryTotal.AllowanceTotalAmount != nil {
		writeAmount(&buf, "    ", "cbc:AllowanceTotalAmount", *doc.LegalMonetaryTotal.AllowanceTotalAmount, cur)
	}
	if doc.LegalMonetaryTotal.ChargeTotalAmount != nil {
		writeAmount(&buf, "    ", "cbc:ChargeTotalAmount", *doc.LegalMonetaryTotal.ChargeTotalAmount, cur)
	}
	if doc.LegalMonetaryTotal.PrepaidAmount != nil {
		writeAmount(&buf, "    ", "cbc:PrepaidAmount", *doc.LegalMonetaryTotal.PrepaidAmount, cur)
	}
	if doc.LegalMonetaryTotal.PayableRoundingAmount != nil {
		writeAmount(&buf, "    ", "cbc:PayableRoundingAmount", *doc.LegalMonetaryTotal.PayableRoundingAmount, cur)
	}
	writeAmount(&buf, "    ", "cbc:PayableAmount", doc.LegalMonetaryTotal.PayableAmount, cur)
	buf.WriteString("  </cac:LegalMonetaryTotal>\n")

	lineTag, qtyTag := "cac:InvoiceLine", "cbc:InvoicedQuantity"
	if doc.Kind == KindCreditNote {
		lineTag, qtyTag = "cac:CreditNoteLine", "cbc:CreditedQuantity"
	}
	for _, ln := range doc.Lines {
		fmt.Fprintf(&buf, "  <%s>\n", lineTag)
		writeTextElem(&buf, "    ", "cbc:ID", ln.ID, nil)
		if ln.Note != "" {
			writeTextElem(&buf, "    ", "cbc:Note", ln.Note, nil)
		}
		writeTextElem(&buf, "    ", qtyTag, ln.Quantity, []xmlAttr{{k: "unitCode", v: ln.UnitCode}})
		writeAmount(&buf, "    ", "cbc:LineExtensionAmount", ln.LineExtensionAmount, cur)
		if ln.AccountingCost != "" {
			writeTextElem(&buf, "    ", "cbc:AccountingCost", ln.AccountingCost, nil)
		}
		if ln.InvoicePeriod != nil {
			writePeriod(&buf, "    ", ln.InvoicePeriod)
		}
		if ln.OrderLineID != "" {
			buf.WriteString("    <cac:OrderLineReference>\n")
			writeTextElem(&buf, "      ", "cbc:LineID", ln.OrderLineID, nil)
			buf.WriteString("    </cac:OrderLineReference>\n")
		}
		if ln.DocumentRefID != "" {
			buf.WriteString("    <cac:DocumentReference>\n")
			writeTextElem(&buf, "      ", "cbc:ID", ln.DocumentRefID, optAttr("schemeID", ln.DocumentRefSchemeID))
			buf.WriteString("    </cac:DocumentReference>\n")
		}
		for _, ac := range ln.AllowanceCharges {
			writeAllowanceCharge(&buf, "    ", &ac, cur, false)
		}
		buf.WriteString("    <cac:Item>\n")
		if ln.Item.Description != "" {
			writeTextElem(&buf, "      ", "cbc:Description", ln.Item.Description, nil)
		}
		writeTextElem(&buf, "      ", "cbc:Name", ln.Item.Name, nil)
		if ln.Item.BuyersItemID != "" {
			buf.WriteString("      <cac:BuyersItemIdentification>\n")
			writeTextElem(&buf, "        ", "cbc:ID", ln.Item.BuyersItemID, nil)
			buf.WriteString("      </cac:BuyersItemIdentification>\n")
		}
		if ln.Item.SellersItemID != "" {
			buf.WriteString("      <cac:SellersItemIdentification>\n")
			writeTextElem(&buf, "        ", "cbc:ID", ln.Item.SellersItemID, nil)
			buf.WriteString("      </cac:SellersItemIdentification>\n")
		}
		if ln.Item.StandardItemID != "" {
			buf.WriteString("      <cac:StandardItemIdentification>\n")
			writeTextElem(&buf, "        ", "cbc:ID", ln.Item.StandardItemID, optAttr("schemeID", ln.Item.StandardItemSchemeID))
			buf.WriteString("      </cac:StandardItemIdentification>\n")
		}
		if ln.Item.OriginCountry != "" {
			buf.WriteString("      <cac:OriginCountry>\n")
			writeTextElem(&buf, "        ", "cbc:IdentificationCode", ln.Item.OriginCountry, nil)
			buf.WriteString("      </cac:OriginCountry>\n")
		}
		for _, cl := range ln.Item.Classifications {
			buf.WriteString("      <cac:CommodityClassification>\n")
			attrs := []xmlAttr{{k: "listID", v: cl.ListID}}
			if cl.ListVersionID != "" {
				attrs = append(attrs, xmlAttr{k: "listVersionID", v: cl.ListVersionID})
			}
			writeTextElem(&buf, "        ", "cbc:ItemClassificationCode", cl.Code, attrs)
			buf.WriteString("      </cac:CommodityClassification>\n")
		}
		writeTaxCategory(&buf, "      ", "cac:ClassifiedTaxCategory", &ln.Item.TaxCategory)
		for _, ap := range ln.Item.AdditionalProperties {
			buf.WriteString("      <cac:AdditionalItemProperty>\n")
			writeTextElem(&buf, "        ", "cbc:Name", ap.Name, nil)
			writeTextElem(&buf, "        ", "cbc:Value", ap.Value, nil)
			buf.WriteString("      </cac:AdditionalItemProperty>\n")
		}
		buf.WriteString("    </cac:Item>\n")

		buf.WriteString("    <cac:Price>\n")
		writeAmount(&buf, "      ", "cbc:PriceAmount", ln.Price.PriceAmount, cur)
		if ln.Price.BaseQuantity != "" {
			writeTextElem(&buf, "      ", "cbc:BaseQuantity", ln.Price.BaseQuantity, optAttr("unitCode", ln.Price.BaseQuantityUnitCode))
		}
		if ln.Price.AllowanceCharge != nil {
			writeAllowanceCharge(&buf, "      ", ln.Price.AllowanceCharge, cur, false)
		}
		buf.WriteString("    </cac:Price>\n")
		fmt.Fprintf(&buf, "  </%s>\n", lineTag)
	}

	if doc.Kind == KindCreditNote {
		buf.WriteString("</CreditNote>\n")
	} else {
		buf.WriteString("</Invoice>\n")
	}
	_, err := w.Write(buf.Bytes())
	return err
}

type xmlAttr struct{ k, v string }

func optAttr(k, v string) []xmlAttr {
	if v == "" {
		return nil
	}
	return []xmlAttr{{k: k, v: v}}
}

func defaultStr(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

func writeTextElem(buf *bytes.Buffer, indent, tag, val string, attrs []xmlAttr) {
	buf.WriteString(indent)
	buf.WriteByte('<')
	buf.WriteString(tag)
	for _, a := range attrs {
		buf.WriteByte(' ')
		buf.WriteString(a.k)
		buf.WriteString(`="`)
		_ = xml.EscapeText(buf, []byte(a.v))
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	_ = xml.EscapeText(buf, []byte(val))
	buf.WriteString("</")
	buf.WriteString(tag)
	buf.WriteString(">\n")
}

func writeAmount(buf *bytes.Buffer, indent, tag string, a Amount, defaultCur string) {
	cur := defaultStr(a.CurrencyID, defaultCur)
	writeTextElem(buf, indent, tag, a.Value, []xmlAttr{{k: "currencyID", v: cur}})
}

func writePeriod(buf *bytes.Buffer, indent string, p *Period) {
	buf.WriteString(indent + "<cac:InvoicePeriod>\n")
	if p.StartDate != "" {
		writeTextElem(buf, indent+"  ", "cbc:StartDate", p.StartDate, nil)
	}
	if p.EndDate != "" {
		writeTextElem(buf, indent+"  ", "cbc:EndDate", p.EndDate, nil)
	}
	if p.DescriptionCode != "" {
		writeTextElem(buf, indent+"  ", "cbc:DescriptionCode", p.DescriptionCode, nil)
	}
	buf.WriteString(indent + "</cac:InvoicePeriod>\n")
}

func writeAddress(buf *bytes.Buffer, indent, tag string, a *PostalAddress) {
	fmt.Fprintf(buf, "%s<%s>\n", indent, tag)
	if a.StreetName != "" {
		writeTextElem(buf, indent+"  ", "cbc:StreetName", a.StreetName, nil)
	}
	if a.AdditionalStreetName != "" {
		writeTextElem(buf, indent+"  ", "cbc:AdditionalStreetName", a.AdditionalStreetName, nil)
	}
	if a.CityName != "" {
		writeTextElem(buf, indent+"  ", "cbc:CityName", a.CityName, nil)
	}
	if a.PostalZone != "" {
		writeTextElem(buf, indent+"  ", "cbc:PostalZone", a.PostalZone, nil)
	}
	if a.CountrySubentity != "" {
		writeTextElem(buf, indent+"  ", "cbc:CountrySubentity", a.CountrySubentity, nil)
	}
	if a.AddressLine != "" {
		buf.WriteString(indent + "  <cac:AddressLine>\n")
		writeTextElem(buf, indent+"    ", "cbc:Line", a.AddressLine, nil)
		buf.WriteString(indent + "  </cac:AddressLine>\n")
	}
	buf.WriteString(indent + "  <cac:Country>\n")
	writeTextElem(buf, indent+"    ", "cbc:IdentificationCode", a.CountryCode, nil)
	buf.WriteString(indent + "  </cac:Country>\n")
	fmt.Fprintf(buf, "%s</%s>\n", indent, tag)
}

func writeParty(buf *bytes.Buffer, indent string, p *Party) {
	buf.WriteString(indent + "<cac:Party>\n")
	if p.EndpointID != "" {
		writeTextElem(buf, indent+"  ", "cbc:EndpointID", p.EndpointID, optAttr("schemeID", p.EndpointSchemeID))
	}
	if p.IdentificationID != "" {
		buf.WriteString(indent + "  <cac:PartyIdentification>\n")
		writeTextElem(buf, indent+"    ", "cbc:ID", p.IdentificationID, optAttr("schemeID", p.IdentificationScheme))
		buf.WriteString(indent + "  </cac:PartyIdentification>\n")
	}
	if p.Name != "" {
		buf.WriteString(indent + "  <cac:PartyName>\n")
		writeTextElem(buf, indent+"    ", "cbc:Name", p.Name, nil)
		buf.WriteString(indent + "  </cac:PartyName>\n")
	}
	writeAddress(buf, indent+"  ", "cac:PostalAddress", &p.PostalAddress)
	buf.WriteString(indent + "  <cac:PartyTaxScheme>\n")
	writeTextElem(buf, indent+"    ", "cbc:CompanyID", p.VATID, nil)
	buf.WriteString(indent + "    <cac:TaxScheme>\n")
	writeTextElem(buf, indent+"      ", "cbc:ID", defaultStr(p.TaxSchemeID, "VAT"), nil)
	buf.WriteString(indent + "    </cac:TaxScheme>\n")
	buf.WriteString(indent + "  </cac:PartyTaxScheme>\n")
	buf.WriteString(indent + "  <cac:PartyLegalEntity>\n")
	writeTextElem(buf, indent+"    ", "cbc:RegistrationName", p.RegistrationName, nil)
	if p.CompanyID != "" {
		writeTextElem(buf, indent+"    ", "cbc:CompanyID", p.CompanyID, optAttr("schemeID", p.CompanySchemeID))
	}
	if p.CompanyLegalForm != "" {
		writeTextElem(buf, indent+"    ", "cbc:CompanyLegalForm", p.CompanyLegalForm, nil)
	}
	buf.WriteString(indent + "  </cac:PartyLegalEntity>\n")
	if p.Contact != nil && (p.Contact.Name != "" || p.Contact.Telephone != "" || p.Contact.ElectronicMail != "") {
		buf.WriteString(indent + "  <cac:Contact>\n")
		if p.Contact.Name != "" {
			writeTextElem(buf, indent+"    ", "cbc:Name", p.Contact.Name, nil)
		}
		if p.Contact.Telephone != "" {
			writeTextElem(buf, indent+"    ", "cbc:Telephone", p.Contact.Telephone, nil)
		}
		if p.Contact.ElectronicMail != "" {
			writeTextElem(buf, indent+"    ", "cbc:ElectronicMail", p.Contact.ElectronicMail, nil)
		}
		buf.WriteString(indent + "  </cac:Contact>\n")
	}
	buf.WriteString(indent + "</cac:Party>\n")
}

func writeAllowanceCharge(buf *bytes.Buffer, indent string, ac *AllowanceCharge, cur string, withTax bool) {
	buf.WriteString(indent + "<cac:AllowanceCharge>\n")
	writeTextElem(buf, indent+"  ", "cbc:ChargeIndicator", strconv.FormatBool(ac.ChargeIndicator), nil)
	if ac.ReasonCode != "" {
		writeTextElem(buf, indent+"  ", "cbc:AllowanceChargeReasonCode", ac.ReasonCode, nil)
	}
	if ac.Reason != "" {
		writeTextElem(buf, indent+"  ", "cbc:AllowanceChargeReason", ac.Reason, nil)
	}
	if ac.Multiplier != "" {
		writeTextElem(buf, indent+"  ", "cbc:MultiplierFactorNumeric", ac.Multiplier, nil)
	}
	writeAmount(buf, indent+"  ", "cbc:Amount", ac.Amount, cur)
	if ac.BaseAmount != nil {
		writeAmount(buf, indent+"  ", "cbc:BaseAmount", *ac.BaseAmount, cur)
	}
	if withTax && ac.TaxCategory != nil {
		writeTaxCategory(buf, indent+"  ", "cac:TaxCategory", ac.TaxCategory)
	}
	buf.WriteString(indent + "</cac:AllowanceCharge>\n")
}

func writeTaxCategory(buf *bytes.Buffer, indent, tag string, tc *TaxCategory) {
	fmt.Fprintf(buf, "%s<%s>\n", indent, tag)
	writeTextElem(buf, indent+"  ", "cbc:ID", tc.ID, nil)
	if tc.Percent != "" {
		writeTextElem(buf, indent+"  ", "cbc:Percent", tc.Percent, nil)
	}
	if tc.ExemptionReasonCode != "" {
		writeTextElem(buf, indent+"  ", "cbc:TaxExemptionReasonCode", tc.ExemptionReasonCode, nil)
	}
	if tc.ExemptionReason != "" {
		writeTextElem(buf, indent+"  ", "cbc:TaxExemptionReason", tc.ExemptionReason, nil)
	}
	buf.WriteString(indent + "  <cac:TaxScheme>\n")
	writeTextElem(buf, indent+"    ", "cbc:ID", defaultStr(tc.TaxSchemeID, "VAT"), nil)
	buf.WriteString(indent + "  </cac:TaxScheme>\n")
	fmt.Fprintf(buf, "%s</%s>\n", indent, tag)
}

func decodeXMLCharset(raw []byte) ([]byte, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	enc := strings.ToLower(strings.TrimSpace(detectXMLEncoding(raw)))
	switch enc {
	case "", "utf-8":
		if !utf8.Valid(raw) {
			return nil, fmt.Errorf("%w: invalid UTF-8 byte sequence", ErrMalformedXML)
		}
		return raw, nil
	case "utf8":
		if !utf8.Valid(raw) {
			return nil, fmt.Errorf("%w: invalid UTF-8 byte sequence", ErrMalformedXML)
		}
		return rewriteEncodingDecl(raw), nil
	case "windows-1252", "cp1252":
		out, err := decodeSingleByte(raw, cp1252Table)
		if err != nil {
			return nil, err
		}
		return rewriteEncodingDecl(out), nil
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1":
		return rewriteEncodingDecl(decodeLatin1(raw)), nil
	case "iso-8859-15", "iso8859-15", "latin9", "latin-9":
		return rewriteEncodingDecl(decodeLatin9(raw)), nil
	default:
		return nil, fmt.Errorf("%w: unsupported XML character encoding", ErrMalformedXML)
	}
}

func detectXMLEncoding(raw []byte) string {
	head := raw
	if len(head) > 256 {
		head = head[:256]
	}
	s := strings.TrimSpace(string(head))
	if !strings.HasPrefix(s, "<?xml") {
		return ""
	}
	end := strings.Index(s, "?>")
	if end < 0 {
		return ""
	}
	decl := s[:end]
	idx := strings.Index(strings.ToLower(decl), "encoding")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(decl[idx+len("encoding"):])
	if !strings.HasPrefix(rest, "=") {
		return ""
	}
	rest = strings.TrimSpace(rest[1:])
	if len(rest) < 2 || (rest[0] != '"' && rest[0] != '\'') {
		return ""
	}
	closeIdx := strings.IndexByte(rest[1:], rest[0])
	if closeIdx < 0 {
		return ""
	}
	return rest[1 : 1+closeIdx]
}

func rewriteEncodingDecl(utf8Bytes []byte) []byte {
	trimmed := bytes.TrimSpace(utf8Bytes)
	if !bytes.HasPrefix(trimmed, []byte("<?xml")) {
		return utf8Bytes
	}
	end := bytes.Index(utf8Bytes, []byte("?>"))
	if end < 0 {
		return utf8Bytes
	}
	var out bytes.Buffer
	out.Grow(len(utf8Bytes) + 16)
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	out.Write(utf8Bytes[end+2:])
	return out.Bytes()
}

var cp1252Table = [128]rune{
	0x20AC, -1, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, -1, 0x017D, -1,
	-1, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, -1, 0x017E, 0x0178,
	0x00A0, 0x00A1, 0x00A2, 0x00A3, 0x00A4, 0x00A5, 0x00A6, 0x00A7,
	0x00A8, 0x00A9, 0x00AA, 0x00AB, 0x00AC, 0x00AD, 0x00AE, 0x00AF,
	0x00B0, 0x00B1, 0x00B2, 0x00B3, 0x00B4, 0x00B5, 0x00B6, 0x00B7,
	0x00B8, 0x00B9, 0x00BA, 0x00BB, 0x00BC, 0x00BD, 0x00BE, 0x00BF,
	0x00C0, 0x00C1, 0x00C2, 0x00C3, 0x00C4, 0x00C5, 0x00C6, 0x00C7,
	0x00C8, 0x00C9, 0x00CA, 0x00CB, 0x00CC, 0x00CD, 0x00CE, 0x00CF,
	0x00D0, 0x00D1, 0x00D2, 0x00D3, 0x00D4, 0x00D5, 0x00D6, 0x00D7,
	0x00D8, 0x00D9, 0x00DA, 0x00DB, 0x00DC, 0x00DD, 0x00DE, 0x00DF,
	0x00E0, 0x00E1, 0x00E2, 0x00E3, 0x00E4, 0x00E5, 0x00E6, 0x00E7,
	0x00E8, 0x00E9, 0x00EA, 0x00EB, 0x00EC, 0x00ED, 0x00EE, 0x00EF,
	0x00F0, 0x00F1, 0x00F2, 0x00F3, 0x00F4, 0x00F5, 0x00F6, 0x00F7,
	0x00F8, 0x00F9, 0x00FA, 0x00FB, 0x00FC, 0x00FD, 0x00FE, 0x00FF,
}

func decodeSingleByte(raw []byte, high [128]rune) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(len(raw) + len(raw)/8)
	for _, b := range raw {
		if b < 0x80 {
			out.WriteByte(b)
			continue
		}
		r := high[b-0x80]
		if r < 0 {
			return nil, fmt.Errorf("%w: invalid Windows-1252 byte", ErrMalformedXML)
		}
		out.WriteRune(r)
	}
	return out.Bytes(), nil
}

func decodeLatin1(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + len(raw)/8)
	for _, b := range raw {
		out.WriteRune(rune(b))
	}
	return out.Bytes()
}

func decodeLatin9(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + len(raw)/8)
	for _, b := range raw {
		var r rune
		switch b {
		case 0xA4:
			r = 0x20AC
		case 0xA6:
			r = 0x0160
		case 0xA8:
			r = 0x0161
		case 0xB4:
			r = 0x017D
		case 0xB8:
			r = 0x017E
		case 0xBC:
			r = 0x0152
		case 0xBD:
			r = 0x0153
		case 0xBE:
			r = 0x0178
		default:
			r = rune(b)
		}
		out.WriteRune(r)
	}
	return out.Bytes()
}
