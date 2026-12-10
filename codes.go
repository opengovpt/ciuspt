package ciuspt

import "slices"

// Code represents an entry in an official CIUS-PT 2.1.1 or FE-AP code table.
type Code struct {
	Code        string `json:"code"`
	Portuguese  string `json:"portuguese"`
	English     string `json:"english"`
	Description string `json:"description,omitempty"`
}

var codeLists = map[string][]Code{
	"invoice-types": {
		{Code: "380", Portuguese: "Fatura comercial", English: "Commercial invoice"},
		{Code: "383", Portuguese: "Nota de débito", English: "Debit note"},
		{Code: "386", Portuguese: "Fatura de adiantamento", English: "Prepayment invoice"},
		{Code: "389", Portuguese: "Autofaturação", English: "Self-billed invoice"},
		{Code: "FT", Portuguese: "Fatura (código AT)", English: "Invoice (AT code)"},
		{Code: "FS", Portuguese: "Fatura simplificada (código AT)", English: "Simplified invoice (AT code)"},
		{Code: "FR", Portuguese: "Fatura-recibo (código AT)", English: "Invoice-receipt (AT code)"},
		{Code: "ND", Portuguese: "Nota de débito (código AT)", English: "Debit note (AT code)"},
		{Code: "RP", Portuguese: "Prémio ou recibo de prémio", English: "Insurance premium"},
		{Code: "RE", Portuguese: "Estorno ou recibo de estorno", English: "Refund / reversal"},
		{Code: "CS", Portuguese: "Imputação a cosseguradoras", English: "Co-insurance allocation"},
		{Code: "LD", Portuguese: "Imputação a cosseguradora líder", English: "Lead co-insurer allocation"},
		{Code: "RA", Portuguese: "Resseguro aceite", English: "Reinsurance accepted"},
	},
	"credit-note-types": {
		{Code: "381", Portuguese: "Nota de crédito", English: "Credit note"},
		{Code: "NC", Portuguese: "Nota de crédito (código AT)", English: "Credit note (AT code)"},
	},
	"tax-categories": {
		{Code: "S", Portuguese: "Taxa normal (EN 16931)", English: "Standard rate"},
		{Code: "AA", Portuguese: "Taxa reduzida ou intermédia (EN 16931)", English: "Lower / reduced rate"},
		{Code: "E", Portuguese: "Isento de IVA (EN 16931)", English: "Exempt from VAT"},
		{Code: "Z", Portuguese: "Taxa zero", English: "Zero rated"},
		{Code: "AE", Portuguese: "Autoliquidação / inversão do sujeito passivo", English: "VAT reverse charge"},
		{Code: "IC", Portuguese: "Transmissão intracomunitária", English: "Intra-community supply"},
		{Code: "G", Portuguese: "Exportação livre de imposto", English: "Free export item"},
		{Code: "O", Portuguese: "Fora do âmbito do IVA", English: "Outside scope of VAT"},
		{Code: "NOR", Portuguese: "Taxa normal (AT SAF-T)", English: "Standard rate (AT)"},
		{Code: "INT", Portuguese: "Taxa intermédia (AT SAF-T)", English: "Intermediate rate (AT)"},
		{Code: "RED", Portuguese: "Taxa reduzida (AT SAF-T)", English: "Reduced rate (AT)"},
		{Code: "ISE", Portuguese: "Isento (AT SAF-T)", English: "Exempt (AT)"},
		{Code: "OUT", Portuguese: "Outros (AT SAF-T)", English: "Other (AT)"},
		{Code: "NA", Portuguese: "Não aplicável / Imposto do Selo", English: "Not applicable / Stamp duty"},
	},
	"payment-means": {
		{Code: "30", Portuguese: "Transferência bancária", English: "Credit transfer"},
		{Code: "58", Portuguese: "Transferência SEPA", English: "SEPA credit transfer"},
		{Code: "48", Portuguese: "Cartão bancário", English: "Bank card"},
		{Code: "49", Portuguese: "Débito direto", English: "Direct debit"},
		{Code: "57", Portuguese: "Ordem permanente", English: "Standing agreement"},
		{Code: "59", Portuguese: "Débito direto SEPA", English: "SEPA direct debit"},
		{Code: "TB", Portuguese: "Transferência bancária (AT)", English: "Bank transfer (AT)"},
		{Code: "MB", Portuguese: "Referência Multibanco (AT)", English: "Multibanco reference (AT)"},
		{Code: "NU", Portuguese: "Numerário (AT)", English: "Cash (AT)"},
		{Code: "CH", Portuguese: "Cheque bancário (AT)", English: "Bank cheque (AT)"},
		{Code: "CC", Portuguese: "Cartão de crédito (AT)", English: "Credit card (AT)"},
		{Code: "CD", Portuguese: "Cartão de débito (AT)", English: "Debit card (AT)"},
		{Code: "OU", Portuguese: "Outros meios / DUC (AT)", English: "Other / DUC (AT)"},
	},
	"feap-statuses": {
		{Code: "ACCEPTED", Portuguese: "Processamento aceite no controlo de qualidade", English: "Accepted by FE-AP quality control", Description: "Técnico"},
		{Code: "ERROR", Portuguese: "Rejeitado no controlo de qualidade (sintaxe/semântica)", English: "Rejected by FE-AP quality control", Description: "Técnico"},
		{Code: "1", Portuguese: "Rececionado / Iniciado no Portal FE-AP do cliente", English: "Received / Initiated on customer FE-AP portal", Description: "Técnico"},
		{Code: "11", Portuguese: "Processado pela entidade pública", English: "Processed by public entity", Description: "Negócio"},
		{Code: "14", Portuguese: "Pedido de regularização (aguarda NC ou ND)", English: "Regularization requested (awaiting CN/DN)", Description: "Negócio"},
		{Code: "22", Portuguese: "Devolvido pela entidade pública", English: "Returned / rejected by public entity", Description: "Negócio"},
		{Code: "30", Portuguese: "Aceitação de nota de crédito (Art. 78.º n.º 5 CIVA)", English: "Credit note accepted (VAT art. 78(5) proof)", Description: "Negócio"},
		{Code: "33", Portuguese: "Emissão de pagamento", English: "Payment issued", Description: "Negócio"},
	},
}

// ListNames returns all available CIUS-PT / FE-AP reference code table names in sorted order.
func ListNames() []string {
	names := make([]string, 0, len(codeLists))
	for k := range codeLists {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// List returns a copy of the named CIUS-PT / FE-AP code table.
func List(name string) ([]Code, bool) {
	items, ok := codeLists[name]
	if !ok {
		return nil, false
	}
	out := make([]Code, len(items))
	copy(out, items)
	return out, true
}
