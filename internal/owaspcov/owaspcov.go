package owaspcov

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	SummaryStartMarker = "<!-- OWASP-COVERAGE-SUMMARY:START -->"
	SummaryEndMarker   = "<!-- OWASP-COVERAGE-SUMMARY:END -->"
)

type Status string

const (
	StatusCovered   Status = "covered"
	StatusUncovered Status = "uncovered"
	StatusSkipped   Status = "skipped"
	StatusNA        Status = "na"
)

type Category struct {
	Code  string `json:"code"`
	Title string `json:"title"`
}

type Perspective struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Layer       string `json:"layer"`
	Priority    string `json:"priority"`
	IsNA        bool   `json:"is_na"`
	NAReason    string `json:"na_reason,omitempty"`
}

type Catalog struct {
	Categories   []Category
	Perspectives []Perspective
	ByID         map[string]Perspective
}

type TestRef struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // "go" or "e2e"
	Name    string `json:"name"`
	File    string `json:"file"` // slash-separated path relative to repoRoot
	Line    int    `json:"line"`
	Skipped bool   `json:"skipped"`
}

type PerspectiveReport struct {
	Perspective Perspective `json:"perspective"`
	Status      Status      `json:"status"`
	Tests       []TestRef   `json:"tests"`
}

type CategorySummary struct {
	Code            string  `json:"code"`
	Title           string  `json:"title"`
	Total           int     `json:"total"`
	Applicable      int     `json:"applicable"`
	Covered         int     `json:"covered"`
	SkippedOnly     int     `json:"skipped_only"`
	Uncovered       int     `json:"uncovered"`
	NA              int     `json:"na"`
	CoveragePercent float64 `json:"coverage_percent"`
}

type Report struct {
	Total           int                 `json:"total"`
	Applicable      int                 `json:"applicable"`
	Covered         int                 `json:"covered"`
	SkippedOnly     int                 `json:"skipped_only"`
	Uncovered       int                 `json:"uncovered"`
	NA              int                 `json:"na"`
	CoveragePercent float64             `json:"coverage_percent"`
	GoTestLinks     int                 `json:"go_test_links"`
	E2ETestLinks    int                 `json:"e2e_test_links"`
	Categories      []CategorySummary   `json:"categories"`
	Perspectives    []PerspectiveReport `json:"perspectives"`
	UnknownTags     []TestRef           `json:"unknown_tags"`
}

type CheckOptions struct {
	MinCoverage float64
}

type CheckResult struct {
	Report      Report
	NeedsSync   bool
	Reasons     []string
	RenderedDoc string
}

func (c CheckResult) OK() bool {
	return len(c.Reasons) == 0
}

var (
	reCategoryHeading = regexp.MustCompile(`^#{2,4}\s+(A\d{2})(?::\d{4})?\s*(?:[-–—:]\s*(.+))?$`)
	rePerspectiveID   = regexp.MustCompile(`\bOWASP-A\d{2}-\d{2,3}\b`)
	reOwaspTagLine    = regexp.MustCompile(`(?i)@owasp\b[:\s]*(.*)$`)
	rePlaywrightCall  = regexp.MustCompile(`^\s*test(?:\.(skip|fixme|only))?\s*\(\s*`)
)

// ParseCatalog extracts OWASP categories and perspective rows from a Markdown catalog document.
func ParseCatalog(markdown string) (Catalog, error) {
	cat := Catalog{
		ByID: make(map[string]Perspective),
	}
	seenCat := make(map[string]bool)
	var currentCat string

	scanner := bufio.NewScanner(strings.NewReader(markdown))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if m := reCategoryHeading.FindStringSubmatch(line); m != nil {
			code := strings.ToUpper(m[1])
			title := strings.TrimSpace(m[2])
			if title == "" {
				title = code
			}
			currentCat = code
			if !seenCat[code] {
				seenCat[code] = true
				cat.Categories = append(cat.Categories, Category{
					Code:  code,
					Title: title,
				})
			}
			continue
		}

		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := splitMarkdownRow(line)
		if len(cells) < 6 {
			continue
		}
		idMatch := rePerspectiveID.FindString(cells[0])
		if idMatch == "" {
			continue
		}
		if _, dup := cat.ByID[idMatch]; dup {
			return Catalog{}, fmt.Errorf("duplicate OWASP perspective ID %q in catalog", idMatch)
		}

		catCode := currentCat
		if catCode == "" {
			// Derive Axx from OWASP-Axx-yy
			if parts := strings.Split(idMatch, "-"); len(parts) >= 2 {
				catCode = parts[1]
				if !seenCat[catCode] {
					seenCat[catCode] = true
					cat.Categories = append(cat.Categories, Category{Code: catCode, Title: catCode})
				}
			}
		}

		statusCell := strings.ToUpper(strings.TrimSpace(cells[4]))
		isNA := strings.Contains(statusCell, "N/A")
		naReason := ""
		if isNA {
			naReason = strings.TrimSpace(cells[5])
			if naReason == "" || naReason == "-" {
				naReason = "N/A"
			}
		}

		p := Perspective{
			ID:          idMatch,
			Category:    catCode,
			Description: strings.TrimSpace(cells[1]),
			Layer:       strings.TrimSpace(cells[2]),
			Priority:    strings.TrimSpace(cells[3]),
			IsNA:        isNA,
			NAReason:    naReason,
		}
		cat.Perspectives = append(cat.Perspectives, p)
		cat.ByID[idMatch] = p
	}
	if err := scanner.Err(); err != nil {
		return Catalog{}, err
	}
	if len(cat.Perspectives) == 0 {
		return Catalog{}, errors.New("no OWASP perspectives found in markdown catalog")
	}
	return cat, nil
}

// AnalyzeRepo parses the catalog doc and scans all Go unit tests and Playwright E2E specs in repoRoot.
func AnalyzeRepo(repoRoot, docPath string) (Report, error) {
	rawDoc, err := os.ReadFile(docPath)
	if err != nil {
		return Report{}, fmt.Errorf("read catalog %s: %w", docPath, err)
	}
	cat, err := ParseCatalog(string(rawDoc))
	if err != nil {
		return Report{}, err
	}
	refs, err := ScanTests(repoRoot)
	if err != nil {
		return Report{}, err
	}
	return BuildReport(cat, refs), nil
}

// ScanTests scans Go *_test.go files (via AST) and Playwright *.spec.ts files for @owasp annotations.
func ScanTests(repoRoot string) ([]TestRef, error) {
	var refs []TestRef
	skipDirs := map[string]bool{
		".git":              true,
		"node_modules":      true,
		"dist":              true,
		"bin":               true,
		"vendor":            true,
		"test-results":      true,
		"playwright-report": true,
		".agents":           true,
	}

	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		switch {
		case strings.HasSuffix(d.Name(), "_test.go"):
			goRefs, err := scanGoTestFile(path, rel)
			if err != nil {
				return fmt.Errorf("scan %s: %w", rel, err)
			}
			refs = append(refs, goRefs...)
		case strings.HasSuffix(d.Name(), ".spec.ts") || strings.HasSuffix(d.Name(), ".test.ts"):
			e2eRefs, err := scanPlaywrightFile(path, rel)
			if err != nil {
				return fmt.Errorf("scan %s: %w", rel, err)
			}
			refs = append(refs, e2eRefs...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sortTestRefs(refs)
	return refs, nil
}

func scanGoTestFile(absPath, relPath string) ([]TestRef, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	var refs []TestRef
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name == nil {
			continue
		}
		name := fn.Name.Name
		if !strings.HasPrefix(name, "Test") && !strings.HasPrefix(name, "Fuzz") {
			continue
		}

		fnLine := fset.Position(fn.Pos()).Line
		fnSkipped := hasUnconditionalGoSkip(fn.Body)

		// 1. Doc comments directly attached to func Test*
		if fn.Doc != nil {
			for _, id := range extractIDsFromCommentGroup(fn.Doc) {
				refs = append(refs, TestRef{
					ID:      id,
					Kind:    "go",
					Name:    name,
					File:    relPath,
					Line:    fnLine,
					Skipped: fnSkipped,
				})
			}
		}

		// 2. Leading comments immediately above t.Run("subtest", ...) inside the function body
		if fn.Body == nil {
			continue
		}
		fnStart := fn.Body.Pos()
		fnEnd := fn.Body.End()

		// Collect comments inside the function body
		var bodyComments []*ast.CommentGroup
		for _, cg := range file.Comments {
			if cg.Pos() > fnStart && cg.End() < fnEnd {
				bodyComments = append(bodyComments, cg)
			}
		}
		if len(bodyComments) == 0 {
			continue
		}

		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Run" || len(call.Args) < 2 {
				return true
			}
			subName := extractStringArg(call.Args[0])
			if subName == "" {
				return true
			}

			callLine := fset.Position(call.Pos()).Line
			subSkipped := fnSkipped
			if lit, ok := call.Args[1].(*ast.FuncLit); ok && !subSkipped {
				subSkipped = hasUnconditionalGoSkip(lit.Body)
			}

			for _, cg := range bodyComments {
				endLine := fset.Position(cg.End()).Line
				// Directly above t.Run (adjacent or 1 blank line)
				if endLine >= callLine-2 && endLine < callLine {
					for _, id := range extractIDsFromCommentGroup(cg) {
						refs = append(refs, TestRef{
							ID:      id,
							Kind:    "go",
							Name:    name + "/" + subName,
							File:    relPath,
							Line:    callLine,
							Skipped: subSkipped,
						})
					}
				}
			}
			return true
		})
	}
	return refs, nil
}

func hasUnconditionalGoSkip(body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}
	for _, stmt := range body.List {
		exprStmt, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := exprStmt.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		switch sel.Sel.Name {
		case "Skip", "SkipNow", "Skipf":
			return true
		}
	}
	return false
}

func extractStringArg(expr ast.Expr) string {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	unquoted, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return unquoted
}

func extractIDsFromCommentGroup(cg *ast.CommentGroup) []string {
	if cg == nil {
		return nil
	}
	var ids []string
	seen := make(map[string]bool)
	for _, c := range cg.List {
		for _, id := range extractIDsFromText(c.Text) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func extractIDsFromText(text string) []string {
	m := reOwaspTagLine.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return rePerspectiveID.FindAllString(m[1], -1)
}

func scanPlaywrightFile(absPath, relPath string) ([]TestRef, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}

	var refs []TestRef
	var pendingIDs []string
	seenPending := make(map[string]bool)

	resetPending := func() {
		pendingIDs = nil
		clear(seenPending)
	}

	lines := strings.Split(string(data), "\n")
	for i, rawLine := range lines {
		lineNum := i + 1
		trimmed := strings.TrimSpace(rawLine)

		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			for _, id := range extractIDsFromText(trimmed) {
				if !seenPending[id] {
					seenPending[id] = true
					pendingIDs = append(pendingIDs, id)
				}
			}
			continue
		}

		if len(pendingIDs) > 0 {
			if modifier, title, ok := parsePlaywrightTestLine(rawLine); ok {
				skipped := modifier == "skip" || modifier == "fixme"
				for _, id := range pendingIDs {
					refs = append(refs, TestRef{
						ID:      id,
						Kind:    "e2e",
						Name:    "E2E: " + title,
						File:    relPath,
						Line:    lineNum,
						Skipped: skipped,
					})
				}
			}
			resetPending()
		}
	}

	return refs, nil
}

// BuildReport combines parsed catalog perspectives and scanned test references into a coverage report.
func BuildReport(cat Catalog, refs []TestRef) Report {
	byID := make(map[string][]TestRef)
	var unknown []TestRef

	for _, ref := range refs {
		if _, exists := cat.ByID[ref.ID]; !exists {
			unknown = append(unknown, ref)
			continue
		}
		byID[ref.ID] = append(byID[ref.ID], ref)
	}
	sortTestRefs(unknown)

	catIndex := make(map[string]int, len(cat.Categories))
	catSummaries := make([]CategorySummary, len(cat.Categories))
	for i, c := range cat.Categories {
		catIndex[c.Code] = i
		catSummaries[i] = CategorySummary{
			Code:  c.Code,
			Title: c.Title,
		}
	}

	report := Report{
		UnknownTags: unknown,
	}

	for _, p := range cat.Perspectives {
		linked := deduplicateRefs(byID[p.ID])
		sortTestRefs(linked)

		for _, r := range linked {
			if r.Kind == "e2e" {
				report.E2ETestLinks++
			} else {
				report.GoTestLinks++
			}
		}

		var st Status
		switch {
		case p.IsNA:
			st = StatusNA
		case len(linked) == 0:
			st = StatusUncovered
		case hasActiveTest(linked):
			st = StatusCovered
		default:
			st = StatusSkipped
		}

		report.Perspectives = append(report.Perspectives, PerspectiveReport{
			Perspective: p,
			Status:      st,
			Tests:       linked,
		})

		report.Total++
		idx, hasCat := catIndex[p.Category]
		if hasCat {
			catSummaries[idx].Total++
		}

		switch st {
		case StatusNA:
			report.NA++
			if hasCat {
				catSummaries[idx].NA++
			}
		case StatusCovered:
			report.Applicable++
			report.Covered++
			if hasCat {
				catSummaries[idx].Applicable++
				catSummaries[idx].Covered++
			}
		case StatusSkipped:
			report.Applicable++
			report.SkippedOnly++
			if hasCat {
				catSummaries[idx].Applicable++
				catSummaries[idx].SkippedOnly++
			}
		case StatusUncovered:
			report.Applicable++
			report.Uncovered++
			if hasCat {
				catSummaries[idx].Applicable++
				catSummaries[idx].Uncovered++
			}
		}
	}

	if report.Applicable > 0 {
		report.CoveragePercent = float64(report.Covered) * 100.0 / float64(report.Applicable)
	}
	for i := range catSummaries {
		if catSummaries[i].Applicable > 0 {
			catSummaries[i].CoveragePercent = float64(catSummaries[i].Covered) * 100.0 / float64(catSummaries[i].Applicable)
		}
	}
	report.Categories = catSummaries
	return report
}

// RenderMarkdown updates the auto-generated summary block and the status/linked-test columns of each perspective row.
func RenderMarkdown(origMarkdown, docPath, repoRoot string, report Report) (string, error) {
	byID := make(map[string]PerspectiveReport, len(report.Perspectives))
	for _, pr := range report.Perspectives {
		byID[pr.Perspective.ID] = pr
	}

	docDir := filepath.Dir(docPath)

	// 1. Rewrite perspective table rows in place
	lines := strings.Split(origMarkdown, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := splitMarkdownRow(trimmed)
		if len(cells) < 6 {
			continue
		}
		idMatch := rePerspectiveID.FindString(cells[0])
		if idMatch == "" {
			continue
		}
		pr, ok := byID[idMatch]
		if !ok {
			continue
		}

		cells[0] = "`" + idMatch + "`"
		cells[4] = formatStatusBadge(pr.Status)
		if pr.Status == StatusNA {
			cells[5] = pr.Perspective.NAReason
		} else {
			cells[5] = formatLinkedTestsCell(pr.Tests, docDir, repoRoot)
		}
		lines[i] = "| " + strings.Join(cells, " | ") + " |"
	}
	updated := strings.Join(lines, "\n")

	// 2. Replace summary block between markers
	startIdx := strings.Index(updated, SummaryStartMarker)
	endIdx := strings.Index(updated, SummaryEndMarker)
	if startIdx < 0 || endIdx < 0 || endIdx < startIdx {
		return "", fmt.Errorf("catalog markdown must contain %s and %s markers", SummaryStartMarker, SummaryEndMarker)
	}

	summaryBlock := buildSummaryMarkdown(report)
	var b strings.Builder
	b.WriteString(updated[:startIdx+len(SummaryStartMarker)])
	b.WriteString("\n")
	b.WriteString(summaryBlock)
	b.WriteString("\n")
	b.WriteString(updated[endIdx:])
	return b.String(), nil
}

// SyncRepo scans tests, updates docPath in place, and returns the coverage report and whether the file changed.
func SyncRepo(repoRoot, docPath string) (Report, bool, error) {
	rawDoc, err := os.ReadFile(docPath)
	if err != nil {
		return Report{}, false, fmt.Errorf("read catalog %s: %w", docPath, err)
	}
	orig := string(rawDoc)
	cat, err := ParseCatalog(orig)
	if err != nil {
		return Report{}, false, err
	}
	refs, err := ScanTests(repoRoot)
	if err != nil {
		return Report{}, false, err
	}
	report := BuildReport(cat, refs)
	rendered, err := RenderMarkdown(orig, docPath, repoRoot, report)
	if err != nil {
		return Report{}, false, err
	}
	changed := rendered != orig
	if changed {
		if err := os.WriteFile(docPath, []byte(rendered), 0o644); err != nil {
			return Report{}, false, fmt.Errorf("write catalog %s: %w", docPath, err)
		}
	}
	return report, changed, nil
}

// CheckSync validates catalog consistency, unknown tags, skipped-only perspectives, doc sync, and min coverage.
func CheckSync(repoRoot, docPath string, opts CheckOptions) (CheckResult, error) {
	rawDoc, err := os.ReadFile(docPath)
	if err != nil {
		return CheckResult{}, fmt.Errorf("read catalog %s: %w", docPath, err)
	}
	orig := string(rawDoc)
	cat, err := ParseCatalog(orig)
	if err != nil {
		return CheckResult{}, err
	}
	refs, err := ScanTests(repoRoot)
	if err != nil {
		return CheckResult{}, err
	}
	report := BuildReport(cat, refs)
	rendered, err := RenderMarkdown(orig, docPath, repoRoot, report)
	if err != nil {
		return CheckResult{}, err
	}

	res := CheckResult{
		Report:      report,
		NeedsSync:   rendered != orig,
		RenderedDoc: rendered,
	}

	if len(report.UnknownTags) > 0 {
		for _, u := range report.UnknownTags {
			res.Reasons = append(res.Reasons, fmt.Sprintf("unknown @owasp ID %q in %s:%d (%s)", u.ID, u.File, u.Line, u.Name))
		}
	}
	if report.SkippedOnly > 0 {
		for _, pr := range report.Perspectives {
			if pr.Status == StatusSkipped {
				res.Reasons = append(res.Reasons, fmt.Sprintf("perspective %s is linked only to skipped test(s)", pr.Perspective.ID))
			}
		}
	}
	if res.NeedsSync {
		res.Reasons = append(res.Reasons, fmt.Sprintf("%s is out of sync with test annotations; run `go run ./cmd/owasp-cov sync`", filepath.ToSlash(docPath)))
	}
	if opts.MinCoverage > 0 && report.CoveragePercent+1e-9 < opts.MinCoverage {
		res.Reasons = append(res.Reasons, fmt.Sprintf("OWASP coverage %.1f%% is below required minimum %.1f%%", report.CoveragePercent, opts.MinCoverage))
	}
	return res, nil
}

// FormatSummaryText renders a concise CLI summary report.
func FormatSummaryText(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OWASP Coverage: %d/%d (%.1f%%) %s | Uncovered: %d | Skipped-only: %d | N/A: %d\n",
		r.Covered, r.Applicable, r.CoveragePercent, progressBar(r.CoveragePercent, 10),
		r.Uncovered, r.SkippedOnly, r.NA)
	fmt.Fprintf(&b, "Linked Tests:   %d total (Go Unit: %d, Playwright E2E: %d)\n",
		r.GoTestLinks+r.E2ETestLinks, r.GoTestLinks, r.E2ETestLinks)
	b.WriteString("\nBy Category:\n")
	for _, c := range r.Categories {
		fmt.Fprintf(&b, "  %-3s %-40s %2d/%-2d (%5.1f%%)  uncovered=%d\n",
			c.Code, truncateStr(c.Title, 40), c.Covered, c.Applicable, c.CoveragePercent, c.Uncovered)
	}
	var uncovered []PerspectiveReport
	for _, pr := range r.Perspectives {
		if pr.Status == StatusUncovered || pr.Status == StatusSkipped {
			uncovered = append(uncovered, pr)
		}
	}
	if len(uncovered) > 0 {
		b.WriteString("\nUncovered / Needs Attention:\n")
		for _, pr := range uncovered {
			fmt.Fprintf(&b, "  [%s] (%s) %s\n", pr.Perspective.ID, pr.Perspective.Priority, pr.Perspective.Description)
		}
	}
	return b.String()
}

// FormatJSON marshals a Report as indented JSON.
func FormatJSON(r Report) (string, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func buildSummaryMarkdown(r Report) string {
	var b strings.Builder
	b.WriteString("### カバレッジサマリー (Auto-Generated)\n\n")
	fmt.Fprintf(&b, "- **総合カバレッジ**: `%d / %d` (**%.1f%%**) `%s`\n",
		r.Covered, r.Applicable, r.CoveragePercent, progressBar(r.CoveragePercent, 10))
	fmt.Fprintf(&b, "- **内訳**: ✅ Covered `%d` / ⬜ Uncovered `%d` / ⚠️ Skipped `%d` / ➖ N/A `%d`\n",
		r.Covered, r.Uncovered, r.SkippedOnly, r.NA)
	fmt.Fprintf(&b, "- **自動紐付けテスト数**: `%d` 件（Go Unit: `%d`, Playwright E2E: `%d`）\n\n",
		r.GoTestLinks+r.E2ETestLinks, r.GoTestLinks, r.E2ETestLinks)

	b.WriteString("| OWASP カテゴリ | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, c := range r.Categories {
		cov := "-"
		if c.Applicable > 0 {
			cov = fmt.Sprintf("**%.1f%%**", c.CoveragePercent)
		}
		fmt.Fprintf(&b, "| %s - %s | %d | %d | %d | %d | %s |\n",
			c.Code, c.Title, c.Applicable, c.Covered, c.Uncovered+c.SkippedOnly, c.NA, cov)
	}

	var uncovered []PerspectiveReport
	for _, pr := range r.Perspectives {
		if pr.Status == StatusUncovered || pr.Status == StatusSkipped {
			uncovered = append(uncovered, pr)
		}
	}
	if len(uncovered) > 0 {
		b.WriteString("\n#### 未カバー / 要対応観点\n\n")
		for _, pr := range uncovered {
			fmt.Fprintf(&b, "- `%s` (%s / %s): %s\n",
				pr.Perspective.ID, pr.Perspective.Priority, pr.Perspective.Layer, pr.Perspective.Description)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatStatusBadge(st Status) string {
	switch st {
	case StatusCovered:
		return "✅ Covered"
	case StatusSkipped:
		return "⚠️ Skipped"
	case StatusNA:
		return "➖ N/A"
	default:
		return "⬜ Uncovered"
	}
}

func formatLinkedTestsCell(refs []TestRef, docDir, repoRoot string) string {
	if len(refs) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		absTarget := filepath.Join(repoRoot, filepath.FromSlash(ref.File))
		relLink, err := filepath.Rel(docDir, absTarget)
		if err != nil {
			relLink = ref.File
		}
		relLink = filepath.ToSlash(relLink)
		label := strings.ReplaceAll(ref.Name, "|", `\|`)
		link := fmt.Sprintf("[`%s`](%s#L%d)", label, relLink, ref.Line)
		if ref.Skipped {
			link += " *(skipped)*"
		}
		parts = append(parts, link)
	}
	return strings.Join(parts, "<br>")
}

func parsePlaywrightTestLine(rawLine string) (modifier string, title string, ok bool) {
	loc := rePlaywrightCall.FindStringSubmatchIndex(rawLine)
	if loc == nil {
		return "", "", false
	}
	if loc[2] >= 0 && loc[3] >= 0 {
		modifier = rawLine[loc[2]:loc[3]]
	}
	rest := rawLine[loc[1]:]
	if len(rest) < 2 {
		return "", "", false
	}
	quote := rest[0]
	if quote != '\'' && quote != '"' && quote != '`' {
		return "", "", false
	}
	var b strings.Builder
	escaped := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == quote {
			t := strings.TrimSpace(b.String())
			if t == "" {
				return "", "", false
			}
			return modifier, t, true
		}
		b.WriteByte(ch)
	}
	return "", "", false
}

func splitMarkdownRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteString(`\|`)
			i++
			continue
		}
		if s[i] == '|' {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	out = append(out, strings.TrimSpace(cur.String()))
	return out
}

func hasActiveTest(refs []TestRef) bool {
	for _, r := range refs {
		if !r.Skipped {
			return true
		}
	}
	return false
}

func deduplicateRefs(refs []TestRef) []TestRef {
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(refs))
	out := make([]TestRef, 0, len(refs))
	for _, r := range refs {
		key := fmt.Sprintf("%s|%s|%d|%s", r.File, r.Name, r.Line, r.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func sortTestRefs(refs []TestRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].File != refs[j].File {
			return refs[i].File < refs[j].File
		}
		if refs[i].Line != refs[j].Line {
			return refs[i].Line < refs[j].Line
		}
		if refs[i].Name != refs[j].Name {
			return refs[i].Name < refs[j].Name
		}
		return refs[i].ID < refs[j].ID
	})
}

func progressBar(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	filled := int((pct/100.0)*float64(width) + 0.5)
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}
