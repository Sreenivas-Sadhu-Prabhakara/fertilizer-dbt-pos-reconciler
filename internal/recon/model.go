package recon

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Product is one fertilizer the dealer stocks. Code is the short name used in
// this tool; Aliases are the spellings the PoS export and the wholesaler's
// invoices use for it, so "UREA (NEEM COATED) 45KG" lands on the same line as
// "Urea".
type Product struct {
	Code    string   `json:"code"`
	Name    string   `json:"name"`
	BagKg   int64    `json:"bagKg"`
	Aliases []string `json:"aliases"`
}

// OForm is a certificate of source the dealer holds: a manufacturer or
// wholesaler, and the products that source may supply this dealer. Receipts
// from a source or of a product not covered by one on file are flagged.
type OForm struct {
	Supplier string   `json:"supplier"`
	Products []string `json:"products"` // product codes; empty means every product
	ValidTo  string   `json:"validTo"`  // optional, YYYY-MM-DD
}

// Opening is a stock line at the start of the period: in the register, or as
// counted.
type Opening struct {
	Product string `json:"product"`
	Batch   string `json:"batch"`
	Kg      int64  `json:"kg"`
}

// Receipt is stock coming in from a wholesaler or company, as the invoice or
// challan shows it. PosAck records whether the receipt was acknowledged on the
// PoS device, which is what puts it into the PoS stock.
type Receipt struct {
	Date     string `json:"date"`
	Supplier string `json:"supplier"`
	Document string `json:"document"`
	Product  string `json:"product"`
	Batch    string `json:"batch"`
	Kg       int64  `json:"kg"`
	PosAck   bool   `json:"posAck"`
	Line     int    `json:"line"`
}

// Sale is one PoS transaction line. Batch is often absent from a PoS export;
// then the sale is taken from the oldest batch in stock first.
type Sale struct {
	Date    string `json:"date"`
	Txn     string `json:"txn"`
	Product string `json:"product"`
	Batch   string `json:"batch"`
	Kg      int64  `json:"kg"`
	Line    int    `json:"line"`
}

// PosStock is what the PoS device or the iFMS retailer stock report shows for
// one product. Either figure may be absent.
type PosStock struct {
	Product    string `json:"product"`
	OpeningKg  int64  `json:"openingKg"`
	HasOpening bool   `json:"hasOpening"`
	ClosingKg  int64  `json:"closingKg"`
	HasClosing bool   `json:"hasClosing"`
}

// Params are the dealer's own thresholds. None of them is a figure fixed by
// any rule this tool can cite; each is a setting with a default of "off".
type Params struct {
	// MaxBagsPerSale flags a single PoS sale above this many bags. Some states
	// cap bags per farmer per transaction; check current rules. 0 = off.
	MaxBagsPerSale int64 `json:"maxBagsPerSale"`
	// ToleranceKg is the difference treated as a match. 0 = exact.
	ToleranceKg int64 `json:"toleranceKg"`
}

// Dealer identifies whose register this is, printed on the register export.
type Dealer struct {
	Name          string `json:"name"`
	Authorisation string `json:"authorisation"`
	Place         string `json:"place"`
}

// Book is everything the tool holds: settings and the imported period.
type Book struct {
	Dealer   Dealer     `json:"dealer"`
	From     string     `json:"from"`
	To       string     `json:"to"`
	Products []Product  `json:"products"`
	OForms   []OForm    `json:"oforms"`
	Params   Params     `json:"params"`
	Opening  []Opening  `json:"opening"`
	Receipts []Receipt  `json:"receipts"`
	Sales    []Sale     `json:"sales"`
	Physical []Opening  `json:"physical"`
	PosStock []PosStock `json:"posStock"`
}

// DefaultProducts is a starting list. Bag weights are the usual packing — urea
// in 45 kg bags, the others in 50 kg — but the bag in your shop decides; check
// the printed weight and edit.
func DefaultProducts() []Product {
	return []Product{
		{Code: "UREA", Name: "Urea", BagKg: 45, Aliases: []string{"urea neem coated", "neem coated urea", "urea 46% n"}},
		{Code: "DAP", Name: "DAP 18:46:0", BagKg: 50, Aliases: []string{"di-ammonium phosphate", "diammonium phosphate", "dap 18-46-0"}},
		{Code: "MOP", Name: "MOP (muriate of potash)", BagKg: 50, Aliases: []string{"muriate of potash", "potash"}},
		{Code: "SSP", Name: "SSP (single super phosphate)", BagKg: 50, Aliases: []string{"single super phosphate"}},
		{Code: "NPK-10-26-26", Name: "NPK 10:26:26", BagKg: 50, Aliases: []string{"10:26:26", "10-26-26", "npk 10-26-26"}},
		{Code: "NPK-20-20-0-13", Name: "NPK 20:20:0:13", BagKg: 50, Aliases: []string{"20:20:0:13", "20-20-0-13", "npk 20-20-0-13"}},
	}
}

// NewBook is an empty book with the starting product list.
func NewBook() *Book {
	b := &Book{Products: DefaultProducts()}
	b.Normalise()
	return b
}

// Normalise makes nil slices empty so the JSON never says null.
func (b *Book) Normalise() {
	if b.Products == nil {
		b.Products = []Product{}
	}
	for i := range b.Products {
		if b.Products[i].Aliases == nil {
			b.Products[i].Aliases = []string{}
		}
	}
	if b.OForms == nil {
		b.OForms = []OForm{}
	}
	for i := range b.OForms {
		if b.OForms[i].Products == nil {
			b.OForms[i].Products = []string{}
		}
	}
	if b.Opening == nil {
		b.Opening = []Opening{}
	}
	if b.Receipts == nil {
		b.Receipts = []Receipt{}
	}
	if b.Sales == nil {
		b.Sales = []Sale{}
	}
	if b.Physical == nil {
		b.Physical = []Opening{}
	}
	if b.PosStock == nil {
		b.PosStock = []PosStock{}
	}
}

func fold(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// Resolve finds the product a name in an imported file means: by code, name or
// alias, ignoring case and spacing.
func (b *Book) Resolve(name string) (Product, bool) {
	key := fold(name)
	if key == "" {
		return Product{}, false
	}
	for _, p := range b.Products {
		if fold(p.Code) == key || fold(p.Name) == key {
			return p, true
		}
		for _, a := range p.Aliases {
			if fold(a) == key {
				return p, true
			}
		}
	}
	return Product{}, false
}

// Product looks a product up by code.
func (b *Book) Product(code string) (Product, bool) {
	for _, p := range b.Products {
		if p.Code == code {
			return p, true
		}
	}
	return Product{}, false
}

// ValidateProducts refuses a product list that would make reconciliation
// ambiguous: two products answering to one name, or a nonsensical bag weight.
func ValidateProducts(products []Product) error {
	seen := map[string]string{}
	for i, p := range products {
		if strings.TrimSpace(p.Code) == "" {
			return fmt.Errorf("product %d has no code", i+1)
		}
		if p.BagKg < 0 || p.BagKg > 1000 {
			return fmt.Errorf("%s: a bag weight of %d kg is not plausible", p.Code, p.BagKg)
		}
		names := append([]string{p.Code, p.Name}, p.Aliases...)
		for _, n := range names {
			k := fold(n)
			if k == "" {
				continue
			}
			if other, ok := seen[k]; ok && other != p.Code {
				return fmt.Errorf("%q names both %s and %s", n, other, p.Code)
			}
			seen[k] = p.Code
		}
	}
	return nil
}

// ValidatePeriod checks the reconciliation window. Both blank means the
// window is taken from the data itself.
func ValidatePeriod(from, to string) (string, string, error) {
	if strings.TrimSpace(from) == "" && strings.TrimSpace(to) == "" {
		return "", "", nil
	}
	f, err := ParseDate(from)
	if err != nil {
		return "", "", fmt.Errorf("period start: %w", err)
	}
	t, err := ParseDate(to)
	if err != nil {
		return "", "", fmt.Errorf("period end: %w", err)
	}
	if t < f {
		return "", "", errors.New("the period ends before it starts")
	}
	return f, t, nil
}

// productCodes lists every product that appears anywhere in the book, in the
// order of the product list, then any stray codes alphabetically.
func (b *Book) productCodes() []string {
	seen := map[string]bool{}
	var out []string
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	used := map[string]bool{}
	for _, o := range b.Opening {
		used[o.Product] = true
	}
	for _, r := range b.Receipts {
		used[r.Product] = true
	}
	for _, s := range b.Sales {
		used[s.Product] = true
	}
	for _, p := range b.Physical {
		used[p.Product] = true
	}
	for _, p := range b.PosStock {
		used[p.Product] = true
	}
	for _, p := range b.Products {
		if used[p.Code] {
			add(p.Code)
		}
	}
	var stray []string
	for c := range used {
		if !seen[c] && c != "" {
			stray = append(stray, c)
		}
	}
	sort.Strings(stray)
	for _, c := range stray {
		add(c)
	}
	return out
}
