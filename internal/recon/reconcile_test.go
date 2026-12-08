package recon

import (
	"bytes"
	"strings"
	"testing"
)

// book builds a book from small CSV fixtures, failing the test on any warning.
func book(t *testing.T, files map[string]string) *Book {
	t.Helper()
	b := NewBook()
	b.From, b.To = "2026-11-01", "2026-11-30"
	for _, kind := range Kinds() {
		text, ok := files[kind]
		if !ok {
			continue
		}
		got, err := Import(b, kind, strings.NewReader(text))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if len(got.Warnings) > 0 {
			t.Fatalf("%s: %v", kind, got.Warnings)
		}
		b.Apply(got, false)
	}
	return b
}

func codes(res Result) []string {
	var out []string
	for _, e := range res.Exceptions {
		out = append(out, e.Code)
	}
	return out
}

func find(res Result, code string) (Exception, bool) {
	for _, e := range res.Exceptions {
		if e.Code == code {
			return e, true
		}
	}
	return Exception{}, false
}

func count(res Result, code string) int {
	n := 0
	for _, e := range res.Exceptions {
		if e.Code == code {
			n++
		}
	}
	return n
}

func productLine(t *testing.T, res Result, code string) ProductLine {
	t.Helper()
	for _, p := range res.Products {
		if p.Product == code {
			return p
		}
	}
	t.Fatalf("no product line for %s", code)
	return ProductLine{}
}

func batchLine(t *testing.T, res Result, product, batch string) BatchLine {
	t.Helper()
	for _, b := range res.Batches {
		if b.Product == product && b.Batch == batch {
			return b
		}
	}
	t.Fatalf("no batch line for %s %s", product, batch)
	return BatchLine{}
}

func TestCleanMonthBalances(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,batch,quantity\nUrea,U1,10\n",
		KindReceipts: "date,supplier,product,batch,quantity,pos ack\n2026-11-05,Depot,Urea,U2,20,yes\n",
		KindSales:    "date,txn,product,quantity\n2026-11-02,S1,Urea,4\n2026-11-09,S2,Urea,8\n",
		KindPosStock: "product,opening,closing\nUrea,10,18\n",
		KindPhysical: "product,quantity\nUrea,18\n",
	})
	res := Reconcile(b)
	if len(res.Exceptions) != 0 {
		t.Fatalf("a clean month should raise nothing, got %v", codes(res))
	}
	if !res.Clean {
		t.Error("Clean should be true")
	}
	p := productLine(t, res, "UREA")
	// 10 + 20 − 12 = 18 bags of 45 kg.
	if p.OpeningKg != 450 || p.ReceivedKg != 900 || p.SoldKg != 540 || p.ClosingKg != 810 {
		t.Errorf("register = %+v", p)
	}
	if p.PosClosingKg != 810 || p.GapKg != 0 || p.Status != "ok" || p.VarianceKg != 0 {
		t.Errorf("pos side = %+v", p)
	}
	// FIFO: the first sale (4 bags) and 6 of the second come from U1, the
	// other 2 from U2.
	if u1 := batchLine(t, res, "UREA", "U1"); u1.SoldKg != 450 || u1.ClosingKg != 0 {
		t.Errorf("U1 = %+v", u1)
	}
	if u2 := batchLine(t, res, "UREA", "U2"); u2.SoldKg != 90 || u2.ClosingKg != 810 {
		t.Errorf("U2 = %+v", u2)
	}
	if len(res.Allocations) != 3 {
		t.Errorf("allocations = %+v", res.Allocations)
	}
}

func TestSameDayReceiptBeforeSale(t *testing.T) {
	b := book(t, map[string]string{
		KindSales:    "date,product,quantity\n2026-11-05,DAP,10\n",
		KindReceipts: "date,supplier,product,quantity\n2026-11-05,Depot,DAP,10\n",
	})
	res := Reconcile(b)
	if _, neg := find(res, NegStock); neg {
		t.Errorf("stock received and sold on the same day is not negative: %v", codes(res))
	}
	if p := productLine(t, res, "DAP"); p.ClosingKg != 0 || p.WentNegative {
		t.Errorf("DAP = %+v", p)
	}
}

func TestSaleBeforeReceiptGoesNegative(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,quantity\nDAP,60\n",
		KindSales:    "date,txn,product,quantity\n2026-11-03,S1,DAP,65\n2026-11-04,S2,DAP,1\n2026-11-20,S3,DAP,200\n",
		KindReceipts: "date,supplier,product,quantity\n2026-11-08,Depot,DAP,100\n",
	})
	res := Reconcile(b)
	if got := count(res, NegStock); got != 2 {
		t.Fatalf("want two separate negative episodes (3 Nov, then 20 Nov after a receipt cleared it), got %d: %v", got, codes(res))
	}
	e, _ := find(res, NegStock)
	if e.Date != "2026-11-03" || e.Kg != 250 || e.Severity != High || e.Ref != "S1" {
		t.Errorf("first negative = %+v", e)
	}
	if !strings.Contains(e.Message, "5 bags") {
		t.Errorf("message should say how many bags: %q", e.Message)
	}
	p := productLine(t, res, "DAP")
	if !p.WentNegative || p.Status != "negative" || p.ClosingKg != (60+100-266)*50 {
		t.Errorf("DAP = %+v", p)
	}
}

func TestNamedBatchWrongWhileProductHasStock(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,batch,quantity\nMOP,M1,40\n",
		KindReceipts: "date,supplier,product,batch,quantity\n2026-11-15,Depot,MOP,M2,20\n",
		KindSales:    "date,txn,product,batch,quantity\n2026-11-10,S1,MOP,M2,5\n",
	})
	res := Reconcile(b)
	e, ok := find(res, BatchNegative)
	if !ok {
		t.Fatalf("want BATCH_NEGATIVE, got %v", codes(res))
	}
	if e.Severity != Medium || e.Batch != "M2" || e.Kg != 250 || !strings.Contains(e.Message, "first received on 2026-11-15") {
		t.Errorf("batch negative = %+v", e)
	}
	if _, neg := find(res, NegStock); neg {
		t.Error("the product as a whole never ran out, so there is no NEG_STOCK")
	}
	if m2 := batchLine(t, res, "MOP", "M2"); m2.LowestKg != -250 || m2.LowestDate != "2026-11-10" || m2.ClosingKg != 750 {
		t.Errorf("M2 = %+v", m2)
	}
}

func TestUnknownBatch(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening: "product,batch,quantity\nMOP,M1,40\n",
		KindSales:   "date,txn,product,batch,quantity\n2026-11-10,S9,MOP,ZZ9,6\n",
	})
	res := Reconcile(b)
	e, ok := find(res, UnknownBatch)
	if !ok || e.Severity != High || e.Ref != "S9" || e.Kg != 300 {
		t.Fatalf("unknown batch = %+v (%v)", e, codes(res))
	}
	if _, dup := find(res, BatchNegative); dup {
		t.Error("an unknown batch is reported once, as unknown, not again as negative")
	}
	if z := batchLine(t, res, "MOP", "ZZ9"); z.ClosingKg != -300 {
		t.Errorf("ZZ9 = %+v", z)
	}
	if p := productLine(t, res, "MOP"); p.ClosingKg != 1700 {
		t.Errorf("MOP closing = %d", p.ClosingKg)
	}
}

func TestUnacknowledgedReceiptIsTheGap(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,quantity\nUrea,100\n",
		KindReceipts: "date,supplier,invoice,product,quantity,pos ack\n2026-11-24,Depot,INV-9,Urea,200,no\n",
	})
	res := Reconcile(b)
	p := productLine(t, res, "UREA")
	if p.UnacknowledgedKg != 9000 || p.GapKg != 9000 || p.PosClosingKg != 4500 || p.ClosingKg != 13500 {
		t.Errorf("UREA = %+v", p)
	}
	if _, ok := find(res, Unacknowledged); !ok {
		t.Error("want UNACKNOWLEDGED")
	}
	gap, ok := find(res, RegisterPosGap)
	if !ok || !strings.Contains(gap.Message, "9,000 kg received but not acknowledged") {
		t.Errorf("gap should be explained by the unacknowledged receipt: %+v", gap)
	}
	if !p.PosOpeningAssumed {
		t.Error("with no PoS opening imported, the register opening is assumed and flagged")
	}
	if _, ok := find(res, PosOpeningUnset); !ok {
		t.Error("want POS_OPENING_UNSET")
	}
}

func TestGapPartsAlwaysSumToTheGap(t *testing.T) {
	b, err := Example()
	if err != nil {
		t.Fatal(err)
	}
	b.PosStock = append(b.PosStock[:0], PosStock{Product: "UREA", OpeningKg: 4500, HasOpening: true, ClosingKg: 5000, HasClosing: true},
		PosStock{Product: "DAP", ClosingKg: 3500, HasClosing: true})
	res := Reconcile(b)
	for _, p := range res.Products {
		if sum := p.OpeningDiffKg + p.UnacknowledgedKg + p.UnexplainedKg; sum != p.GapKg {
			t.Errorf("%s: parts %d + %d + %d = %d, gap %d", p.Product, p.OpeningDiffKg, p.UnacknowledgedKg, p.UnexplainedKg, sum, p.GapKg)
		}
		if p.HasReported && p.ClosingKg-p.GapKg != p.ReportedClosingKg {
			t.Errorf("%s: gap is not measured against the reported PoS figure", p.Product)
		}
	}
	if u := productLine(t, res, "UREA"); u.OpeningDiffKg != 900 {
		t.Errorf("opening difference = %d", u.OpeningDiffKg)
	}
}

func TestPhysicalCountByProductAndByBatch(t *testing.T) {
	byProduct := book(t, map[string]string{
		KindOpening:  "product,batch,quantity\nDAP,D1,10\nDAP,D2,10\n",
		KindPhysical: "product,quantity\nDAP,18\n",
	})
	res := Reconcile(byProduct)
	e, ok := find(res, PhysicalShort)
	if !ok || e.Kg != -100 || e.Batch != "" || e.Severity != High {
		t.Fatalf("short by product = %+v (%v)", e, codes(res))
	}
	if p := productLine(t, res, "DAP"); !p.HasPhysical || p.VarianceKg != -100 || p.Status != "drift" {
		t.Errorf("DAP = %+v", p)
	}

	byBatch := book(t, map[string]string{
		KindOpening:  "product,batch,quantity\nDAP,D1,10\nDAP,D2,10\n",
		KindPhysical: "product,batch,quantity\nDAP,D1,8\nDAP,D2,12\n",
	})
	res = Reconcile(byBatch)
	if count(res, PhysicalShort) != 1 || count(res, PhysicalExcess) != 1 {
		t.Fatalf("want one short and one excess batch, got %v", codes(res))
	}
	if d1 := batchLine(t, res, "DAP", "D1"); d1.VarianceKg != -100 || !d1.HasPhysical {
		t.Errorf("D1 = %+v", d1)
	}
	// The product as a whole counts right, and a batch-level count is not
	// reported a second time at product level.
	if p := productLine(t, res, "DAP"); p.VarianceKg != 0 {
		t.Errorf("DAP = %+v", p)
	}
}

func TestOverCapIsPerTransactionAndOffByDefault(t *testing.T) {
	files := map[string]string{
		KindOpening: "product,quantity\nUrea,500\n",
		KindSales:   "date,txn,product,quantity\n2026-11-02,S1,Urea,30\n2026-11-02,S1,Urea,25\n2026-11-03,S2,Urea,50\n",
	}
	b := book(t, files)
	if res := Reconcile(b); count(res, OverCap) != 0 {
		t.Error("the bags-per-sale check is off until the dealer sets it")
	}
	b.Params.MaxBagsPerSale = 50
	res := Reconcile(b)
	if count(res, OverCap) != 1 {
		t.Fatalf("S1 (55 bags over two lines) is over 50; S2 (exactly 50) is not: %v", codes(res))
	}
	if e, _ := find(res, OverCap); e.Ref != "S1" || e.Kg != 55*45 {
		t.Errorf("over cap = %+v", e)
	}
}

func TestPartBagAndDuplicate(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening: "product,quantity\nUrea,100\n",
		KindSales:   "date,txn,product,quantity,unit\n2026-11-02,S1,Urea,50,kg\n2026-11-03,S2,Urea,2,bags\n2026-11-03,S2,Urea,2,bags\n2026-11-03,S2,Urea,2,bags\n2026-11-04,,Urea,1,bags\n2026-11-04,,Urea,1,bags\n",
	})
	res := Reconcile(b)
	if e, ok := find(res, PartBag); !ok || e.Ref != "S1" || e.Severity != Low {
		t.Errorf("part bag = %+v", e)
	}
	if count(res, DuplicateSale) != 1 {
		t.Errorf("a line seen three times is reported once, and lines with no transaction id are not called duplicates: %v", codes(res))
	}
}

func TestCertificateOfSource(t *testing.T) {
	b := book(t, map[string]string{
		KindReceipts: "date,supplier,invoice,product,quantity\n" +
			"2026-11-02,Depot A,I1,Urea,10\n" + // covered
			"2026-11-03,depot  a,I2,DAP,10\n" + // covered, spelling differs
			"2026-11-04,Depot A,I3,MOP,10\n" + // source, wrong product
			"2026-11-05,Depot C,I4,Urea,10\n" + // not a source
			"2026-11-06,,I5,Urea,10\n" + // no supplier
			"2026-11-07,Depot B,I6,SSP,10\n", // certificate lapsed
	})
	res := Reconcile(b)
	if count(res, NoSource) != 0 {
		t.Error("with no certificates on file the check is off")
	}
	b.OForms = []OForm{
		{Supplier: "Depot A", Products: []string{"UREA", "DAP"}},
		{Supplier: "Depot B", Products: []string{}, ValidTo: "2026-11-01"},
	}
	res = Reconcile(b)
	got := map[string]string{}
	for _, e := range res.Exceptions {
		if e.Code == NoSource {
			got[e.Ref] = e.Message
		}
	}
	if len(got) != 4 {
		t.Fatalf("want I3..I6 flagged, got %v", got)
	}
	for ref, want := range map[string]string{"I3": "not for MOP", "I4": "not among the sources", "I5": "names no supplier", "I6": "ran to 2026-11-01"} {
		if !strings.Contains(got[ref], want) {
			t.Errorf("%s: %q should contain %q", ref, got[ref], want)
		}
	}
}

func TestOutOfPeriodRowsLeftOut(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,quantity\nUrea,10\n",
		KindSales:    "date,txn,product,quantity\n2026-10-31,OLD,Urea,5\n2026-11-02,S1,Urea,1\n2026-12-01,NEW,Urea,5\n",
		KindReceipts: "date,product,quantity\n2026-12-02,Urea,5\n",
	})
	res := Reconcile(b)
	if count(res, OutOfPeriod) != 3 {
		t.Fatalf("out of period = %v", codes(res))
	}
	if p := productLine(t, res, "UREA"); p.SoldKg != 45 || p.ReceivedKg != 0 {
		t.Errorf("rows outside the period should be left out: %+v", p)
	}
	// With no period set, the span of the data is used and nothing is left out.
	b.From, b.To = "", ""
	res = Reconcile(b)
	if count(res, OutOfPeriod) != 0 || res.From != "2026-10-31" || res.To != "2026-12-02" {
		t.Errorf("derived period %s..%s, %v", res.From, res.To, codes(res))
	}
}

func TestTolerance(t *testing.T) {
	b := book(t, map[string]string{
		KindOpening:  "product,quantity\nUrea,10\n",
		KindPhysical: "product,quantity,unit\nUrea,449,kg\n",
	})
	if res := Reconcile(b); count(res, PhysicalShort) != 1 {
		t.Fatal("1 kg short is short when the tolerance is exact")
	}
	b.Params.ToleranceKg = 1
	if res := Reconcile(b); count(res, PhysicalShort) != 0 || productLine(t, res, "UREA").Status != "ok" {
		t.Error("1 kg short is within a 1 kg tolerance")
	}
}

func TestDayRegisterRunsToTheClosing(t *testing.T) {
	b, err := Example()
	if err != nil {
		t.Fatal(err)
	}
	res := Reconcile(b)
	last := map[string]DayLine{}
	for _, d := range res.Days {
		if prev, ok := last[d.Product]; ok {
			if d.OpeningKg != prev.ClosingKg {
				t.Errorf("%s %s opens at %d, previous day closed at %d", d.Product, d.Date, d.OpeningKg, prev.ClosingKg)
			}
			if d.Date <= prev.Date {
				t.Errorf("%s days out of order: %s after %s", d.Product, d.Date, prev.Date)
			}
		}
		last[d.Product] = d
	}
	for _, p := range res.Products {
		if l, ok := last[p.Product]; ok && l.ClosingKg != p.ClosingKg {
			t.Errorf("%s register ends at %d, product closing %d", p.Product, l.ClosingKg, p.ClosingKg)
		}
	}
}

// The worked example shipped in the tool and described on the Pages site:
// these are the findings the explainer promises.
func TestWorkedExample(t *testing.T) {
	b, err := Example()
	if err != nil {
		t.Fatal(err)
	}
	res := Reconcile(b)
	if res.Counts[High] != 5 || res.Counts[Medium] != 10 || res.Counts[Low] != 0 {
		t.Errorf("counts = %v: %v", res.Counts, codes(res))
	}
	u := productLine(t, res, "UREA")
	if u.ClosingKg != 14535 || u.GapKg != 9360 || u.UnacknowledgedKg != 9000 || u.UnexplainedKg != 360 || u.Status != "drift" {
		t.Errorf("UREA = %+v", u)
	}
	d := productLine(t, res, "DAP")
	if !d.WentNegative || d.ClosingKg != 3100 || d.GapKg != -400 {
		t.Errorf("DAP = %+v", d)
	}
	m := productLine(t, res, "MOP")
	if m.GapKg != 0 || m.VarianceKg != -100 || m.ClosingKg != 2950 {
		t.Errorf("MOP = %+v", m)
	}
	if res.Exceptions[0].Severity != High || res.Exceptions[len(res.Exceptions)-1].Severity == High {
		t.Error("exceptions should be worst first")
	}
}

func TestExports(t *testing.T) {
	b, _ := Example()
	res := Reconcile(b)
	var reg, rec, exc bytes.Buffer
	if err := WriteRegisterCSV(&reg, b, res); err != nil {
		t.Fatal(err)
	}
	if err := WriteReconciliationCSV(&rec, res); err != nil {
		t.Fatal(err)
	}
	if err := WriteExceptionsCSV(&exc, res); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"UREA,2026-11-24,10035,9000,Krishi Wholesale Depot KWD/1262,0,0,19035,423 bags",
		"DAP,2026-11-03,2000,0,,2250,1,-250,-5 bags",
		"UREA,period total,5400,27000,,17865,,14535,323 bags",
	} {
		if !strings.Contains(reg.String(), want) {
			t.Errorf("register export lacks %q", want)
		}
	}
	if !strings.Contains(rec.String(), "UREA,all,5400,27000,17865,14535,5535,5175,9360,9000,14535,0,drift") {
		t.Errorf("reconciliation export:\n%s", rec.String())
	}
	if lines := strings.Count(exc.String(), "\n"); lines != len(res.Exceptions)+1 {
		t.Errorf("exceptions export has %d lines for %d exceptions", lines, len(res.Exceptions))
	}
}

func TestEmptyBook(t *testing.T) {
	res := Reconcile(NewBook())
	if !res.Clean || len(res.Products) != 0 || res.Exceptions == nil || res.Days == nil {
		t.Errorf("empty = %+v", res)
	}
}
