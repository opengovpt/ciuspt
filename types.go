// Package ciuspt parses, validates, summarizes, builds, and transmits Portugal's CIUS-PT 2.1.1
// UBL 2.1 electronic invoices and credit notes for eSPap's FE-AP (Fatura Eletrónica na
// Administração Pública) platform (Decreto-Lei n.º 123/2018, Portaria n.º 289/2019).
//
// The package has zero external dependencies. Local parsing, validation, and XML generation never
// touch the network; FE-AP HTTP calls happen only through an explicit Client.
package ciuspt

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// DefaultCustomizationID is the statutory CIUS-PT 2.1.1 customization identifier (BT-24).
	DefaultCustomizationID = "urn:cen.eu:en16931:2017#compliant#urn:feap.gov.pt:CIUS-PT:2.1.1"
	// CustomizationPrefix is the required prefix for all CIUS-PT customization identifiers.
	CustomizationPrefix = "urn:cen.eu:en16931:2017#compliant#urn:feap.gov.pt:CIUS-PT:"

	// UBL 2.1 XML namespaces.
	NSInvoice    = "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
	NSCreditNote = "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"
	NSCAC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
	NSCBC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"
	NSExt        = "urn:oasis:names:specification:ubl:schema:xsd:CommonExtensionComponents-2"

	// DefaultMaxBytes caps Read XML input size at 16 MiB (accommodating embedded PDFs up to 5 MiB).
	DefaultMaxBytes int64 = 16 << 20

	// DefaultMaxProblems caps the number of Problem entries returned by Check.
	DefaultMaxProblems = 1000
)

// Kind identifies whether a CIUS-PT UBL 2.1 document is an Invoice (including Debit Notes) or CreditNote.
type Kind string

const (
	KindInvoice    Kind = "INVOICE"
	KindCreditNote Kind = "CREDIT_NOTE"
)

// Environment selects eSPap FE-AP Pre-Production (test) or Production.
type Environment string

const (
	EnvPreProd Environment = "preprod"
	EnvProd    Environment = "prod"
)

const (
	PreProdBaseURL = "https://ppr-svc.feap.gov.pt/Doc.WebApi.Services"
	ProdBaseURL    = "https://svc.feap.gov.pt/Doc.WebApi.Services"
)

var (
	ErrTooLarge      = errors.New("ciuspt: input exceeds maximum allowed size")
	ErrMalformedXML  = errors.New("ciuspt: malformed UBL 2.1 XML")
	ErrInvalidInput  = errors.New("ciuspt: invalid input")
	ErrNotConfigured = errors.New("ciuspt: FE-AP endpoint or credentials not configured")
)

// Document represents a CIUS-PT 2.1.1 UBL 2.1 Invoice (including Debit Note) or CreditNote.
type Document struct {
	Kind                         Kind                  `json:"kind"`
	CustomizationID              string                `json:"customizationId"`
	ProfileID                    string                `json:"profileId,omitempty"`
	ID                           string                `json:"id"`
	IssueDate                    string                `json:"issueDate"`
	DueDate                      string                `json:"dueDate,omitempty"`
	TypeCode                     string                `json:"typeCode"`
	Notes                        []string              `json:"notes,omitempty"`
	TaxPointDate                 string                `json:"taxPointDate,omitempty"`
	DocumentCurrencyCode         string                `json:"documentCurrencyCode"`
	TaxCurrencyCode              string                `json:"taxCurrencyCode,omitempty"`
	AccountingCost               string                `json:"accountingCost,omitempty"` // BT-19: N.º Compromisso
	BuyerReference               string                `json:"buyerReference,omitempty"` // BT-10
	InvoicePeriod                *Period               `json:"invoicePeriod,omitempty"`
	OrderReference               *OrderReference       `json:"orderReference,omitempty"`
	BillingReferences            []BillingReference    `json:"billingReferences,omitempty"`
	DespatchDocumentReferenceID  string                `json:"despatchDocumentReferenceId,omitempty"`
	ReceiptDocumentReferenceID   string                `json:"receiptDocumentReferenceId,omitempty"`
	OriginatorDocumentRefID      string                `json:"originatorDocumentReferenceId,omitempty"` // Acordo Quadro
	ContractDocumentReferenceID  string                `json:"contractDocumentReferenceId,omitempty"`
	AdditionalDocumentReferences []AdditionalReference `json:"additionalDocumentReferences,omitempty"`
	ProjectReferenceID           string                `json:"projectReferenceId,omitempty"`
	Supplier                     Party                 `json:"supplier"`
	Customer                     Party                 `json:"customer"`
	Payee                        *PayeeParty           `json:"payee,omitempty"`
	TaxRepresentative            *TaxRepresentative    `json:"taxRepresentative,omitempty"`
	Delivery                     *Delivery             `json:"delivery,omitempty"`
	PaymentMeans                 []PaymentMeans        `json:"paymentMeans,omitempty"`
	PaymentTermsNote             string                `json:"paymentTermsNote,omitempty"`
	AllowanceCharges             []AllowanceCharge     `json:"allowanceCharges,omitempty"`
	TaxTotals                    []TaxTotal            `json:"taxTotals"`
	LegalMonetaryTotal           MonetaryTotal         `json:"legalMonetaryTotal"`
	Lines                        []Line                `json:"lines"`
}

type Period struct {
	StartDate       string `json:"startDate,omitempty"`
	EndDate         string `json:"endDate,omitempty"`
	DescriptionCode string `json:"descriptionCode,omitempty"`
}

type OrderReference struct {
	ID           string `json:"id,omitempty"`
	SalesOrderID string `json:"salesOrderId,omitempty"`
}

type BillingReference struct {
	ID        string `json:"id"`
	IssueDate string `json:"issueDate,omitempty"`
}

type AdditionalReference struct {
	ID                  string      `json:"id"`
	SchemeID            string      `json:"schemeId,omitempty"`
	DocumentTypeCode    string      `json:"documentTypeCode,omitempty"`
	DocumentDescription string      `json:"documentDescription,omitempty"`
	Attachment          *Attachment `json:"attachment,omitempty"`
}

type Attachment struct {
	EmbeddedBase64 string `json:"embeddedBase64,omitempty"`
	MimeCode       string `json:"mimeCode,omitempty"`
	Filename       string `json:"filename,omitempty"`
	ExternalURI    string `json:"externalUri,omitempty"`
}

type Party struct {
	EndpointID           string        `json:"endpointId,omitempty"`
	EndpointSchemeID     string        `json:"endpointSchemeId,omitempty"`
	IdentificationID     string        `json:"identificationId,omitempty"`
	IdentificationScheme string        `json:"identificationSchemeId,omitempty"`
	Name                 string        `json:"name,omitempty"`
	PostalAddress        PostalAddress `json:"postalAddress"`
	VATID                string        `json:"vatId"`
	TaxSchemeID          string        `json:"taxSchemeId"`
	RegistrationName     string        `json:"registrationName"`
	CompanyID            string        `json:"companyId,omitempty"`
	CompanySchemeID      string        `json:"companySchemeId,omitempty"`
	CompanyLegalForm     string        `json:"companyLegalForm,omitempty"`
	Contact              *Contact      `json:"contact,omitempty"`
}

type PostalAddress struct {
	StreetName           string `json:"streetName"`
	AdditionalStreetName string `json:"additionalStreetName,omitempty"`
	CityName             string `json:"cityName"`
	PostalZone           string `json:"postalZone"`
	CountrySubentity     string `json:"countrySubentity,omitempty"`
	AddressLine          string `json:"addressLine,omitempty"`
	CountryCode          string `json:"countryCode"`
}

type Contact struct {
	Name           string `json:"name,omitempty"`
	Telephone      string `json:"telephone,omitempty"`
	ElectronicMail string `json:"electronicMail,omitempty"`
}

type PayeeParty struct {
	IdentificationID     string `json:"identificationId,omitempty"`
	IdentificationScheme string `json:"identificationSchemeId,omitempty"`
	Name                 string `json:"name"`
	CompanyID            string `json:"companyId,omitempty"`
	CompanySchemeID      string `json:"companySchemeId,omitempty"`
}

type TaxRepresentative struct {
	Name          string        `json:"name"`
	PostalAddress PostalAddress `json:"postalAddress"`
	VATID         string        `json:"vatId"`
	TaxSchemeID   string        `json:"taxSchemeId"`
}

type Delivery struct {
	ActualDeliveryDate string         `json:"actualDeliveryDate,omitempty"`
	LocationID         string         `json:"locationId,omitempty"`
	LocationSchemeID   string         `json:"locationSchemeId,omitempty"`
	Address            *PostalAddress `json:"address,omitempty"`
	PartyName          string         `json:"partyName,omitempty"`
}

type PaymentMeans struct {
	Code                  string          `json:"code"`
	CodeName              string          `json:"codeName,omitempty"`
	PaymentDueDate        string          `json:"paymentDueDate,omitempty"`
	PaymentID             string          `json:"paymentId,omitempty"`
	CardAccount           *CardAccount    `json:"cardAccount,omitempty"`
	PayeeFinancialAccount *FinancialAcct  `json:"payeeFinancialAccount,omitempty"`
	PaymentMandate        *PaymentMandate `json:"paymentMandate,omitempty"`
}

type CardAccount struct {
	PrimaryAccountNumberID string `json:"primaryAccountNumberId"`
	NetworkID              string `json:"networkId"`
	HolderName             string `json:"holderName,omitempty"`
}

type FinancialAcct struct {
	ID       string `json:"id,omitempty"` // IBAN
	Name     string `json:"name,omitempty"`
	BranchID string `json:"branchId,omitempty"` // BIC/SWIFT
}

type PaymentMandate struct {
	ID        string `json:"id,omitempty"`
	PayerIBAN string `json:"payerIban,omitempty"`
}

type Amount struct {
	Value      string `json:"value"`
	CurrencyID string `json:"currencyId,omitempty"`
}

type AllowanceCharge struct {
	ChargeIndicator bool         `json:"chargeIndicator"`
	ReasonCode      string       `json:"reasonCode,omitempty"`
	Reason          string       `json:"reason,omitempty"`
	Multiplier      string       `json:"multiplierFactorNumeric,omitempty"`
	Amount          Amount       `json:"amount"`
	BaseAmount      *Amount      `json:"baseAmount,omitempty"`
	TaxCategory     *TaxCategory `json:"taxCategory,omitempty"`
}

type TaxCategory struct {
	ID                  string `json:"id"`
	Percent             string `json:"percent,omitempty"`
	ExemptionReasonCode string `json:"exemptionReasonCode,omitempty"`
	ExemptionReason     string `json:"exemptionReason,omitempty"`
	TaxSchemeID         string `json:"taxSchemeId"`
}

type TaxTotal struct {
	TaxAmount Amount        `json:"taxAmount"`
	Subtotals []TaxSubtotal `json:"subtotals,omitempty"`
}

type TaxSubtotal struct {
	TaxableAmount Amount      `json:"taxableAmount"`
	TaxAmount     Amount      `json:"taxAmount"`
	TaxCategory   TaxCategory `json:"taxCategory"`
}

type MonetaryTotal struct {
	LineExtensionAmount   Amount  `json:"lineExtensionAmount"`
	TaxExclusiveAmount    Amount  `json:"taxExclusiveAmount"`
	TaxInclusiveAmount    Amount  `json:"taxInclusiveAmount"`
	AllowanceTotalAmount  *Amount `json:"allowanceTotalAmount,omitempty"`
	ChargeTotalAmount     *Amount `json:"chargeTotalAmount,omitempty"`
	PrepaidAmount         *Amount `json:"prepaidAmount,omitempty"`
	PayableRoundingAmount *Amount `json:"payableRoundingAmount,omitempty"`
	PayableAmount         Amount  `json:"payableAmount"`
}

type Line struct {
	ID                  string            `json:"id"`
	Note                string            `json:"note,omitempty"`
	Quantity            string            `json:"quantity"`
	UnitCode            string            `json:"unitCode"`
	LineExtensionAmount Amount            `json:"lineExtensionAmount"`
	AccountingCost      string            `json:"accountingCost,omitempty"`
	InvoicePeriod       *Period           `json:"invoicePeriod,omitempty"`
	OrderLineID         string            `json:"orderLineId,omitempty"`
	DocumentRefID       string            `json:"documentReferenceId,omitempty"`
	DocumentRefSchemeID string            `json:"documentReferenceSchemeId,omitempty"`
	AllowanceCharges    []AllowanceCharge `json:"allowanceCharges,omitempty"`
	Item                Item              `json:"item"`
	Price               Price             `json:"price"`
}

type Item struct {
	Description          string               `json:"description,omitempty"`
	Name                 string               `json:"name"`
	BuyersItemID         string               `json:"buyersItemId,omitempty"`
	SellersItemID        string               `json:"sellersItemId,omitempty"`
	StandardItemID       string               `json:"standardItemId,omitempty"`
	StandardItemSchemeID string               `json:"standardItemSchemeId,omitempty"`
	OriginCountry        string               `json:"originCountry,omitempty"`
	Classifications      []Classification     `json:"classifications,omitempty"`
	TaxCategory          TaxCategory          `json:"taxCategory"`
	AdditionalProperties []AdditionalProperty `json:"additionalProperties,omitempty"`
}

type Classification struct {
	Code          string `json:"code"`
	ListID        string `json:"listId"`
	ListVersionID string `json:"listVersionId,omitempty"`
}

type AdditionalProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Price struct {
	PriceAmount          Amount           `json:"priceAmount"`
	BaseQuantity         string           `json:"baseQuantity,omitempty"`
	BaseQuantityUnitCode string           `json:"baseQuantityUnitCode,omitempty"`
	AllowanceCharge      *AllowanceCharge `json:"allowanceCharge,omitempty"`
}

// Problem describes one CIUS-PT 2.1.1 or EN 16931 validation violation.
type Problem struct {
	Rule    string `json:"rule,omitempty"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (p Problem) Error() string {
	var b strings.Builder
	if p.Rule != "" {
		b.WriteByte('[')
		b.WriteString(p.Rule)
		b.WriteString("] ")
	}
	if p.Field != "" {
		b.WriteString(p.Field)
		b.WriteString(": ")
	}
	b.WriteString(p.Message)
	return b.String()
}

// Problems is a list of validation errors.
type Problems []Problem

func (ps Problems) Error() string {
	if len(ps) == 0 {
		return ""
	}
	if len(ps) == 1 {
		return ps[0].Error()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d validation problems: ", len(ps))
	for i, p := range ps {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(p.Error())
		if i >= 4 && len(ps) > 5 {
			fmt.Fprintf(&b, "; ... and %d more", len(ps)-i-1)
			break
		}
	}
	return b.String()
}
