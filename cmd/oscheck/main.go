// Command oscheck turns MK119 field check reports (mk119_service_check.sh HTML)
// into JSON and compares them. It is the command-line face of internal/oscheck,
// usable without the GUI:
//
//	oscheck json [-rules f.json] report.html        > report.json
//	oscheck diff a.html b.html                      same server, two runs: exit 1 on mismatch
//	oscheck cluster [-rules f.json] s1.html s2.html  servers of one cluster
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"rtaskmgr/internal/oscheck"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	rulesPath := fs.String("rules", "", "extra rule file (JSON) merged over the built-in rules")
	asJSON := fs.Bool("json", false, "diff/cluster: print JSON instead of a table")
	fs.Parse(os.Args[2:])
	rules := oscheck.DefaultRules()
	if *rulesPath != "" {
		b, err := os.ReadFile(*rulesPath)
		die(err)
		extra, err := oscheck.ParseRules(b)
		die(err)
		rules = rules.Merge(extra)
	}
	args := fs.Args()
	switch os.Args[1] {
	case "json":
		if len(args) != 1 {
			usage()
		}
		r := load(args[0])
		r.Apply(rules)
		emit(r)
	case "diff":
		if len(args) != 2 {
			usage()
		}
		d := oscheck.Compare(load(args[0]), load(args[1]))
		if *asJSON {
			emit(d)
		} else {
			for _, row := range d.Rows {
				if row.Class == oscheck.DiffSame {
					continue
				}
				fmt.Printf("%-9s %-42s %-14s A=%q B=%q\n", row.Class, row.Key, row.What, row.A, row.B)
			}
			fmt.Printf("일치 %d · 변하는 항목 %d · 불일치 %d (전체 %d)\n", d.Same, d.Volatile, d.Mismatch, len(d.Rows))
		}
		if d.Mismatch > 0 {
			os.Exit(1)
		}
	case "cluster":
		if len(args) < 2 {
			usage()
		}
		var reps []*oscheck.Report
		var all []oscheck.Finding
		for _, p := range args {
			r := load(p)
			r.Apply(rules)
			reps = append(reps, r)
			all = append(all, r.Findings...)
		}
		all = append(all, oscheck.CompareCluster(reps, rules)...)
		if *asJSON {
			emit(map[string]any{"summary": oscheck.Summarize(all), "findings": all})
			return
		}
		fmt.Println(oscheck.Summarize(all))
		for _, f := range all {
			fmt.Printf("%-8s %-10s %-40s %s %s\n", f.Severity, f.Host, f.Key, f.Message, f.Value)
		}
	default:
		usage()
	}
}

func load(p string) *oscheck.Report {
	b, err := os.ReadFile(p)
	die(err)
	r, err := oscheck.Parse(b)
	die(err)
	for _, w := range r.Warnings {
		fmt.Fprintf(os.Stderr, "%s: 형식 다름: %s\n", p, w)
	}
	return r
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	die(enc.Encode(v))
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  oscheck json    [-rules f.json] report.html
  oscheck diff    [-json] a.html b.html
  oscheck cluster [-rules f.json] [-json] s1.html s2.html ...`)
	os.Exit(2)
}
