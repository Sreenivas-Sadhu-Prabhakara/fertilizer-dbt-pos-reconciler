package recon

import (
	"fmt"
	"sort"
	"strings"
)

// Severity orders the exceptions: high is what an inspector would write up,
// medium explains or will cause a high, low is housekeeping.
type Severity string

const (
	High   Severity = "high"
	Medium Severity = "medium"
	Low    Severity = "low"
)

func (s Severity) rank() int {
	switch s {
	case High:
		return 0
	case Medium:
		return 1
	}
	return 2
}

// Exception codes.
const (
	NegStock        = "NEG_STOCK"         // product sold beyond the stock it had on that day
	BatchNegative   = "BATCH_NEGATIVE"    // a named batch sold beyond its own stock while the product had enough
	UnknownBatch    = "UNKNOWN_BATCH"     // a sale names a batch never opened or received
	RegisterPosGap  = "REGISTER_POS_GAP"  // register closing differs from PoS closing
	PosReportDiff   = "POS_REPORT_DIFF"   // PoS closing worked out from the files differs from what the PoS reports
	Unacknowledged  = "UNACKNOWLEDGED"    // receipt not acknowledged on the PoS device
	NoSource        = "NO_SOURCE"         // receipt from a supplier/product not covered by a certificate of source on file
	PhysicalShort   = "PHYSICAL_SHORT"    // counted less than the register says
	PhysicalExcess  = "PHYSICAL_EXCESS"   // counted more than the register says
	OverCap         = "OVER_CAP"          // one sale above the dealer's bags-per-sale setting
	PartBag         = "PART_BAG"          // a sale that is not a whole number of bags
	DuplicateSale   = "DUPLICATE_SALE"    // the same PoS line imported twice
	OutOfPeriod     = "OUT_OF_PERIOD"     // a dated row outside the period, left out
	PosOpeningUnset = "POS_OPENING_UNSET" // no PoS opening given; register opening assumed
)

// Exception is one thing the dealer should look at, worded for them.
type Exception struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Date     string   `json:"date"`
	Product  string   `json:"product"`
	Batch    string   `json:"batch"`
	Ref      string   `json:"ref"`
	Kg       int64    `json:"kg"`
	Message  string   `json:"message"`
}

// BatchLine is the register position of one batch of one product.
type BatchLine struct {
	Product     string `json:"product"`
	Batch       string `json:"batch"`
	OpeningKg   int64  `json:"openingKg"`
	ReceivedKg  int64  `json:"receivedKg"`
	SoldKg      int64  `json:"soldKg"`
	ClosingKg   int64  `json:"closingKg"`
	LowestKg    int64  `json:"lowestKg"`
	LowestDate  string `json:"lowestDate"`
	PhysicalKg  int64  `json:"physicalKg"`
	HasPhysical bool   `json:"hasPhysical"`
	VarianceKg  int64  `json:"varianceKg"`
}

// ProductLine sets the register and the PoS side by side for one product.
type ProductLine struct {
	Product string `json:"product"`
	Name    string `json:"name"`
	BagKg   int64  `json:"bagKg"`

	OpeningKg  int64 `json:"openingKg"`
	ReceivedKg int64 `json:"receivedKg"`
	SoldKg     int64 `json:"soldKg"`
	ClosingKg  int64 `json:"closingKg"`

	PosOpeningKg      int64 `json:"posOpeningKg"`
	PosOpeningAssumed bool  `json:"posOpeningAssumed"`
	PosReceivedKg     int64 `json:"posReceivedKg"`
	PosSoldKg         int64 `json:"posSoldKg"`
	PosClosingKg      int64 `json:"posClosingKg"` // worked out from the files
	ReportedClosingKg int64 `json:"reportedClosingKg"`
	HasReported       bool  `json:"hasReported"`

	// GapKg = register closing − PoS closing (the reported figure where there
	// is one). It is explained by the three parts below, which sum to it.
	GapKg            int64 `json:"gapKg"`
	OpeningDiffKg    int64 `json:"openingDiffKg"`
	UnacknowledgedKg int64 `json:"unacknowledgedKg"`
	UnexplainedKg    int64 `json:"unexplainedKg"`

	PhysicalKg  int64 `json:"physicalKg"`
	HasPhysical bool  `json:"hasPhysical"`
	VarianceKg  int64 `json:"varianceKg"`

	WentNegative bool   `json:"wentNegative"`
	Status       string `json:"status"` // ok, drift, negative
}

// Allocation records which batch an unbatched PoS sale was taken from.
type Allocation struct {
	Date    string `json:"date"`
	Txn     string `json:"txn"`
	Product string `json:"product"`
	Batch   string `json:"batch"`
	Kg      int64  `json:"kg"`
}

// DayLine is one line of the stock register: one product on one day.
type DayLine struct {
	Date       string   `json:"date"`
	Product    string   `json:"product"`
	OpeningKg  int64    `json:"openingKg"`
	ReceivedKg int64    `json:"receivedKg"`
	Sources    []string `json:"sources"`
	SoldKg     int64    `json:"soldKg"`
	Sales      int      `json:"sales"`
	ClosingKg  int64    `json:"closingKg"`
}

// Result is a full reconciliation of the period.
type Result struct {
	From        string           `json:"from"`
	To          string           `json:"to"`
	Products    []ProductLine    `json:"products"`
	Batches     []BatchLine      `json:"batches"`
	Exceptions  []Exception      `json:"exceptions"`
	Counts      map[Severity]int `json:"counts"`
	Allocations []Allocation     `json:"allocations"`
	Days        []DayLine        `json:"days"`
	Clean       bool             `json:"clean"`
}

type batchKey struct{ product, batch string }

func describeBatch(b string) string {
	if b == "" {
		return "no batch"
	}
	return "batch " + b
}

// Reconcile works the period through day by day.
//
// The register side is opening stock, plus every receipt on its invoice or
// challan, less every PoS sale. The PoS side is the PoS opening, plus only the
// receipts acknowledged on the device, less the same sales. Where the PoS
// reports its own closing figure, that is compared too. On each day receipts
// are booked before sales, so stock received and sold the same day is not a
// false negative.
func Reconcile(b *Book) Result {
	res := Result{Counts: map[Severity]int{High: 0, Medium: 0, Low: 0}}
	tol := b.Params.ToleranceKg
	if tol < 0 {
		tol = 0
	}
	add := func(e Exception) { res.Exceptions = append(res.Exceptions, e) }

	// The period: as set, or the span of the dated rows.
	from, to := b.From, b.To
	if from == "" || to == "" {
		for _, r := range b.Receipts {
			from, to = widen(from, to, r.Date)
		}
		for _, s := range b.Sales {
			from, to = widen(from, to, s.Date)
		}
	}
	res.From, res.To = from, to
	inPeriod := func(d string) bool { return d == "" || ((b.From == "" || d >= from) && (b.To == "" || d <= to)) }

	var receipts []Receipt
	for _, r := range b.Receipts {
		if !inPeriod(r.Date) {
			add(Exception{Code: OutOfPeriod, Severity: Low, Date: r.Date, Product: r.Product, Batch: r.Batch, Ref: r.Document, Kg: r.Kg,
				Message: fmt.Sprintf("Receipt %s dated %s is outside the period %s to %s and was left out.", orDash(r.Document), r.Date, from, to)})
			continue
		}
		receipts = append(receipts, r)
	}
	var sales []Sale
	for _, s := range b.Sales {
		if !inPeriod(s.Date) {
			add(Exception{Code: OutOfPeriod, Severity: Low, Date: s.Date, Product: s.Product, Batch: s.Batch, Ref: s.Txn, Kg: s.Kg,
				Message: fmt.Sprintf("PoS sale %s dated %s is outside the period %s to %s and was left out.", orDash(s.Txn), s.Date, from, to)})
			continue
		}
		sales = append(sales, s)
	}
	sort.SliceStable(receipts, func(i, j int) bool { return receipts[i].Date < receipts[j].Date })
	sort.SliceStable(sales, func(i, j int) bool { return sales[i].Date < sales[j].Date })

	bagKg := func(code string) int64 {
		p, _ := b.Product(code)
		return p.BagKg
	}

	// Batch lines, in FIFO order per product: opening stock first, then
	// receipts by date.
	lines := map[batchKey]*BatchLine{}
	order := map[string][]string{}
	line := func(product, batch string) *BatchLine {
		k := batchKey{product, batch}
		if l, ok := lines[k]; ok {
			return l
		}
		l := &BatchLine{Product: product, Batch: batch}
		lines[k] = l
		order[product] = append(order[product], batch)
		return l
	}
	known := map[batchKey]bool{}
	firstIn := map[batchKey]string{}
	for _, o := range b.Opening {
		line(o.Product, o.Batch).OpeningKg += o.Kg
		known[batchKey{o.Product, o.Batch}] = true
	}
	for _, r := range receipts {
		k := batchKey{r.Product, r.Batch}
		line(r.Product, r.Batch)
		known[k] = true
		if _, ok := firstIn[k]; !ok {
			firstIn[k] = r.Date
		}
	}

	bal := map[batchKey]int64{}
	productBal := map[string]int64{}
	negBatch := map[batchKey]bool{}
	negProduct := map[string]bool{}
	wentNegative := map[string]bool{}
	for k, l := range lines {
		bal[k] = l.OpeningKg
		productBal[k.product] += l.OpeningKg
		l.LowestKg, l.LowestDate = l.OpeningKg, from
	}

	days := map[string]map[string]*DayLine{} // product -> date -> line
	day := func(product, date string) *DayLine {
		if days[product] == nil {
			days[product] = map[string]*DayLine{}
		}
		d, ok := days[product][date]
		if !ok {
			d = &DayLine{Date: date, Product: product, Sources: []string{}}
			days[product][date] = d
		}
		return d
	}

	// move books kg into (positive) or out of (negative) one batch and checks
	// both the batch and the product for going below nothing.
	move := func(product, batch, date, ref string, kg int64, unknown bool) {
		k := batchKey{product, batch}
		l := line(product, batch)
		bal[k] += kg
		productBal[product] += kg
		if bal[k] < l.LowestKg {
			l.LowestKg, l.LowestDate = bal[k], date
		}
		if productBal[product] < 0 {
			wentNegative[product] = true
			if !negProduct[product] {
				negProduct[product] = true
				add(Exception{Code: NegStock, Severity: High, Date: date, Product: product, Batch: batch, Ref: ref, Kg: -productBal[product],
					Message: fmt.Sprintf("On %s the PoS sales of %s exceed the stock on the register by %s. Either a receipt is missing from the register, or stock was sold that the register says the shop did not have.",
						date, product, kgBags(-productBal[product], bagKg(product)))})
			}
		} else {
			negProduct[product] = false
		}
		if bal[k] < 0 && productBal[product] >= 0 && !unknown {
			if !negBatch[k] {
				negBatch[k] = true
				msg := fmt.Sprintf("On %s, %s of %s is sold %s beyond its own stock, while the product as a whole had enough.", date, describeBatch(batch), product, kgBags(-bal[k], bagKg(product)))
				if in, ok := firstIn[k]; ok && in > date {
					msg += fmt.Sprintf(" This batch is first received on %s, after the sale: check the sale date or the batch written against it.", in)
				} else {
					msg += " The batch written against the sale is probably wrong."
				}
				add(Exception{Code: BatchNegative, Severity: Medium, Date: date, Product: product, Batch: batch, Ref: ref, Kg: -bal[k], Message: msg})
			}
		} else if bal[k] >= 0 {
			negBatch[k] = false
		}
	}

	// Walk the days: receipts first, then sales.
	ri, si := 0, 0
	for ri < len(receipts) || si < len(sales) {
		if ri < len(receipts) && (si >= len(sales) || receipts[ri].Date <= sales[si].Date) {
			r := receipts[ri]
			ri++
			lines[batchKey{r.Product, r.Batch}].ReceivedKg += r.Kg
			d := day(r.Product, r.Date)
			d.ReceivedKg += r.Kg
			d.Sources = append(d.Sources, strings.TrimSpace(orDash(r.Supplier)+" "+r.Document))
			move(r.Product, r.Batch, r.Date, r.Document, r.Kg, false)
			continue
		}
		s := sales[si]
		si++
		d := day(s.Product, s.Date)
		d.SoldKg += s.Kg
		d.Sales++
		if s.Batch != "" {
			unknown := !known[batchKey{s.Product, s.Batch}]
			if unknown {
				add(Exception{Code: UnknownBatch, Severity: High, Date: s.Date, Product: s.Product, Batch: s.Batch, Ref: s.Txn, Kg: s.Kg,
					Message: fmt.Sprintf("PoS sale %s on %s is of %s batch %s, which is not in the opening stock or any receipt for the period.", orDash(s.Txn), s.Date, s.Product, s.Batch)})
			}
			line(s.Product, s.Batch).SoldKg += s.Kg
			move(s.Product, s.Batch, s.Date, s.Txn, -s.Kg, unknown)
			continue
		}
		// No batch on the sale: oldest batch in stock first.
		left := s.Kg
		for _, batch := range order[s.Product] {
			if left == 0 {
				break
			}
			k := batchKey{s.Product, batch}
			if bal[k] <= 0 || !known[k] {
				continue
			}
			take := min(left, bal[k])
			lines[k].SoldKg += take
			res.Allocations = append(res.Allocations, Allocation{Date: s.Date, Txn: s.Txn, Product: s.Product, Batch: batch, Kg: take})
			move(s.Product, batch, s.Date, s.Txn, -take, false)
			left -= take
		}
		if left > 0 {
			// Nothing left to take it from: book it to the oldest batch (or
			// "no batch") so the shortfall shows where the stock ran out.
			batch := ""
			if len(order[s.Product]) > 0 {
				batch = order[s.Product][0]
			}
			line(s.Product, batch).SoldKg += left
			res.Allocations = append(res.Allocations, Allocation{Date: s.Date, Txn: s.Txn, Product: s.Product, Batch: batch, Kg: left})
			move(s.Product, batch, s.Date, s.Txn, -left, true)
		}
	}

	checkSales(b, sales, bagKg, add)
	checkReceipts(b, receipts, add)

	// Physical count, by batch where the count has one, else by product.
	physBatch := map[batchKey]int64{}
	physProduct := map[string]int64{}
	physByProductOnly := map[string]bool{}
	for _, p := range b.Physical {
		physProduct[p.Product] += p.Kg
		if p.Batch == "" {
			physByProductOnly[p.Product] = true
		} else {
			physBatch[batchKey{p.Product, p.Batch}] += p.Kg
		}
	}
	for _, p := range b.Physical {
		if p.Batch != "" {
			line(p.Product, p.Batch)
		}
	}

	// Batch lines out.
	for _, product := range b.productCodes() {
		for _, batch := range order[product] {
			l := lines[batchKey{product, batch}]
			l.ClosingKg = l.OpeningKg + l.ReceivedKg - l.SoldKg
			if _, counted := physProduct[product]; counted && !physByProductOnly[product] {
				l.HasPhysical = true
				l.PhysicalKg = physBatch[batchKey{product, batch}]
				l.VarianceKg = l.PhysicalKg - l.ClosingKg
				if abs(l.VarianceKg) > tol {
					add(physicalException(product, describeBatch(batch), batch, l.VarianceKg, bagKg(product), to))
				}
			}
			res.Batches = append(res.Batches, *l)
		}
	}

	// Product lines out.
	posStock := map[string]PosStock{}
	for _, ps := range b.PosStock {
		posStock[ps.Product] = ps
	}
	for _, product := range b.productCodes() {
		p, _ := b.Product(product)
		pl := ProductLine{Product: product, Name: p.Name, BagKg: p.BagKg}
		if pl.Name == "" {
			pl.Name = product
		}
		for _, batch := range order[product] {
			l := lines[batchKey{product, batch}]
			pl.OpeningKg += l.OpeningKg
			pl.ReceivedKg += l.ReceivedKg
			pl.SoldKg += l.SoldKg
		}
		pl.ClosingKg = pl.OpeningKg + pl.ReceivedKg - pl.SoldKg

		ps, hasPos := posStock[product]
		if hasPos && ps.HasOpening {
			pl.PosOpeningKg = ps.OpeningKg
		} else {
			pl.PosOpeningKg, pl.PosOpeningAssumed = pl.OpeningKg, true
		}
		for _, r := range receipts {
			if r.Product == product {
				if r.PosAck {
					pl.PosReceivedKg += r.Kg
				} else {
					pl.UnacknowledgedKg += r.Kg
				}
			}
		}
		pl.PosSoldKg = pl.SoldKg
		pl.PosClosingKg = pl.PosOpeningKg + pl.PosReceivedKg - pl.PosSoldKg
		pl.OpeningDiffKg = pl.OpeningKg - pl.PosOpeningKg
		compareTo := pl.PosClosingKg
		if hasPos && ps.HasClosing {
			pl.HasReported, pl.ReportedClosingKg = true, ps.ClosingKg
			pl.UnexplainedKg = pl.PosClosingKg - ps.ClosingKg
			compareTo = ps.ClosingKg
			if abs(pl.UnexplainedKg) > tol {
				add(Exception{Code: PosReportDiff, Severity: Medium, Date: to, Product: product, Kg: pl.UnexplainedKg,
					Message: fmt.Sprintf("The PoS reports %s of %s in stock, but its opening, acknowledged receipts and sales in these files come to %s: %s %s. Some PoS sales or acknowledgements are missing from the files you imported, or the PoS figure is for a different date.",
						FormatKg(ps.ClosingKg), product, FormatKg(pl.PosClosingKg), FormatKg(abs(pl.UnexplainedKg)), map[bool]string{true: "unaccounted for", false: "more than the files explain"}[pl.UnexplainedKg > 0])})
			}
		}
		pl.GapKg = pl.ClosingKg - compareTo
		if abs(pl.GapKg) > tol {
			add(Exception{Code: RegisterPosGap, Severity: High, Date: to, Product: product, Kg: pl.GapKg, Message: gapMessage(pl)})
		}
		if pl.PosOpeningAssumed && pl.OpeningKg != 0 {
			add(Exception{Code: PosOpeningUnset, Severity: Low, Date: from, Product: product, Kg: pl.OpeningKg,
				Message: fmt.Sprintf("No PoS opening stock was imported for %s, so the PoS is taken to have opened at the register figure of %s. Import the PoS stock report to check that too.", product, FormatKg(pl.OpeningKg))})
		}
		if kg, counted := physProduct[product]; counted {
			pl.HasPhysical, pl.PhysicalKg = true, kg
			pl.VarianceKg = kg - pl.ClosingKg
			if physByProductOnly[product] && abs(pl.VarianceKg) > tol {
				add(physicalException(product, "the product", "", pl.VarianceKg, p.BagKg, to))
			}
		}
		pl.WentNegative = wentNegative[product]
		switch {
		case pl.WentNegative:
			pl.Status = "negative"
		case abs(pl.GapKg) > tol || (pl.HasPhysical && abs(pl.VarianceKg) > tol) || (pl.HasReported && abs(pl.UnexplainedKg) > tol):
			pl.Status = "drift"
		default:
			pl.Status = "ok"
		}
		res.Products = append(res.Products, pl)
	}

	// The day-by-day register, each product's days in order with running
	// balances.
	for _, pl := range res.Products {
		var dates []string
		for d := range days[pl.Product] {
			dates = append(dates, d)
		}
		sort.Strings(dates)
		running := pl.OpeningKg
		for _, date := range dates {
			d := days[pl.Product][date]
			d.OpeningKg = running
			d.ClosingKg = running + d.ReceivedKg - d.SoldKg
			running = d.ClosingKg
			res.Days = append(res.Days, *d)
		}
	}

	sort.SliceStable(res.Exceptions, func(i, j int) bool {
		a, c := res.Exceptions[i], res.Exceptions[j]
		if a.Severity != c.Severity {
			return a.Severity.rank() < c.Severity.rank()
		}
		if a.Date != c.Date {
			return a.Date < c.Date
		}
		return a.Product < c.Product
	})
	for _, e := range res.Exceptions {
		res.Counts[e.Severity]++
	}
	res.Clean = res.Counts[High] == 0 && res.Counts[Medium] == 0
	if res.Products == nil {
		res.Products = []ProductLine{}
	}
	if res.Batches == nil {
		res.Batches = []BatchLine{}
	}
	if res.Exceptions == nil {
		res.Exceptions = []Exception{}
	}
	if res.Allocations == nil {
		res.Allocations = []Allocation{}
	}
	if res.Days == nil {
		res.Days = []DayLine{}
	}
	return res
}

func checkSales(b *Book, sales []Sale, bagKg func(string) int64, add func(Exception)) {
	type txnKey struct{ txn, product string }
	perTxn := map[txnKey]int64{}
	txnDate := map[txnKey]string{}
	seen := map[Sale]int{}
	for _, s := range sales {
		bag := bagKg(s.Product)
		if bag > 0 && s.Kg%bag != 0 {
			add(Exception{Code: PartBag, Severity: Low, Date: s.Date, Product: s.Product, Batch: s.Batch, Ref: s.Txn, Kg: s.Kg,
				Message: fmt.Sprintf("PoS sale %s on %s is %s of %s, which is not a whole number of %d kg bags.", orDash(s.Txn), s.Date, FormatKg(s.Kg), s.Product, bag)})
		}
		dupKey := s
		dupKey.Line = 0
		seen[dupKey]++
		if s.Txn != "" && seen[dupKey] == 2 {
			add(Exception{Code: DuplicateSale, Severity: Medium, Date: s.Date, Product: s.Product, Batch: s.Batch, Ref: s.Txn, Kg: s.Kg,
				Message: fmt.Sprintf("PoS sale %s on %s (%s of %s) appears more than once. If the same export was imported twice, the register is double-counting it.", s.Txn, s.Date, FormatKg(s.Kg), s.Product)})
		}
		k := txnKey{s.Txn, s.Product}
		if s.Txn == "" {
			k.txn = fmt.Sprintf("line %d", s.Line)
		}
		perTxn[k] += s.Kg
		txnDate[k] = s.Date
	}
	if b.Params.MaxBagsPerSale <= 0 {
		return
	}
	var keys []txnKey
	for k := range perTxn {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if txnDate[keys[i]] != txnDate[keys[j]] {
			return txnDate[keys[i]] < txnDate[keys[j]]
		}
		return keys[i].txn+keys[i].product < keys[j].txn+keys[j].product
	})
	for _, k := range keys {
		bag := bagKg(k.product)
		if bag <= 0 {
			continue
		}
		if limit := b.Params.MaxBagsPerSale * bag; perTxn[k] > limit {
			add(Exception{Code: OverCap, Severity: Medium, Date: txnDate[k], Product: k.product, Ref: k.txn, Kg: perTxn[k],
				Message: fmt.Sprintf("Sale %s on %s is %s of %s, above your setting of %d bags per sale. Large single sales are what inspectors look for first; keep the farmer's details for it.",
					k.txn, txnDate[k], kgBags(perTxn[k], bag), k.product, b.Params.MaxBagsPerSale)})
		}
	}
}

func checkReceipts(b *Book, receipts []Receipt, add func(Exception)) {
	for _, r := range receipts {
		if !r.PosAck {
			add(Exception{Code: Unacknowledged, Severity: Medium, Date: r.Date, Product: r.Product, Batch: r.Batch, Ref: r.Document, Kg: r.Kg,
				Message: fmt.Sprintf("Receipt %s from %s on %s (%s of %s) is not acknowledged on the PoS device, so the PoS stock is short by it and sales of it will fail or drift. Acknowledge it on the device.",
					orDash(r.Document), orDash(r.Supplier), r.Date, FormatKg(r.Kg), r.Product)})
		}
		if len(b.OForms) == 0 {
			continue
		}
		if problem := sourceProblem(b.OForms, r); problem != "" {
			add(Exception{Code: NoSource, Severity: Medium, Date: r.Date, Product: r.Product, Batch: r.Batch, Ref: r.Document, Kg: r.Kg,
				Message: fmt.Sprintf("Receipt %s on %s: %s", orDash(r.Document), r.Date, problem)})
		}
	}
}

// sourceProblem says why a receipt is not covered by a certificate of source
// on file, or "" if it is.
func sourceProblem(forms []OForm, r Receipt) string {
	if strings.TrimSpace(r.Supplier) == "" {
		return "the receipt names no supplier, so it cannot be matched to a certificate of source."
	}
	matched := false
	for _, f := range forms {
		if fold(f.Supplier) != fold(r.Supplier) {
			continue
		}
		matched = true
		if len(f.Products) > 0 && !contains(f.Products, r.Product) {
			continue
		}
		if f.ValidTo != "" && r.Date > f.ValidTo {
			return fmt.Sprintf("the certificate of source from %s on file ran to %s, before this receipt.", f.Supplier, f.ValidTo)
		}
		return ""
	}
	if matched {
		return fmt.Sprintf("%s is on file as a source, but not for %s.", r.Supplier, r.Product)
	}
	return fmt.Sprintf("%s is not among the sources on file. A dealer may only stock fertilizer from a source listed in their authorisation.", r.Supplier)
}

func physicalException(product, what, batch string, variance, bag int64, date string) Exception {
	if variance < 0 {
		return Exception{Code: PhysicalShort, Severity: High, Date: date, Product: product, Batch: batch, Kg: variance,
			Message: fmt.Sprintf("Counted %s less of %s (%s) than the register says. Stock missing on a physical check is the most serious finding an inspection can make.", kgBags(-variance, bag), product, what)}
	}
	return Exception{Code: PhysicalExcess, Severity: Medium, Date: date, Product: product, Batch: batch, Kg: variance,
		Message: fmt.Sprintf("Counted %s more of %s (%s) than the register says: a receipt or a return is missing from the register.", kgBags(variance, bag), product, what)}
}

func gapMessage(pl ProductLine) string {
	var parts []string
	if pl.UnacknowledgedKg != 0 {
		parts = append(parts, fmt.Sprintf("%s received but not acknowledged on the PoS", FormatKg(pl.UnacknowledgedKg)))
	}
	if pl.OpeningDiffKg != 0 {
		parts = append(parts, fmt.Sprintf("a register opening %s %s than the PoS opening", FormatKg(abs(pl.OpeningDiffKg)), moreLess(pl.OpeningDiffKg)))
	}
	if pl.UnexplainedKg != 0 {
		parts = append(parts, fmt.Sprintf("a PoS figure %s %s than its own transactions in these files explain", FormatKg(abs(pl.UnexplainedKg)), lessMore(pl.UnexplainedKg)))
	}
	msg := fmt.Sprintf("The register closes %s with %s %s than the PoS (%s against %s).", pl.Product, kgBags(abs(pl.GapKg), pl.BagKg), moreLess(pl.GapKg), FormatKg(pl.ClosingKg), FormatKg(pl.ClosingKg-pl.GapKg))
	if len(parts) > 0 {
		msg += " The difference is " + strings.Join(parts, ", and ") + "."
	}
	return msg
}

// moreLess reads a positive difference as "more", lessMore as "less".
func moreLess(v int64) string {
	if v < 0 {
		return "less"
	}
	return "more"
}

func lessMore(v int64) string {
	if v < 0 {
		return "more"
	}
	return "less"
}

func widen(from, to, d string) (string, string) {
	if d == "" {
		return from, to
	}
	if from == "" || d < from {
		from = d
	}
	if to == "" || d > to {
		to = d
	}
	return from, to
}

func kgBags(kg, bag int64) string {
	if s := Bagsf(kg, bag); s != "" {
		return FormatKg(kg) + " (" + s + ")"
	}
	return FormatKg(kg)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
