package recon

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// WriteRegisterCSV writes the stock register for the period: for each
// product, one line per day with stock movement — opening, received (with the
// supplier and invoice), sold on the PoS, closing — then the period total.
// Quantities are in kg, with bags alongside where the bag weight is known.
func WriteRegisterCSV(w io.Writer, b *Book, res Result) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Stock register", b.Dealer.Name, b.Dealer.Authorisation, b.Dealer.Place, "period " + res.From + " to " + res.To})
	_ = cw.Write([]string{"product", "date", "opening kg", "received kg", "received from", "sold kg (PoS)", "PoS sales", "closing kg", "closing bags"})
	byProduct := map[string][]DayLine{}
	for _, d := range res.Days {
		byProduct[d.Product] = append(byProduct[d.Product], d)
	}
	for _, pl := range res.Products {
		_ = cw.Write([]string{pl.Product, res.From, itoa(pl.OpeningKg), "", "opening", "", "", itoa(pl.OpeningKg), Bagsf(pl.OpeningKg, pl.BagKg)})
		for _, d := range byProduct[pl.Product] {
			_ = cw.Write([]string{pl.Product, d.Date, itoa(d.OpeningKg), itoa(d.ReceivedKg), strings.Join(d.Sources, "; "),
				itoa(d.SoldKg), strconv.Itoa(d.Sales), itoa(d.ClosingKg), Bagsf(d.ClosingKg, pl.BagKg)})
		}
		_ = cw.Write([]string{pl.Product, "period total", itoa(pl.OpeningKg), itoa(pl.ReceivedKg), "", itoa(pl.SoldKg), "", itoa(pl.ClosingKg), Bagsf(pl.ClosingKg, pl.BagKg)})
	}
	cw.Flush()
	return cw.Error()
}

// WriteReconciliationCSV writes the per-product and per-batch positions side by
// side with the PoS, for filing with the month's papers.
func WriteReconciliationCSV(w io.Writer, res Result) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"product", "batch", "opening kg", "received kg", "sold kg", "register closing kg", "PoS closing kg", "PoS reported kg", "gap kg", "not acknowledged kg", "physical kg", "variance kg", "status"})
	for _, pl := range res.Products {
		reported, physical, variance := "", "", ""
		if pl.HasReported {
			reported = itoa(pl.ReportedClosingKg)
		}
		if pl.HasPhysical {
			physical, variance = itoa(pl.PhysicalKg), itoa(pl.VarianceKg)
		}
		_ = cw.Write([]string{pl.Product, "all", itoa(pl.OpeningKg), itoa(pl.ReceivedKg), itoa(pl.SoldKg), itoa(pl.ClosingKg),
			itoa(pl.PosClosingKg), reported, itoa(pl.GapKg), itoa(pl.UnacknowledgedKg), physical, variance, pl.Status})
		for _, bl := range res.Batches {
			if bl.Product != pl.Product {
				continue
			}
			physical, variance = "", ""
			if bl.HasPhysical {
				physical, variance = itoa(bl.PhysicalKg), itoa(bl.VarianceKg)
			}
			batch := bl.Batch
			if batch == "" {
				batch = "(no batch)"
			}
			_ = cw.Write([]string{pl.Product, batch, itoa(bl.OpeningKg), itoa(bl.ReceivedKg), itoa(bl.SoldKg), itoa(bl.ClosingKg), "", "", "", "", physical, variance, ""})
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteExceptionsCSV writes the exception list, worst first.
func WriteExceptionsCSV(w io.Writer, res Result) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"severity", "code", "date", "product", "batch", "reference", "kg", "what to do"})
	for _, e := range res.Exceptions {
		_ = cw.Write([]string{string(e.Severity), e.Code, e.Date, e.Product, e.Batch, e.Ref, itoa(e.Kg), e.Message})
	}
	cw.Flush()
	return cw.Error()
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
