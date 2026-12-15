package kanban

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// IssueContext represents the fields of a Kanban task / GitHub issue exposed to CEL expressions.
type IssueContext struct {
	Title             string
	Description       string
	Status            string
	Priority          string
	Labels            []string
	Provider          string
	GitHubRepo        string
	GitHubIssueNumber int
	GitHubIssueState  string
	ParentTaskID      string
	ParentIssueNumber int
	ParentIssueTitle  string
}

// CELGenerateRequest carries structured filters and/or a natural language prompt for CEL synthesis.
type CELGenerateRequest struct {
	Prompt          string   `json:"prompt"`
	AvailableLabels []string `json:"available_labels"`
	IncludeLabels   []string `json:"include_labels"`
	ExcludeLabels   []string `json:"exclude_labels"`
	LabelPrefixes   []string `json:"label_prefixes"`
	MatchMode       string   `json:"match_mode"` // "all" (AND) | "any" (OR)
	Priorities      []string `json:"priorities"`
	Statuses        []string `json:"statuses"`
	OnlyOpen        bool     `json:"only_open"`
	OnlyGitHub      bool     `json:"only_github"`
	OnlyWithParent  bool     `json:"only_with_parent"`
	ParentIssue     int      `json:"parent_issue"`
	Repo            string   `json:"repo"`
}

// CELGenerateResult returns the auto-generated CEL expression and human-readable explanation.
type CELGenerateResult struct {
	CEL           string   `json:"cel"`
	Explanation   string   `json:"explanation"`
	MatchedLabels []string `json:"matched_labels"`
}

// ValidateCEL checks whether expr is a valid boolean CEL expression for IssueContext.
func ValidateCEL(expr string) error {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil
	}
	_, err := EvalCEL(trimmed, IssueContext{
		Title:             "sample",
		Description:       "sample",
		Status:            "todo",
		Priority:          "medium",
		Labels:            []string{"sample"},
		Provider:          "shell",
		GitHubRepo:        "owner/repo",
		GitHubIssueNumber: 1,
		GitHubIssueState:  "open",
	})
	return err
}

// EvalCEL parses and evaluates a CEL expression against an IssueContext.
func EvalCEL(expr string, ctx IssueContext) (bool, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return true, nil
	}
	tokens, err := tokenizeCEL(trimmed)
	if err != nil {
		return false, err
	}
	p := &celParser{tokens: tokens}
	node, err := p.parseExpr()
	if err != nil {
		return false, err
	}
	if p.cur().kind != tokEOF {
		return false, fmt.Errorf("unexpected token %q at position %d", p.cur().text, p.cur().pos)
	}
	env := buildCELEnv(ctx)
	val, err := evalCELNode(node, env)
	if err != nil {
		return false, err
	}
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("CEL expression must evaluate to bool, got %T", val)
	}
	return b, nil
}

func buildCELEnv(ctx IssueContext) map[string]any {
	labels := ctx.Labels
	if labels == nil {
		labels = []string{}
	}
	hasParent := ctx.ParentIssueNumber > 0 || strings.TrimSpace(ctx.ParentTaskID) != ""
	isGitHub := ctx.GitHubIssueNumber > 0 || strings.TrimSpace(ctx.GitHubRepo) != ""
	return map[string]any{
		"labels":              labels,
		"tags":                labels,
		"title":               ctx.Title,
		"description":         ctx.Description,
		"body":                ctx.Description,
		"status":              ctx.Status,
		"priority":            ctx.Priority,
		"state":               ctx.GitHubIssueState,
		"repo":                ctx.GitHubRepo,
		"github_repo":         ctx.GitHubRepo,
		"issue_number":        ctx.GitHubIssueNumber,
		"number":              ctx.GitHubIssueNumber,
		"parent_issue":        ctx.ParentIssueNumber,
		"parent_issue_number": ctx.ParentIssueNumber,
		"parent_title":        ctx.ParentIssueTitle,
		"parent_issue_title":  ctx.ParentIssueTitle,
		"has_parent":          hasParent,
		"provider":            ctx.Provider,
		"is_github":           isGitHub,
	}
}

// --- Tokenizer ---

type tokKind int

const (
	tokEOF tokKind = iota
	tokIdent
	tokString
	tokInt
	tokBool
	tokAnd
	tokOr
	tokNot
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokIn
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokComma
	tokDot
)

type celToken struct {
	kind tokKind
	text string
	pos  int
}

func tokenizeCEL(src string) ([]celToken, error) {
	var out []celToken
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		start := i
		switch {
		case c == '"' || c == '\'':
			quote := c
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					i++
					switch src[i] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case 'r':
						sb.WriteByte('\r')
					case '\\', '"', '\'':
						sb.WriteByte(src[i])
					default:
						sb.WriteByte(src[i])
					}
					i++
					continue
				}
				if ch == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal at position %d", start)
			}
			out = append(out, celToken{kind: tokString, text: sb.String(), pos: start})
		case c == '&' && i+1 < n && src[i+1] == '&':
			out = append(out, celToken{kind: tokAnd, text: "&&", pos: start})
			i += 2
		case c == '|' && i+1 < n && src[i+1] == '|':
			out = append(out, celToken{kind: tokOr, text: "||", pos: start})
			i += 2
		case c == '=' && i+1 < n && src[i+1] == '=':
			out = append(out, celToken{kind: tokEq, text: "==", pos: start})
			i += 2
		case c == '!' && i+1 < n && src[i+1] == '=':
			out = append(out, celToken{kind: tokNeq, text: "!=", pos: start})
			i += 2
		case c == '<' && i+1 < n && src[i+1] == '=':
			out = append(out, celToken{kind: tokLte, text: "<=", pos: start})
			i += 2
		case c == '>' && i+1 < n && src[i+1] == '=':
			out = append(out, celToken{kind: tokGte, text: ">=", pos: start})
			i += 2
		case c == '!':
			out = append(out, celToken{kind: tokNot, text: "!", pos: start})
			i++
		case c == '<':
			out = append(out, celToken{kind: tokLt, text: "<", pos: start})
			i++
		case c == '>':
			out = append(out, celToken{kind: tokGt, text: ">", pos: start})
			i++
		case c == '(':
			out = append(out, celToken{kind: tokLParen, text: "(", pos: start})
			i++
		case c == ')':
			out = append(out, celToken{kind: tokRParen, text: ")", pos: start})
			i++
		case c == '[':
			out = append(out, celToken{kind: tokLBracket, text: "[", pos: start})
			i++
		case c == ']':
			out = append(out, celToken{kind: tokRBracket, text: "]", pos: start})
			i++
		case c == ',':
			out = append(out, celToken{kind: tokComma, text: ",", pos: start})
			i++
		case c == '.':
			out = append(out, celToken{kind: tokDot, text: ".", pos: start})
			i++
		case c >= '0' && c <= '9':
			for i < n && src[i] >= '0' && src[i] <= '9' {
				i++
			}
			out = append(out, celToken{kind: tokInt, text: src[start:i], pos: start})
		case isIdentStart(c):
			for i < n && isIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			switch word {
			case "in":
				out = append(out, celToken{kind: tokIn, text: word, pos: start})
			case "true", "false":
				out = append(out, celToken{kind: tokBool, text: word, pos: start})
			default:
				out = append(out, celToken{kind: tokIdent, text: word, pos: start})
			}
		default:
			return nil, fmt.Errorf("unexpected character %q at position %d", string(c), start)
		}
	}
	out = append(out, celToken{kind: tokEOF, pos: n})
	return out, nil
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// --- AST & Parser ---

type celNode interface{}

type celLit struct{ val any }
type celIdent struct{ name string }
type celList struct{ items []celNode }
type celUnary struct {
	op   tokKind
	expr celNode
}
type celBinary struct {
	op    tokKind
	left  celNode
	right celNode
}
type celCall struct {
	name string
	args []celNode
}
type celMethod struct {
	target celNode
	name   string
	args   []celNode
}

type celParser struct {
	tokens []celToken
	pos    int
}

func (p *celParser) cur() celToken {
	if p.pos >= len(p.tokens) {
		return celToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *celParser) advance() celToken {
	t := p.cur()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *celParser) parseExpr() (celNode, error) {
	return p.parseOr()
}

func (p *celParser) parseOr() (celNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokOr {
		p.advance()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = celBinary{op: tokOr, left: left, right: right}
	}
	return left, nil
}

func (p *celParser) parseAnd() (celNode, error) {
	left, err := p.parseCompare()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokAnd {
		p.advance()
		right, err := p.parseCompare()
		if err != nil {
			return nil, err
		}
		left = celBinary{op: tokAnd, left: left, right: right}
	}
	return left, nil
}

func (p *celParser) parseCompare() (celNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	switch p.cur().kind {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte, tokIn:
		op := p.advance().kind
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return celBinary{op: op, left: left, right: right}, nil
	}
	return left, nil
}

func (p *celParser) parseUnary() (celNode, error) {
	if p.cur().kind == tokNot {
		p.advance()
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return celUnary{op: tokNot, expr: sub}, nil
	}
	return p.parsePostfix()
}

func (p *celParser) parsePostfix() (celNode, error) {
	node, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tokDot {
		p.advance()
		if p.cur().kind != tokIdent {
			return nil, fmt.Errorf("expected method name after '.' at position %d", p.cur().pos)
		}
		methodName := p.advance().text
		if p.cur().kind != tokLParen {
			return nil, fmt.Errorf("expected '(' after .%s at position %d", methodName, p.cur().pos)
		}
		args, err := p.parseArgList()
		if err != nil {
			return nil, err
		}
		node = celMethod{target: node, name: methodName, args: args}
	}
	return node, nil
}

func (p *celParser) parsePrimary() (celNode, error) {
	tok := p.cur()
	switch tok.kind {
	case tokString:
		p.advance()
		return celLit{val: tok.text}, nil
	case tokInt:
		p.advance()
		v, err := strconv.Atoi(tok.text)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q", tok.text)
		}
		return celLit{val: v}, nil
	case tokBool:
		p.advance()
		return celLit{val: tok.text == "true"}, nil
	case tokIdent:
		p.advance()
		if p.cur().kind == tokLParen {
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			return celCall{name: tok.text, args: args}, nil
		}
		return celIdent{name: tok.text}, nil
	case tokLParen:
		p.advance()
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.cur().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.cur().pos)
		}
		p.advance()
		return inner, nil
	case tokLBracket:
		p.advance()
		var items []celNode
		if p.cur().kind != tokRBracket {
			for {
				item, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				items = append(items, item)
				if p.cur().kind == tokComma {
					p.advance()
					continue
				}
				break
			}
		}
		if p.cur().kind != tokRBracket {
			return nil, fmt.Errorf("expected ']' at position %d", p.cur().pos)
		}
		p.advance()
		return celList{items: items}, nil
	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.text, tok.pos)
	}
}

func (p *celParser) parseArgList() ([]celNode, error) {
	if p.cur().kind != tokLParen {
		return nil, fmt.Errorf("expected '(' at position %d", p.cur().pos)
	}
	p.advance()
	var args []celNode
	if p.cur().kind != tokRParen {
		for {
			arg, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.cur().kind == tokComma {
				p.advance()
				continue
			}
			break
		}
	}
	if p.cur().kind != tokRParen {
		return nil, fmt.Errorf("expected ')' at position %d", p.cur().pos)
	}
	p.advance()
	return args, nil
}

// --- Evaluator ---

func evalCELNode(node celNode, env map[string]any) (any, error) {
	switch n := node.(type) {
	case celLit:
		return n.val, nil
	case celIdent:
		v, ok := env[n.name]
		if !ok {
			return nil, fmt.Errorf("unknown identifier %q", n.name)
		}
		return v, nil
	case celList:
		items := make([]any, 0, len(n.items))
		for _, item := range n.items {
			v, err := evalCELNode(item, env)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return items, nil
	case celUnary:
		v, err := evalCELNode(n.expr, env)
		if err != nil {
			return nil, err
		}
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("operator '!' requires bool operand, got %T", v)
		}
		return !b, nil
	case celBinary:
		switch n.op {
		case tokAnd:
			lv, err := evalCELNode(n.left, env)
			if err != nil {
				return nil, err
			}
			lb, ok := lv.(bool)
			if !ok {
				return nil, fmt.Errorf("operator '&&' requires bool operands")
			}
			if !lb {
				return false, nil
			}
			rv, err := evalCELNode(n.right, env)
			if err != nil {
				return nil, err
			}
			rb, ok := rv.(bool)
			if !ok {
				return nil, fmt.Errorf("operator '&&' requires bool operands")
			}
			return rb, nil
		case tokOr:
			lv, err := evalCELNode(n.left, env)
			if err != nil {
				return nil, err
			}
			lb, ok := lv.(bool)
			if !ok {
				return nil, fmt.Errorf("operator '||' requires bool operands")
			}
			if lb {
				return true, nil
			}
			rv, err := evalCELNode(n.right, env)
			if err != nil {
				return nil, err
			}
			rb, ok := rv.(bool)
			if !ok {
				return nil, fmt.Errorf("operator '||' requires bool operands")
			}
			return rb, nil
		case tokIn:
			lv, err := evalCELNode(n.left, env)
			if err != nil {
				return nil, err
			}
			rv, err := evalCELNode(n.right, env)
			if err != nil {
				return nil, err
			}
			return evalInOperator(lv, rv)
		case tokEq, tokNeq:
			lv, err := evalCELNode(n.left, env)
			if err != nil {
				return nil, err
			}
			rv, err := evalCELNode(n.right, env)
			if err != nil {
				return nil, err
			}
			eq := celEqual(lv, rv)
			if n.op == tokNeq {
				return !eq, nil
			}
			return eq, nil
		case tokLt, tokLte, tokGt, tokGte:
			lv, err := evalCELNode(n.left, env)
			if err != nil {
				return nil, err
			}
			rv, err := evalCELNode(n.right, env)
			if err != nil {
				return nil, err
			}
			cmp, err := celCompare(lv, rv)
			if err != nil {
				return nil, err
			}
			switch n.op {
			case tokLt:
				return cmp < 0, nil
			case tokLte:
				return cmp <= 0, nil
			case tokGt:
				return cmp > 0, nil
			case tokGte:
				return cmp >= 0, nil
			}
		}
	case celCall:
		switch n.name {
		case "size":
			if len(n.args) != 1 {
				return nil, fmt.Errorf("size() expects 1 argument")
			}
			v, err := evalCELNode(n.args[0], env)
			if err != nil {
				return nil, err
			}
			switch tv := v.(type) {
			case []string:
				return len(tv), nil
			case []any:
				return len(tv), nil
			case string:
				return len([]rune(tv)), nil
			default:
				return nil, fmt.Errorf("size() unsupported type %T", v)
			}
		case "has":
			if len(n.args) != 1 {
				return nil, fmt.Errorf("has() expects 1 argument")
			}
			id, ok := n.args[0].(celIdent)
			if !ok {
				return nil, fmt.Errorf("has() expects an identifier")
			}
			if id.name == "parent_issue" || id.name == "parent_issue_number" || id.name == "parent" {
				hp, _ := env["has_parent"].(bool)
				return hp, nil
			}
			v, exists := env[id.name]
			if !exists {
				return false, nil
			}
			switch tv := v.(type) {
			case string:
				return strings.TrimSpace(tv) != "", nil
			case int:
				return tv != 0, nil
			case bool:
				return tv, nil
			case []string:
				return len(tv) > 0, nil
			default:
				return v != nil, nil
			}
		default:
			return nil, fmt.Errorf("unknown function %q", n.name)
		}
	case celMethod:
		if n.name == "exists" || n.name == "all" {
			return evalListMacro(n.target, n.name, n.args, env)
		}
		targetVal, err := evalCELNode(n.target, env)
		if err != nil {
			return nil, err
		}
		str, ok := targetVal.(string)
		if !ok {
			return nil, fmt.Errorf("method .%s() requires string target, got %T", n.name, targetVal)
		}
		switch n.name {
		case "toLowerCase":
			if len(n.args) != 0 {
				return nil, fmt.Errorf("toLowerCase() expects 0 arguments")
			}
			return strings.ToLower(str), nil
		case "contains", "startsWith", "endsWith", "matches":
			if len(n.args) != 1 {
				return nil, fmt.Errorf(".%s() expects 1 argument", n.name)
			}
			argVal, err := evalCELNode(n.args[0], env)
			if err != nil {
				return nil, err
			}
			argStr, ok := argVal.(string)
			if !ok {
				return nil, fmt.Errorf(".%s() expects string argument", n.name)
			}
			switch n.name {
			case "contains":
				return strings.Contains(strings.ToLower(str), strings.ToLower(argStr)), nil
			case "startsWith":
				return strings.HasPrefix(str, argStr), nil
			case "endsWith":
				return strings.HasSuffix(str, argStr), nil
			case "matches":
				re, err := regexp.Compile(argStr)
				if err != nil {
					return nil, fmt.Errorf("invalid regex %q: %w", argStr, err)
				}
				return re.MatchString(str), nil
			}
		default:
			return nil, fmt.Errorf("unknown method .%s()", n.name)
		}
	}
	return nil, fmt.Errorf("unsupported AST node %T", node)
}

func evalListMacro(target celNode, macro string, args []celNode, env map[string]any) (any, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf(".%s(var, expr) expects 2 arguments", macro)
	}
	varIdent, ok := args[0].(celIdent)
	if !ok {
		return nil, fmt.Errorf(".%s first argument must be an identifier", macro)
	}
	targetVal, err := evalCELNode(target, env)
	if err != nil {
		return nil, err
	}
	var elems []any
	switch tv := targetVal.(type) {
	case []string:
		elems = make([]any, len(tv))
		for i, s := range tv {
			elems[i] = s
		}
	case []any:
		elems = tv
	default:
		return nil, fmt.Errorf(".%s() requires list target, got %T", macro, targetVal)
	}
	childEnv := make(map[string]any, len(env)+1)
	for k, v := range env {
		childEnv[k] = v
	}
	if macro == "exists" {
		for _, el := range elems {
			childEnv[varIdent.name] = el
			v, err := evalCELNode(args[1], childEnv)
			if err != nil {
				return nil, err
			}
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf(".exists() predicate must evaluate to bool")
			}
			if b {
				return true, nil
			}
		}
		return false, nil
	}
	// macro == "all"
	for _, el := range elems {
		childEnv[varIdent.name] = el
		v, err := evalCELNode(args[1], childEnv)
		if err != nil {
			return nil, err
		}
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf(".all() predicate must evaluate to bool")
		}
		if !b {
			return false, nil
		}
	}
	return true, nil
}

func evalInOperator(left, right any) (bool, error) {
	switch r := right.(type) {
	case []string:
		ls, ok := left.(string)
		if !ok {
			return false, nil
		}
		for _, item := range r {
			if strings.EqualFold(item, ls) {
				return true, nil
			}
		}
		return false, nil
	case []any:
		for _, item := range r {
			if celEqual(left, item) {
				return true, nil
			}
		}
		return false, nil
	case string:
		ls, ok := left.(string)
		if !ok {
			return false, fmt.Errorf("in operator on string requires string lhs")
		}
		return strings.Contains(r, ls), nil
	default:
		return false, fmt.Errorf("in operator requires list or string rhs, got %T", right)
	}
}

func celEqual(a, b any) bool {
	if as, ok := a.(string); ok {
		if bs, ok := b.(string); ok {
			return as == bs
		}
	}
	return a == b
}

func celCompare(a, b any) (int, error) {
	switch av := a.(type) {
	case int:
		bv, ok := b.(int)
		if !ok {
			return 0, fmt.Errorf("cannot compare int with %T", b)
		}
		if av < bv {
			return -1, nil
		}
		if av > bv {
			return 1, nil
		}
		return 0, nil
	case string:
		bv, ok := b.(string)
		if !ok {
			return 0, fmt.Errorf("cannot compare string with %T", b)
		}
		return strings.Compare(av, bv), nil
	default:
		return 0, fmt.Errorf("cannot compare %T", a)
	}
}

// --- CEL Auto-Generator ---

var (
	reParentNum = regexp.MustCompile(`(?i)(?:親\s*issue|parent(?:\s*issue)?|epic)?\s*#(\d+)`)
	rePrefixJP  = regexp.MustCompile(`([A-Za-z0-9_.-]+:)\s*(?:で始まる|始まりの|系|プレフィックス|\*)`)
	rePrefixEN  = regexp.MustCompile(`(?i)(?:starts?\s*with|prefix)\s+["']?([A-Za-z0-9_.-]+:?)["']?`)
	reStarTag   = regexp.MustCompile(`([A-Za-z0-9_.-]+:)\*`)
)

// GenerateCEL synthesizes a clean, validated CEL filter expression from structured options
// and/or a Japanese/English natural language prompt.
func GenerateCEL(req CELGenerateRequest) CELGenerateResult {
	includeSet := make(map[string]bool)
	excludeSet := make(map[string]bool)
	prefixSet := make(map[string]bool)
	prioritySet := make(map[string]bool)
	statusSet := make(map[string]bool)
	var includeOrder, excludeOrder, prefixOrder, priorityOrder, statusOrder []string

	addUnique := func(set map[string]bool, order *[]string, v string) {
		v = strings.TrimSpace(v)
		if v == "" || set[v] {
			return
		}
		set[v] = true
		*order = append(*order, v)
	}

	for _, l := range req.IncludeLabels {
		addUnique(includeSet, &includeOrder, l)
	}
	for _, l := range req.ExcludeLabels {
		addUnique(excludeSet, &excludeOrder, l)
	}
	for _, p := range req.LabelPrefixes {
		addUnique(prefixSet, &prefixOrder, p)
	}
	for _, pr := range req.Priorities {
		addUnique(prioritySet, &priorityOrder, strings.ToLower(pr))
	}
	for _, st := range req.Statuses {
		addUnique(statusSet, &statusOrder, strings.ToLower(st))
	}

	matchMode := strings.ToLower(strings.TrimSpace(req.MatchMode))
	if matchMode != "any" {
		matchMode = "all"
	}
	onlyOpen := req.OnlyOpen
	onlyClosed := false
	onlyGitHub := req.OnlyGitHub
	onlyWithParent := req.OnlyWithParent
	parentIssue := req.ParentIssue
	repo := strings.TrimSpace(req.Repo)
	var excludeStatuses []string

	prompt := strings.TrimSpace(req.Prompt)
	if prompt != "" {
		lower := strings.ToLower(prompt)

		// Detect OR intent
		if strings.Contains(prompt, "または") || strings.Contains(prompt, "もしくは") || strings.Contains(prompt, "いずれか") ||
			regexp.MustCompile(`(?i)\bor\b`).MatchString(prompt) {
			matchMode = "any"
		}

		// Detect prefixes like "area: で始まる", "area:*", "startsWith area:"
		for _, re := range []*regexp.Regexp{rePrefixJP, rePrefixEN, reStarTag} {
			for _, m := range re.FindAllStringSubmatch(prompt, -1) {
				if len(m) >= 2 {
					addUnique(prefixSet, &prefixOrder, m[1])
				}
			}
		}

		// Detect parent issue reference
		if parentIssue == 0 {
			if m := reParentNum.FindStringSubmatch(prompt); len(m) >= 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
					parentIssue = n
				}
			}
		}
		if parentIssue == 0 && (strings.Contains(prompt, "親Issueあり") || strings.Contains(prompt, "親issueあり") ||
			strings.Contains(prompt, "親Issueがある") || strings.Contains(prompt, "親issueがある") ||
			strings.Contains(lower, "sub-issue") || strings.Contains(lower, "has parent")) {
			onlyWithParent = true
		}

		// Detect GitHub issue state
		if strings.Contains(lower, "open") || strings.Contains(prompt, "オープン") {
			onlyOpen = true
		}
		if strings.Contains(lower, "closed") || strings.Contains(prompt, "クローズ") {
			onlyClosed = true
		}
		if strings.Contains(prompt, "未完了") || strings.Contains(lower, "not done") || strings.Contains(lower, "unfinished") {
			excludeStatuses = append(excludeStatuses, "done")
		}

		// Detect priority keywords
		if strings.Contains(lower, "urgent") || strings.Contains(prompt, "緊急") {
			addUnique(prioritySet, &priorityOrder, "urgent")
		}
		if strings.Contains(lower, "high") || strings.Contains(prompt, "優先度が高") || strings.Contains(prompt, "高優先") {
			addUnique(prioritySet, &priorityOrder, "high")
			if strings.Contains(prompt, "優先度が高") {
				addUnique(prioritySet, &priorityOrder, "urgent")
			}
		}
		if strings.Contains(lower, "low") || strings.Contains(prompt, "優先度が低") {
			addUnique(prioritySet, &priorityOrder, "low")
		}

		// Match available labels in prompt, determining include vs exclude based on surrounding context
		// Sort available labels longest-first so "area:frontend" matches before "frontend".
		avail := make([]string, 0, len(req.AvailableLabels))
		for _, l := range req.AvailableLabels {
			if trimmed := strings.TrimSpace(l); trimmed != "" {
				avail = append(avail, trimmed)
			}
		}
		sort.Slice(avail, func(i, j int) bool { return len(avail[i]) > len(avail[j]) })

		excludeKeywords := []string{"除外", "以外", "を含まない", "なし", "exclude", "without", "not "}

		isExcludedAt := func(idx int, tokenLen int) bool {
			afterEnd := idx + tokenLen + 24
			if afterEnd > len(lower) {
				afterEnd = len(lower)
			}
			after := lower[idx+tokenLen : afterEnd]
			for _, kw := range []string{"を除外", "以外", "を含まない", "なし", "除外"} {
				if strings.Contains(after, kw) {
					return true
				}
			}
			beforeStart := idx - 24
			if beforeStart < 0 {
				beforeStart = 0
			}
			before := lower[beforeStart:idx]
			for _, kw := range excludeKeywords {
				if strings.HasSuffix(strings.TrimSpace(before), strings.TrimSpace(kw)) ||
					strings.Contains(before, "除外:") || strings.Contains(before, "exclude:") ||
					strings.Contains(before, "without ") || strings.HasSuffix(before, "!") || strings.HasSuffix(before, "-") {
					return true
				}
			}
			return false
		}

		matchedAnyAvail := false
		for _, lbl := range avail {
			lblLower := strings.ToLower(lbl)
			if idx := strings.Index(lower, lblLower); idx >= 0 {
				// Avoid matching a prefix that's already captured as a prefix rule
				if prefixSet[lbl] {
					continue
				}
				matchedAnyAvail = true
				if isExcludedAt(idx, len(lblLower)) {
					addUnique(excludeSet, &excludeOrder, lbl)
				} else {
					addUnique(includeSet, &includeOrder, lbl)
				}
			}
		}

		// Japanese synonym matching for common labels (e.g. バグ -> bug, フロントエンド -> area:frontend / frontend)
		synonyms := map[string][]string{
			"バグ":      {"bug", "type:bug"},
			"フロントエンド": {"area:frontend", "frontend", "ui"},
			"バックエンド":  {"area:backend", "backend", "api"},
			"セキュリティ":  {"security"},
			"ドキュメント":  {"docs", "documentation"},
		}
		for jp, candidates := range synonyms {
			if idx := strings.Index(prompt, jp); idx >= 0 {
				chosen := ""
				for _, c := range candidates {
					for _, a := range avail {
						if strings.EqualFold(a, c) {
							chosen = a
							break
						}
					}
					if chosen != "" {
						break
					}
				}
				if chosen == "" {
					chosen = candidates[0]
				}
				if isExcludedAt(idx, len(jp)) {
					addUnique(excludeSet, &excludeOrder, chosen)
				} else {
					addUnique(includeSet, &includeOrder, chosen)
				}
				matchedAnyAvail = true
			}
		}

		// If user typed raw label tokens like "bug, frontend" without available_labels populated
		if !matchedAnyAvail && len(prefixOrder) == 0 && len(priorityOrder) == 0 && parentIssue == 0 && !onlyOpen && !onlyClosed && !onlyWithParent && len(excludeStatuses) == 0 {
			for _, raw := range splitLabelTokens(prompt) {
				if strings.HasPrefix(raw, "!") || strings.HasPrefix(raw, "-") {
					addUnique(excludeSet, &excludeOrder, strings.TrimLeft(raw, "!-"))
				} else {
					addUnique(includeSet, &includeOrder, raw)
				}
			}
		}
	}

	var clauses []string
	var explanations []string
	var matchedLabels []string

	// Include labels
	if len(includeOrder) > 0 {
		var parts []string
		for _, l := range includeOrder {
			if excludeSet[l] {
				continue
			}
			parts = append(parts, fmt.Sprintf("%q in labels", l))
			matchedLabels = append(matchedLabels, l)
		}
		if len(parts) == 1 {
			clauses = append(clauses, parts[0])
			explanations = append(explanations, fmt.Sprintf("タグ %q を含む", includeOrder[0]))
		} else if len(parts) > 1 {
			op := " && "
			joinWord := "すべて"
			if matchMode == "any" {
				op = " || "
				joinWord = "いずれか"
			}
			joined := strings.Join(parts, op)
			if matchMode == "any" {
				joined = "(" + joined + ")"
			}
			clauses = append(clauses, joined)
			explanations = append(explanations, fmt.Sprintf("タグ [%s] の%sを含む", strings.Join(matchedLabels, ", "), joinWord))
		}
	}

	// Prefix rules
	for _, pref := range prefixOrder {
		clauses = append(clauses, fmt.Sprintf("labels.exists(l, l.startsWith(%q))", pref))
		explanations = append(explanations, fmt.Sprintf("%q で始まるタグを含む", pref))
	}

	// Exclude labels
	for _, l := range excludeOrder {
		clauses = append(clauses, fmt.Sprintf("!(%q in labels)", l))
		explanations = append(explanations, fmt.Sprintf("タグ %q を除外", l))
		matchedLabels = append(matchedLabels, l)
	}

	// Priority filter
	if len(priorityOrder) == 1 {
		clauses = append(clauses, fmt.Sprintf("priority == %q", priorityOrder[0]))
		explanations = append(explanations, fmt.Sprintf("優先度 %s", priorityOrder[0]))
	} else if len(priorityOrder) > 1 {
		quoted := make([]string, len(priorityOrder))
		for i, p := range priorityOrder {
			quoted[i] = fmt.Sprintf("%q", p)
		}
		clauses = append(clauses, fmt.Sprintf("priority in [%s]", strings.Join(quoted, ", ")))
		explanations = append(explanations, fmt.Sprintf("優先度 [%s]", strings.Join(priorityOrder, ", ")))
	}

	// Status filters
	if len(statusOrder) == 1 {
		clauses = append(clauses, fmt.Sprintf("status == %q", statusOrder[0]))
		explanations = append(explanations, fmt.Sprintf("ステータス %s", statusOrder[0]))
	} else if len(statusOrder) > 1 {
		quoted := make([]string, len(statusOrder))
		for i, st := range statusOrder {
			quoted[i] = fmt.Sprintf("%q", st)
		}
		clauses = append(clauses, fmt.Sprintf("status in [%s]", strings.Join(quoted, ", ")))
		explanations = append(explanations, fmt.Sprintf("ステータス [%s]", strings.Join(statusOrder, ", ")))
	}
	for _, ex := range excludeStatuses {
		clauses = append(clauses, fmt.Sprintf("status != %q", ex))
		explanations = append(explanations, fmt.Sprintf("ステータス %s 以外", ex))
	}

	// GitHub state & repo
	if onlyOpen && !onlyClosed {
		clauses = append(clauses, `state == "open"`)
		explanations = append(explanations, "Open Issue のみ")
	} else if onlyClosed && !onlyOpen {
		clauses = append(clauses, `state == "closed"`)
		explanations = append(explanations, "Closed Issue のみ")
	}
	if onlyGitHub {
		clauses = append(clauses, "is_github")
		explanations = append(explanations, "GitHub Issue のみ")
	}
	if repo != "" {
		clauses = append(clauses, fmt.Sprintf("repo == %q", repo))
		explanations = append(explanations, fmt.Sprintf("リポジトリ %s", repo))
	}

	// Parent issue
	if parentIssue > 0 {
		clauses = append(clauses, fmt.Sprintf("parent_issue == %d", parentIssue))
		explanations = append(explanations, fmt.Sprintf("親Issue #%d に紐づく", parentIssue))
	} else if onlyWithParent {
		clauses = append(clauses, "has_parent")
		explanations = append(explanations, "親Issueありのみ")
	}

	celExpr := strings.Join(clauses, " && ")
	explanation := "すべてのタスク・Issueを表示"
	if len(explanations) > 0 {
		explanation = strings.Join(explanations, " / ")
	}
	if matchedLabels == nil {
		matchedLabels = []string{}
	}
	return CELGenerateResult{
		CEL:           celExpr,
		Explanation:   explanation,
		MatchedLabels: matchedLabels,
	}
}

func splitLabelTokens(prompt string) []string {
	stopWords := map[string]bool{
		"and": true, "or": true, "not": true, "with": true, "without": true,
		"include": true, "exclude": true, "label": true, "labels": true,
		"tag": true, "tags": true, "issue": true, "issues": true, "the": true,
	}
	var out []string
	var cur strings.Builder
	flush := func() {
		tok := strings.TrimSpace(cur.String())
		cur.Reset()
		if tok == "" {
			return
		}
		if stopWords[strings.ToLower(tok)] {
			return
		}
		out = append(out, tok)
	}
	for _, r := range prompt {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ':' || r == '-' || r == '_' || r == '.' || r == '!' {
			if r <= 127 {
				cur.WriteRune(r)
				continue
			}
		}
		flush()
	}
	flush()
	return out
}
