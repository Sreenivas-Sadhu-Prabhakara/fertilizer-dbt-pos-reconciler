package recon

import (
	"fmt"
	"strings"
)

// The worked example: one month at an invented village dealer, with the kinds
// of drift that turn up in real registers planted in it. The names are made up.
const (
	exampleOpening = `product,batch,quantity,unit
Urea,U2610A,120,bags
DAP 18:46:0,D0925,60,bags
MOP (muriate of potash),M0826,40,bags
`
	exampleReceipts = `date,supplier,invoice no,product,batch,quantity,unit,pos ack
2026-11-05,Krishi Wholesale Depot,KWD/1187,Urea,U2611B,400,bags,yes
2026-11-08,Krishi Wholesale Depot,KWD/1203,DAP,D1026,100,bags,yes
2026-11-12,Sahyadri Agri Distributors,SAD-554,MOP,M1026,2.5,MT,yes
2026-11-18,Sahyadri Agri Distributors,SAD-571,DAP,D1026,50,bags,yes
2026-11-24,Krishi Wholesale Depot,KWD/1262,Urea,U2611C,200,bags,no
`
	exampleSales = `date,transaction id,product,batch,quantity,unit
2026-11-02,PS-40112,Urea,,10,bags
2026-11-02,PS-40113,DAP,,20,bags
2026-11-03,PS-40131,DAP,,45,bags
2026-11-03,PS-40132,Urea,,60,bags
2026-11-04,PS-40150,MOP,,10,bags
2026-11-06,PS-40177,Urea,,25,bags
2026-11-06,PS-40178,Urea,,80,bags
2026-11-09,PS-40201,DAP,,30,bags
2026-11-10,PS-40219,Urea,,40,bags
2026-11-13,PS-40250,MOP,M-0999,6,bags
2026-11-14,PS-40266,Urea,,55,bags
2026-11-14,PS-40267,DAP,,12,bags
2026-11-17,PS-40301,Urea,,1.215,MT
2026-11-19,PS-40330,MOP,,15,bags
2026-11-21,PS-40352,DAP,,8,bags
2026-11-21,PS-40352,DAP,,8,bags
2026-11-25,PS-40390,Urea,,70,bags
2026-11-27,PS-40411,Urea,,30,bags
2026-11-28,PS-40430,DAP,,25,bags
`
	examplePosStock = `product,opening,closing,unit
Urea,120,115,bags
DAP,60,70,bags
MOP,40,59,bags
`
	examplePhysical = `product,batch,quantity,unit
Urea,,323,bags
DAP,,70,bags
MOP,,57,bags
`
	exampleOForms = `supplier,products,valid to
Krishi Wholesale Depot,Urea | DAP,2027-03-31
Sahyadri Agri Distributors,MOP,2027-03-31
`
)

// Example builds the worked example book through the same importers a dealer's
// own files go through.
func Example() (*Book, error) {
	b := NewBook()
	b.Dealer = Dealer{Name: "Example Agro Centre (invented)", Authorisation: "as on your authorisation letter", Place: "Example village"}
	b.From, b.To = "2026-11-01", "2026-11-30"
	b.Params = Params{MaxBagsPerSale: 50}
	forms, err := ReadOForms(b, strings.NewReader(exampleOForms))
	if err != nil {
		return nil, fmt.Errorf("example certificates of source: %w", err)
	}
	b.OForms = forms
	for _, f := range []struct{ kind, text string }{
		{KindOpening, exampleOpening}, {KindReceipts, exampleReceipts}, {KindSales, exampleSales},
		{KindPosStock, examplePosStock}, {KindPhysical, examplePhysical},
	} {
		got, err := Import(b, f.kind, strings.NewReader(f.text))
		if err != nil {
			return nil, fmt.Errorf("example %s: %w", f.kind, err)
		}
		if len(got.Warnings) > 0 {
			return nil, fmt.Errorf("example %s: %s", f.kind, strings.Join(got.Warnings, "; "))
		}
		b.Apply(got, false)
	}
	b.Normalise()
	return b, nil
}

// Apply puts imported rows into the book, replacing that kind's rows or
// adding to them.
func (b *Book) Apply(in Imported, appendRows bool) {
	switch in.Kind {
	case KindOpening:
		if !appendRows {
			b.Opening = nil
		}
		b.Opening = append(b.Opening, in.Opening...)
	case KindReceipts:
		if !appendRows {
			b.Receipts = nil
		}
		b.Receipts = append(b.Receipts, in.Receipts...)
	case KindSales:
		if !appendRows {
			b.Sales = nil
		}
		b.Sales = append(b.Sales, in.Sales...)
	case KindPhysical:
		if !appendRows {
			b.Physical = nil
		}
		b.Physical = append(b.Physical, in.Physical...)
	case KindPosStock:
		if !appendRows {
			b.PosStock = nil
		}
		// A later figure for a product replaces an earlier one.
		for _, ps := range in.PosStock {
			replaced := false
			for i := range b.PosStock {
				if b.PosStock[i].Product == ps.Product {
					b.PosStock[i], replaced = ps, true
				}
			}
			if !replaced {
				b.PosStock = append(b.PosStock, ps)
			}
		}
	}
	b.Normalise()
}
