package app

import (
	"fmt"
	"strings"
)

func displayPath(path string) string {
	return strings.NewReplacer("\n", "\\n", "\r", "\\r", "\t", "\\t").Replace(path)
}

func size(bytes int64) string {
	if bytes >= 1<<30 {
		return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
	}
	return fmt.Sprintf("%.2f MiB", float64(bytes)/(1<<20))
}

func (a *App) record(r Result) {
	if r.Message != "" {
		writer := a.Out
		if r.Status == "failed" || r.Status == "interrupted" {
			writer = a.Err
		}
		fmt.Fprintf(writer, "%s: %s: %s\n", r.Status, r.Message, displayPath(r.Path))
	}
	a.Rows = append(a.Rows, r)
}

func (a *App) report() {
	afterLabel, savingLabel := "After MiB", "Saved"
	if a.Config.DryRun {
		afterLabel, savingLabel = "Est. MiB", "Est.saved"
	}
	fmt.Fprintf(a.Out, "\n%-11s %12s %12s %9s  %s\n", "Status", "Before MiB", afterLabel, savingLabel, "File")
	counts := map[string]int{}
	var saved, input, output int64
	estimated := 0
	for _, row := range a.Rows {
		counts[row.Status]++
		before, after, percent := "-", "-", "-"
		if row.Before >= 0 {
			before = fmt.Sprintf("%.2f", float64(row.Before)/(1<<20))
		}
		if row.After >= 0 {
			after = fmt.Sprintf("%.2f", float64(row.After)/(1<<20))
		}
		if row.Before > 0 && row.After >= 0 {
			percent = fmt.Sprintf("%.1f%%", (1-float64(row.After)/float64(row.Before))*100)
			if row.Status == "compressed" {
				saved += row.Before - row.After
			}
			if row.Status == "candidate" {
				estimated++
				input += row.Before
				output += row.After
			}
		}
		fmt.Fprintf(a.Out, "%-11s %12s %12s %9s  %s\n", row.Status, before, after, percent, displayPath(row.Path))
	}
	if a.Config.DryRun {
		fmt.Fprintf(a.Out, "Dry-run summary: %d candidates, %d skipped, %d failed\n",
			counts["candidate"], counts["skipped"], counts["failed"])
		if a.Config.Remux {
			return
		}
		if estimated > 0 {
			fmt.Fprintf(a.Out, "Estimated totals for %d of %d candidates: %s before, %s after, %s saved\n",
				estimated, counts["candidate"], size(input), size(output), size(input-output))
		}
		if counts["candidate"] > estimated {
			fmt.Fprintf(a.Out, "Candidates without estimates: %d\n", counts["candidate"]-estimated)
		}
	} else if a.Config.Remux {
		fmt.Fprintf(a.Out, "Summary: %d remuxed, %d skipped, %d failed\n",
			counts["remuxed"], counts["skipped"], counts["failed"])
	} else {
		fmt.Fprintf(a.Out, "Summary: %d compressed, %d skipped, %d failed\nTotal saved: %s\n",
			counts["compressed"], counts["skipped"], counts["failed"], size(saved))
	}
}
