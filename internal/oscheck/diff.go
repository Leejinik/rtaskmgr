package oscheck

import (
	"fmt"
	"sort"
	"strings"
)

// DiffClass is how one row compares between two reports of the same server.
type DiffClass string

const (
	DiffSame     DiffClass = "same"
	DiffVolatile DiffClass = "volatile" // differs, but the row changes between runs anyway
	DiffMismatch DiffClass = "mismatch"
	DiffOnlyA    DiffClass = "onlyA"
	DiffOnlyB    DiffClass = "onlyB"
	DiffIntended DiffClass = "intended" // a fix of a known script bug (Item.Corrected)
)

// Diff is one compared row. A and B are masked values.
type Diff struct {
	Key   string    `json:"key"`
	Class DiffClass `json:"class"`
	A     string    `json:"a,omitempty"`
	B     string    `json:"b,omitempty"`
	What  string    `json:"what,omitempty"` // which field differs: status / result / note
	Why   string    `json:"why,omitempty"`  // for intended differences: the correction
}

// DiffResult is the whole comparison.
type DiffResult struct {
	Rows     []Diff `json:"rows"`
	Same     int    `json:"same"`
	Volatile int    `json:"volatile"` // volatile rows, equal or not
	Mismatch int    `json:"mismatch"` // includes rows present on one side only
	Intended int    `json:"intended"`
}

// CompareOptions narrows a comparison.
type CompareOptions struct {
	Section     int  // only rows of this section (0 = all)
	ItemsOnly   bool // skip the header and the module list
}

// Compare checks two reports of the same server row by row — status, unmasked
// value and note — plus the header and every module's version and service state.
// Volatile rows (and the start time) are counted apart whether or not they match.
func Compare(a, b *Report) DiffResult { return CompareWith(a, b, CompareOptions{}) }

// CompareWith is Compare with options. b may be a built-in check: rows it marks
// as corrected count as intended differences in the corrected fields only.
func CompareWith(a, b *Report, o CompareOptions) DiffResult {
	var res DiffResult
	put := func(d Diff, volatile bool) {
		switch {
		case d.Class == DiffSame && volatile:
			res.Volatile++
		case d.Class == DiffSame:
			res.Same++
		case d.Class == DiffVolatile:
			res.Volatile++
		case d.Class == DiffIntended:
			res.Intended++
		default:
			res.Mismatch++
		}
		res.Rows = append(res.Rows, d)
	}
	field := func(key, va, vb string, volatile bool) {
		d := Diff{Key: key, Class: DiffSame, A: va, B: vb}
		if va != vb {
			d.Class = DiffMismatch
			if volatile {
				d.Class = DiffVolatile
			}
		}
		put(d, volatile)
	}
	if !o.ItemsOnly {
		field("header:date", a.Date, b.Date, false)
		field("header:host", a.Host, b.Host, false)
		field("header:role", a.Role, b.Role, false)
		field("header:startTime", a.StartTime, b.StartTime, true)
	}

	ai, bi := map[string]Item{}, map[string]Item{}
	var keys []string
	for _, it := range a.Items {
		if o.Section != 0 && it.Section != o.Section {
			continue
		}
		ai[it.Key] = it
		keys = append(keys, it.Key)
	}
	for _, it := range b.Items {
		if o.Section != 0 && it.Section != o.Section {
			continue
		}
		if _, ok := ai[it.Key]; !ok {
			keys = append(keys, it.Key)
		}
		bi[it.Key] = it
	}
	for _, k := range keys {
		x, okA := ai[k]
		y, okB := bi[k]
		switch {
		case !okB:
			put(Diff{Key: k, Class: DiffOnlyA, A: firstLine(x.Result, 80)}, false)
			continue
		case !okA:
			d := Diff{Key: k, Class: DiffOnlyB, B: firstLine(y.Result, 80)}
			if corrected(y, "presence") {
				d.Class, d.Why = DiffIntended, y.Corrected
			}
			put(d, false)
			continue
		}
		d := Diff{Key: k, Class: DiffSame, A: firstLine(x.Result, 80), B: firstLine(y.Result, 80)}
		var real, fixed []string
		check := func(name string, differs bool) {
			if !differs {
				return
			}
			if corrected(y, name) || corrected(x, name) {
				fixed = append(fixed, name)
			} else {
				real = append(real, name)
			}
		}
		check("status", x.Status != y.Status)
		check("result", x.RawResult() != y.RawResult())
		check("note", x.Note != y.Note)
		check("key", x.RawKeyOrKey() != y.RawKeyOrKey())
		switch {
		case len(real) > 0:
			d.What = strings.Join(real, ",")
			if x.Status != y.Status && contains(real, "status") {
				d.What = fmt.Sprintf("status %s→%s", x.Status, y.Status) + strings.TrimPrefix(d.What, "status")
			}
			d.Class = DiffMismatch
			// A volatile row differing only in its value is expected to move.
			if x.Volatile && len(real) == 1 && real[0] == "result" {
				d.Class = DiffVolatile
			}
		case len(fixed) > 0:
			d.What, d.Class, d.Why = strings.Join(fixed, ","), DiffIntended, y.Corrected+x.Corrected
		}
		put(d, x.Volatile && d.Class != DiffIntended)
	}

	if o.ItemsOnly {
		return res
	}
	am, bm := map[string]Module{}, map[string]Module{}
	var mods []string
	for _, m := range a.Modules {
		am[m.Name] = m
		mods = append(mods, m.Name)
	}
	for _, m := range b.Modules {
		if _, ok := am[m.Name]; !ok {
			mods = append(mods, m.Name)
		}
		bm[m.Name] = m
	}
	sort.Strings(mods)
	for _, n := range mods {
		x, okA := am[n]
		y, okB := bm[n]
		k := "module:" + n
		switch {
		case !okB:
			put(Diff{Key: k, Class: DiffOnlyA, A: x.VersionText}, false)
		case !okA:
			put(Diff{Key: k, Class: DiffOnlyB, B: y.VersionText}, false)
		default:
			field(k, x.Dir+"|"+x.VersionText+"|"+x.Service+"|"+x.Port, y.Dir+"|"+y.VersionText+"|"+y.Service+"|"+y.Port, false)
		}
	}
	return res
}

func corrected(it Item, field string) bool {
	return contains(it.CorrectedFields, field)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
