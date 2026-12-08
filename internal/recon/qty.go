// Package recon reconciles a fertilizer retailer's stock as the DBT PoS device
// sees it against the stock register the dealer keeps under the Fertiliser
// (Control) Order, per product and per batch, and flags the drift before an
// inspector does.
//
// Everything here is pure: no files, no network, no clock except where a
// caller passes one in. Quantities are whole kilograms held in an int64, never
// a binary float, so a register that balances on paper balances here too.
package recon

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Unit is how a quantity was written in an imported file.
type Unit string

const (
	Bags Unit = "bags"
	Kg   Unit = "kg"
	MT   Unit = "mt"
)

// ParseUnit reads a unit column. Blank means bags, because that is how a
// counter sale is counted.
func ParseUnit(raw string) (Unit, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "bag", "bags", "nos", "no", "number":
		return Bags, nil
	case "kg", "kgs", "kilogram", "kilograms":
		return Kg, nil
	case "mt", "t", "tonne", "tonnes", "ton", "tons", "metric tonne", "metric tonnes":
		return MT, nil
	}
	return "", fmt.Errorf("%q is not a unit: use bags, kg or mt", raw)
}

// ParseKg turns a quantity in a unit into whole kilograms, exactly.
//
// A quantity in tonnes is read as a decimal string, never through a float, so
// 0.045 MT is exactly 45 kg. Anything that does not land on a whole kilogram is
// refused rather than rounded: fertilizer is sold by the bag, and a fraction of
// a kilogram in a PoS export is a typing error worth seeing.
func ParseKg(raw string, unit Unit, bagKg int64) (int64, error) {
	text := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if text == "" {
		return 0, errors.New("the quantity is blank")
	}
	whole, frac, hasDot := strings.Cut(text, ".")
	if strings.HasPrefix(whole, "-") || strings.HasPrefix(whole, "+") {
		return 0, fmt.Errorf("%q: give the quantity without a sign", raw)
	}
	if whole == "" {
		whole = "0"
	}
	for _, part := range []string{whole, frac} {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, fmt.Errorf("%q is not a number", raw)
			}
		}
	}
	if hasDot && frac == "" {
		frac = "0"
	}
	frac = strings.TrimRight(frac, "0")

	var scale int64
	var places int
	switch unit {
	case MT:
		scale, places = 1000, 3
	case Kg:
		scale, places = 1, 0
	case Bags:
		if bagKg <= 0 {
			return 0, errors.New("this product has no bag weight set, so a quantity in bags cannot be converted: set it under Products, or import in kg or MT")
		}
		scale, places = bagKg, 0
	default:
		return 0, fmt.Errorf("unknown unit %q", unit)
	}
	if len(frac) > places {
		if unit == Bags {
			return 0, fmt.Errorf("%q: a quantity in bags must be a whole number of bags", raw)
		}
		return 0, fmt.Errorf("%q %s is not a whole number of kilograms", raw, unit)
	}
	for len(frac) < places {
		frac += "0"
	}
	if len(whole) > 12 {
		return 0, fmt.Errorf("%q is far too large to be a stock quantity", raw)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	var f int64
	if frac != "" {
		f, _ = strconv.ParseInt(frac, 10, 64)
	}
	if unit == MT {
		return w*scale + f, nil
	}
	return w * scale, nil
}

// FormatKg writes kilograms the way a register line reads: "1,350 kg".
func FormatKg(kg int64) string {
	sign := ""
	if kg < 0 {
		sign, kg = "-", -kg
	}
	digits := strconv.FormatInt(kg, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + b.String() + " kg"
}

// Bagsf describes kilograms as bags of a product: "30 bags", or
// "30 bags + 20 kg" when the figure does not land on a whole bag.
func Bagsf(kg, bagKg int64) string {
	if bagKg <= 0 {
		return ""
	}
	sign := ""
	if kg < 0 {
		sign, kg = "-", -kg
	}
	bags, rest := kg/bagKg, kg%bagKg
	if rest == 0 {
		return fmt.Sprintf("%s%d bags", sign, bags)
	}
	return fmt.Sprintf("%s%d bags + %d kg", sign, bags, rest)
}

// ParseDate accepts the ISO form and the day-first forms Indian PoS and
// spreadsheet exports use, and returns the canonical YYYY-MM-DD, which sorts as
// text in date order.
func ParseDate(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", errors.New("the date is blank")
	}
	// A timestamp column ("2026-11-03 10:42:11") is read by its date.
	if i := strings.IndexAny(text, " T"); i > 0 {
		text = text[:i]
	}
	for _, layout := range []string{"2006-01-02", "02-01-2006", "02/01/2006", "2-1-2006", "2/1/2006", "02.01.2006", "02-Jan-2006", "2-Jan-2006", "02 Jan 2006"} {
		if t, err := time.Parse(layout, text); err == nil {
			if t.Year() < 2000 || t.Year() > 2100 {
				return "", fmt.Errorf("%q is outside the years this tool reconciles", raw)
			}
			return t.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("%q is not a date: use YYYY-MM-DD or DD-MM-YYYY", raw)
}
