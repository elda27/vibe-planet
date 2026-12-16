package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// @owasp OWASP-A02-03, ASVS-V08-08
func TestMigrationsEnforceRLSOnAllTenantTables(t *testing.T) {
	reCreateTable := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z_][a-z0-9_]*)\s*\((.*?)\);`)
	matches := reCreateTable.FindAllStringSubmatch(migrationsSQL, -1)
	if len(matches) == 0 {
		t.Fatal("failed to parse CREATE TABLE statements from migrations.sql")
	}

	// Collect tables listed in the FOREACH RLS loop.
	rlsLoopTables := map[string]bool{}
	reForeach := regexp.MustCompile(`(?is)FOREACH\s+tbl\s+IN\s+ARRAY\s+ARRAY\s*\[(.*?)\]`)
	if m := reForeach.FindStringSubmatch(migrationsSQL); m != nil {
		reQuoted := regexp.MustCompile(`'([a-z_][a-z0-9_]*)'`)
		for _, q := range reQuoted.FindAllStringSubmatch(m[1], -1) {
			rlsLoopTables[q[1]] = true
		}
		if !strings.Contains(migrationsSQL, "ENABLE ROW LEVEL SECURITY") || !strings.Contains(migrationsSQL, "FORCE ROW LEVEL SECURITY") {
			t.Fatal("FOREACH RLS loop must execute both ENABLE and FORCE ROW LEVEL SECURITY")
		}
	}

	tenantCount := 0
	for _, m := range matches {
		table := m[1]
		body := m[2]
		if !strings.Contains(body, "owner_user_id") {
			continue
		}
		tenantCount++

		if rlsLoopTables[table] {
			continue
		}
		enableStmt := "ALTER TABLE " + table + " ENABLE ROW LEVEL SECURITY"
		forceStmt := "ALTER TABLE " + table + " FORCE ROW LEVEL SECURITY"
		policyStmt := "CREATE POLICY tenant_isolation ON " + table
		if !strings.Contains(migrationsSQL, enableStmt) {
			t.Errorf("tenant table %q is missing %q in migrations.sql", table, enableStmt)
		}
		if !strings.Contains(migrationsSQL, forceStmt) {
			t.Errorf("tenant table %q is missing %q in migrations.sql", table, forceStmt)
		}
		if !strings.Contains(migrationsSQL, policyStmt) {
			t.Errorf("tenant table %q is missing %q in migrations.sql", table, policyStmt)
		}
	}

	if tenantCount < 12 {
		t.Fatalf("expected at least 12 tenant-scoped tables with owner_user_id, found %d", tenantCount)
	}
}

// @owasp OWASP-A05-01, ASVS-V01-01
func TestStoreUsesOnlyParameterizedSQLQueries(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}

	fset := token.NewFileSet()
	parsed := make([]*ast.File, 0, len(entries))
	stringConsts := map[string]bool{
		"migrationsSQL": true,
	}

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsed = append(parsed, file)

		// Collect compile-time string constants declared in package store.
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range vs.Names {
					if i < len(vs.Values) {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							stringConsts[ident.Name] = true
						}
					}
				}
			}
		}
	}

	var isCompileTimeSQL func(expr ast.Expr) bool
	isCompileTimeSQL = func(expr ast.Expr) bool {
		switch e := expr.(type) {
		case *ast.BasicLit:
			return e.Kind == token.STRING
		case *ast.Ident:
			return stringConsts[e.Name] || e.Name == "query"
		case *ast.BinaryExpr:
			return e.Op == token.ADD && isCompileTimeSQL(e.X) && isCompileTimeSQL(e.Y)
		default:
			return false
		}
	}

	checkedCalls := 0
	for _, file := range parsed {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			method := sel.Sel.Name
			if method != "Query" && method != "QueryRow" && method != "Exec" {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			sqlArg := call.Args[1]
			pos := fset.Position(call.Pos())
			checkedCalls++

			if !isCompileTimeSQL(sqlArg) {
				t.Errorf("%s:%d: %s passes dynamic SQL expression %T (must be a compile-time constant parameterized query)", pos.Filename, pos.Line, method, sqlArg)
			}
			return true
		})

		// Verify ensureOwnedRow is only ever called with compile-time constant SQL.
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			id, ok := call.Fun.(*ast.Ident)
			if !ok || id.Name != "ensureOwnedRow" || len(call.Args) < 3 {
				return true
			}
			if !isCompileTimeSQL(call.Args[2]) {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d: ensureOwnedRow query argument must be a compile-time constant string", pos.Filename, pos.Line)
			}
			return true
		})
	}

	if checkedCalls < 50 {
		t.Fatalf("expected to inspect at least 50 SQL calls across internal/store, found %d", checkedCalls)
	}
}

// @owasp OWASP-A04-05, ASVS-V13-05
func TestSchemaEnforcesEncryptedSecretsAndHashedTokensAtRest(t *testing.T) {
	reCreateTable := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z_][a-z0-9_]*)\s*\((.*?)\);`)
	tables := map[string]string{}
	for _, m := range reCreateTable.FindAllStringSubmatch(migrationsSQL, -1) {
		tables[m[1]] = m[2]
	}

	// Root CA private key must be persisted as encrypted_key BYTEA (never plaintext key_pem)
	pkiBody, ok := tables["pki_ca"]
	if !ok {
		t.Fatal("missing pki_ca table in migrations.sql")
	}
	if !strings.Contains(pkiBody, "encrypted_key") || !strings.Contains(pkiBody, "BYTEA") {
		t.Fatal("pki_ca must store encrypted_key as BYTEA")
	}
	if strings.Contains(pkiBody, "key_pem") {
		t.Fatal("pki_ca must not store plaintext key_pem")
	}

	// Runtime system settings must have encrypted_blob BYTEA
	settingsBody, ok := tables["system_settings"]
	if !ok {
		t.Fatal("missing system_settings table in migrations.sql")
	}
	if !strings.Contains(settingsBody, "encrypted_blob") || !strings.Contains(settingsBody, "BYTEA") {
		t.Fatal("system_settings must store encrypted_blob as BYTEA")
	}

	// Sessions and PATs must store only token_hash (never plaintext token column)
	for _, tbl := range []string{"sessions", "personal_access_tokens", "agent_enrollment_tokens"} {
		body, ok := tables[tbl]
		if !ok {
			t.Fatalf("missing %s table in migrations.sql", tbl)
		}
		if !strings.Contains(body, "token_hash") {
			t.Fatalf("%s must store token_hash", tbl)
		}
		rePlainToken := regexp.MustCompile(`(?m)^\s*token\s+TEXT`)
		if rePlainToken.MatchString(body) {
			t.Fatalf("%s must not store plaintext token column", tbl)
		}
	}
}
