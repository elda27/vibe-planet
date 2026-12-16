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
	IndexStartMarker   = "<!-- OWASP-INDEX-SUMMARY:START -->"
	IndexEndMarker     = "<!-- OWASP-INDEX-SUMMARY:END -->"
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
	OriginalRef string `json:"original_ref"`
	EngineScope string `json:"engine_scope"`
	TestItem    string `json:"test_item"`
	Priority    string `json:"priority"`
	IsNA        bool   `json:"is_na"`
	NAReason    string `json:"na_reason,omitempty"`
}

type Catalog struct {
	Title        string
	FilePath     string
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

type PrioritySummary struct {
	Priority   string `json:"priority"`
	Applicable int    `json:"applicable"`
	Covered    int    `json:"covered"`
}

type Report struct {
	Title           string              `json:"title,omitempty"`
	File            string              `json:"file,omitempty"`
	Total           int                 `json:"total"`
	Applicable      int                 `json:"applicable"`
	Covered         int                 `json:"covered"`
	SkippedOnly     int                 `json:"skipped_only"`
	Uncovered       int                 `json:"uncovered"`
	NA              int                 `json:"na"`
	CoveragePercent float64             `json:"coverage_percent"`
	GoTestLinks     int                 `json:"go_test_links"`
	E2ETestLinks    int                 `json:"e2e_test_links"`
	Priorities      []PrioritySummary   `json:"priorities,omitempty"`
	Categories      []CategorySummary   `json:"categories"`
	Perspectives    []PerspectiveReport `json:"perspectives"`
	UnknownTags     []TestRef           `json:"unknown_tags,omitempty"`
}

type SuiteReport struct {
	Total           int       `json:"total"`
	Applicable      int       `json:"applicable"`
	Covered         int       `json:"covered"`
	SkippedOnly     int       `json:"skipped_only"`
	Uncovered       int       `json:"uncovered"`
	NA              int       `json:"na"`
	CoveragePercent float64   `json:"coverage_percent"`
	GoTestLinks     int       `json:"go_test_links"`
	E2ETestLinks    int       `json:"e2e_test_links"`
	Catalogs        []Report  `json:"catalogs"`
	UnknownTags     []TestRef `json:"unknown_tags"`
}

type CheckOptions struct {
	MinCoverage float64
}

type SuiteCheckResult struct {
	Report         SuiteReport
	OutOfSyncFiles []string
	Reasons        []string
}

func (c SuiteCheckResult) OK() bool {
	return len(c.Reasons) == 0
}

var (
	reCategoryHeading = regexp.MustCompile(`^#{2,4}\s+([AV]\d{2})(?::\d{4})?\s*(?:[-–—:]\s*(.+))?$`)
	rePerspectiveID   = regexp.MustCompile(`\b(?:OWASP-A\d{2}-\d{2,3}|ASVS-V\d{2}-\d{2,3})\b`)
	reOwaspTagLine    = regexp.MustCompile(`(?i)@(?:owasp|asvs)\b[:\s]*(.*)$`)
	rePlaywrightCall  = regexp.MustCompile(`^\s*test(?:\.(skip|fixme|only))?\s*\(\s*`)
)

// ParseCatalog extracts title, categories, and 7-column perspective rows from a Markdown catalog document.
func ParseCatalog(markdown string) (Catalog, error) {
	cat := Catalog{
		ByID: make(map[string]Perspective),
	}
	seenCat := make(map[string]bool)
	var currentCat string

	scanner := bufio.NewScanner(strings.NewReader(markdown))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if cat.Title == "" && strings.HasPrefix(line, "# ") {
			cat.Title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			continue
		}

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
		if len(cells) < 7 {
			continue
		}
		idMatch := rePerspectiveID.FindString(cells[0])
		if idMatch == "" {
			continue
		}
		if _, dup := cat.ByID[idMatch]; dup {
			return Catalog{}, fmt.Errorf("duplicate perspective ID %q in catalog", idMatch)
		}

		catCode := currentCat
		if catCode == "" {
			if parts := strings.Split(idMatch, "-"); len(parts) >= 2 {
				catCode = parts[1]
				if !seenCat[catCode] {
					seenCat[catCode] = true
					cat.Categories = append(cat.Categories, Category{Code: catCode, Title: catCode})
				}
			}
		}

		statusCell := strings.ToUpper(strings.TrimSpace(cells[5]))
		isNA := strings.Contains(statusCell, "N/A")
		naReason := ""
		if isNA {
			naReason = strings.TrimSpace(cells[6])
			if naReason == "" || naReason == "-" {
				naReason = "N/A"
			}
		}

		p := Perspective{
			ID:          idMatch,
			Category:    catCode,
			OriginalRef: strings.TrimSpace(cells[1]),
			EngineScope: strings.TrimSpace(cells[2]),
			TestItem:    strings.TrimSpace(cells[3]),
			Priority:    strings.TrimSpace(cells[4]),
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
		return Catalog{}, errors.New("no OWASP/ASVS perspectives found in markdown catalog")
	}
	return cat, nil
}

type discoveredSuite struct {
	catalogFiles []string
	indexFile    string
}

func discoverSuiteFiles(docsDir string) (discoveredSuite, error) {
	entries, err := os.ReadDir(docsDir)
	if err != nil {
		return discoveredSuite{}, fmt.Errorf("read security docs dir %s: %w", docsDir, err)
	}
	var out discoveredSuite
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		p := filepath.Join(docsDir, e.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			return discoveredSuite{}, err
		}
		content := string(data)
		if strings.Contains(content, SummaryStartMarker) && strings.Contains(content, SummaryEndMarker) {
			out.catalogFiles = append(out.catalogFiles, p)
		} else if strings.Contains(content, IndexStartMarker) && strings.Contains(content, IndexEndMarker) {
			out.indexFile = p
		}
	}
	// Deterministic ordering: owasp-top10.md first, then owasp-asvs.md, then alphabetical
	sort.Slice(out.catalogFiles, func(i, j int) bool {
		bi := filepath.Base(out.catalogFiles[i])
		bj := filepath.Base(out.catalogFiles[j])
		oi := catalogSortRank(bi)
		oj := catalogSortRank(bj)
		if oi != oj {
			return oi < oj
		}
		return bi < bj
	})
	if len(out.catalogFiles) == 0 {
		return discoveredSuite{}, fmt.Errorf("no catalog markdown files with %s found in %s", SummaryStartMarker, docsDir)
	}
	return out, nil
}

func catalogSortRank(base string) int {
	switch strings.ToLower(base) {
	case "owasp-top10.md":
		return 0
	case "owasp-asvs.md":
		return 1
	default:
		return 2
	}
}

// ScanTests scans Go *_test.go files (via AST) and Playwright *.spec.ts files for @owasp/@asvs annotations.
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

		if fn.Body == nil {
			continue
		}
		fnStart := fn.Body.Pos()
		fnEnd := fn.Body.End()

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

// BuildReport builds a single-catalog coverage report from parsed perspectives and matched test refs.
func BuildReport(cat Catalog, refs []TestRef) Report {
	byID := make(map[string][]TestRef)
	for _, ref := range refs {
		if _, exists := cat.ByID[ref.ID]; exists {
			byID[ref.ID] = append(byID[ref.ID], ref)
		}
	}

	catIndex := make(map[string]int, len(cat.Categories))
	catSummaries := make([]CategorySummary, len(cat.Categories))
	for i, c := range cat.Categories {
		catIndex[c.Code] = i
		catSummaries[i] = CategorySummary{
			Code:  c.Code,
			Title: c.Title,
		}
	}

	prioOrder := []string{}
	prioMap := map[string]*PrioritySummary{}

	report := Report{
		Title: cat.Title,
		File:  cat.FilePath,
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

		if st != StatusNA && p.Priority != "" {
			ps, ok := prioMap[p.Priority]
			if !ok {
				ps = &PrioritySummary{Priority: p.Priority}
				prioMap[p.Priority] = ps
				prioOrder = append(prioOrder, p.Priority)
			}
			ps.Applicable++
			if st == StatusCovered {
				ps.Covered++
			}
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

	sortPriorities(prioOrder)
	for _, key := range prioOrder {
		report.Priorities = append(report.Priorities, *prioMap[key])
	}
	return report
}

func sortPriorities(keys []string) {
	rank := map[string]int{
		"Critical": 0,
		"High":     1,
		"Medium":   2,
		"Low":      3,
		"L1":       10,
		"L2":       11,
		"L3":       12,
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, oki := rank[keys[i]]
		rj, okj := rank[keys[j]]
		if oki && okj {
			return ri < rj
		}
		if oki {
			return true
		}
		if okj {
			return false
		}
		return keys[i] < keys[j]
	})
}

// AnalyzeSuite parses all catalogs in docsDir and evaluates test coverage across the full suite.
func AnalyzeSuite(repoRoot, docsDir string) (SuiteReport, []Catalog, map[string]string, discoveredSuite, error) {
	disc, err := discoverSuiteFiles(docsDir)
	if err != nil {
		return SuiteReport{}, nil, nil, discoveredSuite{}, err
	}

	allIDs := make(map[string]string) // ID -> catalog rel file
	catalogs := make([]Catalog, 0, len(disc.catalogFiles))
	origContents := make(map[string]string, len(disc.catalogFiles)+1)

	for _, f := range disc.catalogFiles {
		raw, err := os.ReadFile(f)
		if err != nil {
			return SuiteReport{}, nil, nil, discoveredSuite{}, err
		}
		orig := string(raw)
		origContents[f] = orig

		cat, err := ParseCatalog(orig)
		if err != nil {
			return SuiteReport{}, nil, nil, discoveredSuite{}, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		relFile, err := filepath.Rel(repoRoot, f)
		if err != nil {
			relFile = f
		}
		cat.FilePath = filepath.ToSlash(relFile)

		for id := range cat.ByID {
			if prev, dup := allIDs[id]; dup {
				return SuiteReport{}, nil, nil, discoveredSuite{}, fmt.Errorf("duplicate perspective ID %q across %s and %s", id, prev, cat.FilePath)
			}
			allIDs[id] = cat.FilePath
		}
		catalogs = append(catalogs, cat)
	}

	if disc.indexFile != "" {
		raw, err := os.ReadFile(disc.indexFile)
		if err != nil {
			return SuiteReport{}, nil, nil, discoveredSuite{}, err
		}
		origContents[disc.indexFile] = string(raw)
	}

	refs, err := ScanTests(repoRoot)
	if err != nil {
		return SuiteReport{}, nil, nil, discoveredSuite{}, err
	}

	var unknown []TestRef
	for _, ref := range refs {
		if _, ok := allIDs[ref.ID]; !ok {
			unknown = append(unknown, ref)
		}
	}
	sortTestRefs(unknown)

	suite := SuiteReport{
		UnknownTags: unknown,
	}
	for _, cat := range catalogs {
		rep := BuildReport(cat, refs)
		suite.Catalogs = append(suite.Catalogs, rep)
		suite.Total += rep.Total
		suite.Applicable += rep.Applicable
		suite.Covered += rep.Covered
		suite.SkippedOnly += rep.SkippedOnly
		suite.Uncovered += rep.Uncovered
		suite.NA += rep.NA
		suite.GoTestLinks += rep.GoTestLinks
		suite.E2ETestLinks += rep.E2ETestLinks
	}
	if suite.Applicable > 0 {
		suite.CoveragePercent = float64(suite.Covered) * 100.0 / float64(suite.Applicable)
	}

	return suite, catalogs, origContents, disc, nil
}

// RenderCatalogMarkdown updates the summary block and status/linked-test columns of a catalog Markdown file.
func RenderCatalogMarkdown(origMarkdown, docPath, repoRoot string, report Report) (string, error) {
	byID := make(map[string]PerspectiveReport, len(report.Perspectives))
	for _, pr := range report.Perspectives {
		byID[pr.Perspective.ID] = pr
	}

	docDir := filepath.Dir(docPath)

	lines := strings.Split(origMarkdown, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := splitMarkdownRow(trimmed)
		if len(cells) < 7 {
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
		cells[5] = formatStatusBadge(pr.Status)
		if pr.Status == StatusNA {
			cells[6] = pr.Perspective.NAReason
		} else {
			cells[6] = formatLinkedTestsCell(pr.Tests, docDir, repoRoot)
		}
		lines[i] = "| " + strings.Join(cells, " | ") + " |"
	}
	updated := strings.Join(lines, "\n")

	startIdx := strings.Index(updated, SummaryStartMarker)
	endIdx := strings.Index(updated, SummaryEndMarker)
	if startIdx < 0 || endIdx < 0 || endIdx < startIdx {
		return "", fmt.Errorf("catalog markdown must contain %s and %s markers", SummaryStartMarker, SummaryEndMarker)
	}

	summaryBlock := buildCatalogSummaryMarkdown(report)
	var b strings.Builder
	b.WriteString(updated[:startIdx+len(SummaryStartMarker)])
	b.WriteString("\n")
	b.WriteString(summaryBlock)
	b.WriteString("\n")
	b.WriteString(updated[endIdx:])
	return b.String(), nil
}

// RenderIndexMarkdown updates docs/security/README.md between OWASP-INDEX-SUMMARY markers.
func RenderIndexMarkdown(origMarkdown, indexPath, repoRoot string, suite SuiteReport) (string, error) {
	startIdx := strings.Index(origMarkdown, IndexStartMarker)
	endIdx := strings.Index(origMarkdown, IndexEndMarker)
	if startIdx < 0 || endIdx < 0 || endIdx < startIdx {
		return "", fmt.Errorf("index markdown must contain %s and %s markers", IndexStartMarker, IndexEndMarker)
	}

	indexDir := filepath.Dir(indexPath)
	var b strings.Builder
	b.WriteString("### 統合カバレッジダッシュボード (Auto-Generated)\n\n")
	fmt.Fprintf(&b, "- **全体カバレッジ**: `%d / %d` (**%.1f%%**) `%s`（総観点 `%d` 件 / 対象外 N/A `%d` 件）\n",
		suite.Covered, suite.Applicable, suite.CoveragePercent, progressBar(suite.CoveragePercent, 10), suite.Total, suite.NA)
	fmt.Fprintf(&b, "- **自動紐付けテスト参照**: `%d` 件（Go Unit: `%d`, Playwright E2E: `%d`）\n\n",
		suite.GoTestLinks+suite.E2ETestLinks, suite.GoTestLinks, suite.E2ETestLinks)

	b.WriteString("| 規格 / ドキュメント | 総観点 | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, rep := range suite.Catalogs {
		absTarget := filepath.Join(repoRoot, filepath.FromSlash(rep.File))
		relLink, err := filepath.Rel(indexDir, absTarget)
		if err != nil {
			relLink = rep.File
		}
		relLink = filepath.ToSlash(relLink)
		if !strings.HasPrefix(relLink, ".") {
			relLink = "./" + relLink
		}
		title := rep.Title
		if title == "" {
			title = filepath.Base(rep.File)
		}
		cov := "-"
		if rep.Applicable > 0 {
			cov = fmt.Sprintf("**%.1f%%**", rep.CoveragePercent)
		}
		fmt.Fprintf(&b, "| [%s](%s) | %d | %d | %d | %d | %d | %s |\n",
			title, relLink, rep.Total, rep.Applicable, rep.Covered, rep.Uncovered+rep.SkippedOnly, rep.NA, cov)
	}

	var out strings.Builder
	out.WriteString(origMarkdown[:startIdx+len(IndexStartMarker)])
	out.WriteString("\n")
	out.WriteString(strings.TrimRight(b.String(), "\n"))
	out.WriteString("\n")
	out.WriteString(origMarkdown[endIdx:])
	return out.String(), nil
}

// SyncSuite scans tests once and updates all catalog files and README index in docsDir.
func SyncSuite(repoRoot, docsDir string) (SuiteReport, []string, error) {
	suite, _, origContents, disc, err := AnalyzeSuite(repoRoot, docsDir)
	if err != nil {
		return SuiteReport{}, nil, err
	}

	var changed []string
	for i, f := range disc.catalogFiles {
		rendered, err := RenderCatalogMarkdown(origContents[f], f, repoRoot, suite.Catalogs[i])
		if err != nil {
			return SuiteReport{}, nil, err
		}
		if rendered != origContents[f] {
			if err := os.WriteFile(f, []byte(rendered), 0o644); err != nil {
				return SuiteReport{}, nil, err
			}
			rel, _ := filepath.Rel(repoRoot, f)
			changed = append(changed, filepath.ToSlash(rel))
		}
	}

	if disc.indexFile != "" {
		rendered, err := RenderIndexMarkdown(origContents[disc.indexFile], disc.indexFile, repoRoot, suite)
		if err != nil {
			return SuiteReport{}, nil, err
		}
		if rendered != origContents[disc.indexFile] {
			if err := os.WriteFile(disc.indexFile, []byte(rendered), 0o644); err != nil {
				return SuiteReport{}, nil, err
			}
			rel, _ := filepath.Rel(repoRoot, disc.indexFile)
			changed = append(changed, filepath.ToSlash(rel))
		}
	}

	return suite, changed, nil
}

// CheckSuite validates all catalogs in docsDir, unknown tags, skipped-only perspectives, doc sync, and min coverage.
func CheckSuite(repoRoot, docsDir string, opts CheckOptions) (SuiteCheckResult, error) {
	suite, _, origContents, disc, err := AnalyzeSuite(repoRoot, docsDir)
	if err != nil {
		return SuiteCheckResult{}, err
	}

	res := SuiteCheckResult{Report: suite}

	for _, u := range suite.UnknownTags {
		res.Reasons = append(res.Reasons, fmt.Sprintf("unknown @owasp ID %q in %s:%d (%s)", u.ID, u.File, u.Line, u.Name))
	}

	for i, f := range disc.catalogFiles {
		rep := suite.Catalogs[i]
		for _, pr := range rep.Perspectives {
			if pr.Status == StatusSkipped {
				res.Reasons = append(res.Reasons, fmt.Sprintf("perspective %s (%s) is linked only to skipped test(s)", pr.Perspective.ID, rep.File))
			}
		}
		rendered, err := RenderCatalogMarkdown(origContents[f], f, repoRoot, rep)
		if err != nil {
			return SuiteCheckResult{}, err
		}
		if rendered != origContents[f] {
			rel, _ := filepath.Rel(repoRoot, f)
			relSlash := filepath.ToSlash(rel)
			res.OutOfSyncFiles = append(res.OutOfSyncFiles, relSlash)
			res.Reasons = append(res.Reasons, fmt.Sprintf("%s is out of sync with test annotations; run `go run ./cmd/owasp-cov sync`", relSlash))
		}
	}

	if disc.indexFile != "" {
		rendered, err := RenderIndexMarkdown(origContents[disc.indexFile], disc.indexFile, repoRoot, suite)
		if err != nil {
			return SuiteCheckResult{}, err
		}
		if rendered != origContents[disc.indexFile] {
			rel, _ := filepath.Rel(repoRoot, disc.indexFile)
			relSlash := filepath.ToSlash(rel)
			res.OutOfSyncFiles = append(res.OutOfSyncFiles, relSlash)
			res.Reasons = append(res.Reasons, fmt.Sprintf("%s is out of sync; run `go run ./cmd/owasp-cov sync`", relSlash))
		}
	}

	if opts.MinCoverage > 0 && suite.CoveragePercent+1e-9 < opts.MinCoverage {
		res.Reasons = append(res.Reasons, fmt.Sprintf("overall OWASP/ASVS coverage %.1f%% is below required minimum %.1f%%", suite.CoveragePercent, opts.MinCoverage))
	}
	return res, nil
}

// FormatSuiteText renders a readable CLI summary across all catalogs.
func FormatSuiteText(s SuiteReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Combined Security Coverage: %d/%d (%.1f%%) %s | Total: %d | Uncovered: %d | Skipped-only: %d | N/A: %d\n",
		s.Covered, s.Applicable, s.CoveragePercent, progressBar(s.CoveragePercent, 10),
		s.Total, s.Uncovered, s.SkippedOnly, s.NA)
	fmt.Fprintf(&b, "Linked Test References:     %d total (Go Unit: %d, Playwright E2E: %d)\n",
		s.GoTestLinks+s.E2ETestLinks, s.GoTestLinks, s.E2ETestLinks)

	for _, rep := range s.Catalogs {
		b.WriteString("\n")
		fmt.Fprintf(&b, "== %s (%s) ==\n", rep.Title, rep.File)
		fmt.Fprintf(&b, "   Coverage: %d/%d (%.1f%%) %s | Total: %d | Uncovered: %d | N/A: %d\n",
			rep.Covered, rep.Applicable, rep.CoveragePercent, progressBar(rep.CoveragePercent, 10),
			rep.Total, rep.Uncovered+rep.SkippedOnly, rep.NA)
		for _, c := range rep.Categories {
			cov := "  N/A "
			if c.Applicable > 0 {
				cov = fmt.Sprintf("%5.1f%%", c.CoveragePercent)
			}
			fmt.Fprintf(&b, "   %-3s %-42s %2d/%-2d (%s)  uncovered=%-2d na=%d\n",
				c.Code, truncateStr(c.Title, 42), c.Covered, c.Applicable, cov, c.Uncovered+c.SkippedOnly, c.NA)
		}
	}
	return b.String()
}

// FormatSuiteJSON marshals SuiteReport as indented JSON.
func FormatSuiteJSON(s SuiteReport) (string, error) {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func buildCatalogSummaryMarkdown(r Report) string {
	var b strings.Builder
	b.WriteString("### カバレッジサマリー (Auto-Generated)\n\n")
	fmt.Fprintf(&b, "- **対象内カバレッジ**: `%d / %d` (**%.1f%%**) `%s`（総観点 `%d` 件）\n",
		r.Covered, r.Applicable, r.CoveragePercent, progressBar(r.CoveragePercent, 10), r.Total)
	fmt.Fprintf(&b, "- **内訳**: ✅ Covered `%d` / ⬜ Uncovered `%d` / ⚠️ Skipped `%d` / ➖ N/A `%d`\n",
		r.Covered, r.Uncovered, r.SkippedOnly, r.NA)
	if len(r.Priorities) > 0 {
		parts := make([]string, 0, len(r.Priorities))
		for _, ps := range r.Priorities {
			parts = append(parts, fmt.Sprintf("%s `%d/%d`", ps.Priority, ps.Covered, ps.Applicable))
		}
		fmt.Fprintf(&b, "- **優先度 / Level 別**: %s\n", strings.Join(parts, " | "))
	}
	fmt.Fprintf(&b, "- **自動紐付けテスト参照数**: `%d` 件（Go Unit: `%d`, Playwright E2E: `%d`）\n\n",
		r.GoTestLinks+r.E2ETestLinks, r.GoTestLinks, r.E2ETestLinks)

	b.WriteString("| カテゴリ / 章 | 総観点 | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, c := range r.Categories {
		cov := "-"
		if c.Applicable > 0 {
			cov = fmt.Sprintf("**%.1f%%**", c.CoveragePercent)
		}
		fmt.Fprintf(&b, "| %s - %s | %d | %d | %d | %d | %d | %s |\n",
			c.Code, c.Title, c.Total, c.Applicable, c.Covered, c.Uncovered+c.SkippedOnly, c.NA, cov)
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
