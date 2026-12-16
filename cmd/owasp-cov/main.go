package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/elda27/vibe-planet/internal/owaspcov"
)

const defaultDocsRelDir = "docs/security"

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
	fmt.Fprintf(os.Stderr, `owasp-cov: Manage OWASP Top 10 & ASVS perspectives in docs/security/ and auto-link unit/E2E tests.

Usage:
  go run ./cmd/owasp-cov <command> [flags]

Commands:
  sync     Scan tests for @owasp/@asvs annotations and update all catalogs + README in docs/security/
  check    Verify all catalogs are in sync, all tags are valid, no skipped-only items, and thresholds pass
  report   Print OWASP Top 10 & ASVS coverage summary (text or json, or --uncovered)

Common Flags:
  --root <dir>           Repository root directory (default ".")
  --dir <path>           Directory containing security catalog Markdown docs (default %q)
`, defaultDocsRelDir)
}

func resolvePaths(rootFlag, dirFlag string) (string, string, error) {
	absRoot, err := filepath.Abs(rootFlag)
	if err != nil {
		return "", "", err
	}
	docsDir := dirFlag
	if !filepath.IsAbs(docsDir) {
		docsDir = filepath.Join(absRoot, docsDir)
	}
	return absRoot, docsDir, nil
}

func runSync(args []string) int {
	fs := flag.NewFlagSet("sync", flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	dir := fs.String("dir", defaultDocsRelDir, "security docs directory")
	_ = fs.Parse(args)

	absRoot, docsDir, err := resolvePaths(*root, *dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	report, changed, err := owaspcov.SyncSuite(absRoot, docsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sync failed: %v\n", err)
		return 1
	}

	if len(changed) > 0 {
		fmt.Printf("Updated %d file(s): %s\n\n", len(changed), strings.Join(changed, ", "))
	} else {
		fmt.Printf("Already up to date: %s\n\n", docsDir)
	}
	fmt.Print(owaspcov.FormatSuiteText(report))

	if len(report.UnknownTags) > 0 {
		fmt.Fprintln(os.Stderr, "\nERROR: Unknown @owasp/@asvs tags found (not defined in docs/security/):")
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
	dir := fs.String("dir", defaultDocsRelDir, "security docs directory")
	minCov := fs.Float64("min-coverage", 0, "minimum required overall coverage percentage (0-100)")
	_ = fs.Parse(args)

	absRoot, docsDir, err := resolvePaths(*root, *dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	res, err := owaspcov.CheckSuite(absRoot, docsDir, owaspcov.CheckOptions{
		MinCoverage: *minCov,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "check failed: %v\n", err)
		return 1
	}

	fmt.Print(owaspcov.FormatSuiteText(res.Report))
	if !res.OK() {
		fmt.Fprintln(os.Stderr, "\nOWASP/ASVS coverage check FAILED:")
		for _, r := range res.Reasons {
			fmt.Fprintf(os.Stderr, "  - %s\n", r)
		}
		return 1
	}
	fmt.Println("\nOWASP/ASVS coverage check PASSED.")
	return 0
}

func runReport(args []string) int {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	dir := fs.String("dir", defaultDocsRelDir, "security docs directory")
	format := fs.String("format", "text", "output format: text or json")
	uncoveredOnly := fs.Bool("uncovered", false, "print only uncovered / skipped-only perspectives")
	standard := fs.String("standard", "", "optional filter: top10 or asvs")
	_ = fs.Parse(args)

	absRoot, docsDir, err := resolvePaths(*root, *dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	suite, _, _, _, err := owaspcov.AnalyzeSuite(absRoot, docsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "report failed: %v\n", err)
		return 1
	}

	if *standard != "" {
		want := strings.ToLower(strings.TrimSpace(*standard))
		filtered := make([]owaspcov.Report, 0, len(suite.Catalogs))
		for _, c := range suite.Catalogs {
			if strings.Contains(strings.ToLower(c.File), want) {
				filtered = append(filtered, c)
			}
		}
		suite.Catalogs = filtered
	}

	if *format == "json" {
		out, err := owaspcov.FormatSuiteJSON(suite)
		if err != nil {
			fmt.Fprintf(os.Stderr, "json marshal failed: %v\n", err)
			return 1
		}
		fmt.Println(out)
		return 0
	}

	if *uncoveredOnly {
		count := 0
		for _, rep := range suite.Catalogs {
			for _, pr := range rep.Perspectives {
				if pr.Status == owaspcov.StatusUncovered || pr.Status == owaspcov.StatusSkipped {
					fmt.Printf("[%s] (%s) %s — %s\n", pr.Perspective.ID, pr.Perspective.Priority, pr.Perspective.EngineScope, pr.Perspective.TestItem)
					count++
				}
			}
		}
		if count == 0 {
			fmt.Println("All applicable OWASP/ASVS perspectives are covered!")
		}
		return 0
	}

	fmt.Print(owaspcov.FormatSuiteText(suite))
	return 0
}
