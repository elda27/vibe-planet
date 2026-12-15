package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elda27/vibe-planet/internal/owaspcov"
)

const defaultDocRelPath = "docs/security/owasp-test-coverage.md"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	sub := os.Args[1]
	switch sub {
	case "sync":
		os.Exit(runSync(os.Args[2:]))
	case "check":
		os.Exit(runCheck(os.Args[2:]))
	case "report":
		os.Exit(runReport(os.Args[2:]))
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", sub)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `owasp-cov: Manage OWASP test perspectives in Markdown and auto-link unit/E2E tests.

Usage:
  go run ./cmd/owasp-cov <command> [flags]

Commands:
  sync     Scan tests for @owasp annotations and update the Markdown catalog
  check    Verify Markdown catalog is in sync, all @owasp tags are valid, and thresholds pass
  report   Print OWASP coverage summary (text or json)

Common Flags:
  --root <dir>           Repository root directory (default ".")
  --doc <path>           Path to OWASP catalog Markdown (default %q)
`, defaultDocRelPath)
}

func resolvePaths(rootFlag, docFlag string) (string, string, error) {
	absRoot, err := filepath.Abs(rootFlag)
	if err != nil {
		return "", "", err
	}
	docPath := docFlag
	if !filepath.IsAbs(docPath) {
		docPath = filepath.Join(absRoot, docPath)
	}
	return absRoot, docPath, nil
}

func runSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	doc := fs.String("doc", defaultDocRelPath, "OWASP catalog markdown path")
	_ = fs.Parse(args)

	absRoot, docPath, err := resolvePaths(*root, *doc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	report, changed, err := owaspcov.SyncRepo(absRoot, docPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sync failed: %v\n", err)
		return 1
	}

	if changed {
		fmt.Printf("Updated %s\n\n", docPath)
	} else {
		fmt.Printf("Already up to date: %s\n\n", docPath)
	}
	fmt.Print(owaspcov.FormatSummaryText(report))

	if len(report.UnknownTags) > 0 {
		fmt.Fprintln(os.Stderr, "\nERROR: Unknown @owasp tags found (not defined in catalog):")
		for _, u := range report.UnknownTags {
			fmt.Fprintf(os.Stderr, "  - %s at %s:%d (%s)\n", u.ID, u.File, u.Line, u.Name)
		}
		return 1
	}
	return 0
}

func runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	doc := fs.String("doc", defaultDocRelPath, "OWASP catalog markdown path")
	minCov := fs.Float64("min-coverage", 0, "minimum required OWASP coverage percentage (0-100)")
	_ = fs.Parse(args)

	absRoot, docPath, err := resolvePaths(*root, *doc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	res, err := owaspcov.CheckSync(absRoot, docPath, owaspcov.CheckOptions{
		MinCoverage: *minCov,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "check failed: %v\n", err)
		return 1
	}

	fmt.Print(owaspcov.FormatSummaryText(res.Report))
	if !res.OK() {
		fmt.Fprintln(os.Stderr, "\nOWASP coverage check FAILED:")
		for _, r := range res.Reasons {
			fmt.Fprintf(os.Stderr, "  - %s\n", r)
		}
		return 1
	}
	fmt.Println("\nOWASP coverage check PASSED.")
	return 0
}

func runReport(args []string) int {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	doc := fs.String("doc", defaultDocRelPath, "OWASP catalog markdown path")
	format := fs.String("format", "text", "output format: text or json")
	uncoveredOnly := fs.Bool("uncovered", false, "print only uncovered / skipped-only perspectives")
	_ = fs.Parse(args)

	absRoot, docPath, err := resolvePaths(*root, *doc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	report, err := owaspcov.AnalyzeRepo(absRoot, docPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "report failed: %v\n", err)
		return 1
	}

	if *format == "json" {
		out, err := owaspcov.FormatJSON(report)
		if err != nil {
			fmt.Fprintf(os.Stderr, "json marshal failed: %v\n", err)
			return 1
		}
		fmt.Println(out)
		return 0
	}

	if *uncoveredOnly {
		count := 0
		for _, pr := range report.Perspectives {
			if pr.Status == owaspcov.StatusUncovered || pr.Status == owaspcov.StatusSkipped {
				fmt.Printf("[%s] (%s / %s) %s\n", pr.Perspective.ID, pr.Perspective.Priority, pr.Perspective.Layer, pr.Perspective.Description)
				count++
			}
		}
		if count == 0 {
			fmt.Println("All applicable OWASP perspectives are covered!")
		}
		return 0
	}

	fmt.Print(owaspcov.FormatSummaryText(report))
	return 0
}
