package crypto

import (
	"bytes"
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// @owasp OWASP-A04-06, ASVS-V11-01
func TestEqualDigestConstantTimeAndBehavior(t *testing.T) {
	if !EqualDigest("abc123", "abc123") {
		t.Fatal("expected identical strings to match")
	}
	if EqualDigest("abc123", "abc124") {
		t.Fatal("expected differing strings of equal length not to match")
	}
	if EqualDigest("abc123", "abc1234") {
		t.Fatal("expected differing lengths not to match")
	}
	if !EqualDigest("", "") {
		t.Fatal("expected empty strings to match")
	}

	// Verify EqualDigest uses crypto/subtle.ConstantTimeCompare in source AST.
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "cipher.go", nil, 0)
	if err != nil {
		t.Fatalf("parse cipher.go: %v", err)
	}
	usesConstantTime := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name == nil || fn.Name.Name != "EqualDigest" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "subtle" && sel.Sel.Name == "ConstantTimeCompare" {
				usesConstantTime = true
			}
			return true
		})
	}
	if !usesConstantTime {
		t.Fatal("EqualDigest must call subtle.ConstantTimeCompare")
	}
}

// @owasp ASVS-V11-03
func TestEncryptGeneratesUniqueRandom12ByteNoncePerCall(t *testing.T) {
	key := DeriveKey("nonce-uniqueness-secret")
	plain := []byte("identical-plaintext-payload")

	const iterations = 64
	seenCiphertexts := make(map[string]struct{}, iterations)
	seenNonces := make(map[string]struct{}, iterations)

	for i := 0; i < iterations; i++ {
		ct, err := Encrypt(key, plain)
		if err != nil {
			t.Fatalf("Encrypt iteration %d failed: %v", i, err)
		}
		// AES-GCM overhead: 12-byte nonce + 16-byte tag
		if len(ct) != len(plain)+12+16 {
			t.Fatalf("unexpected ciphertext length %d, want %d (12B nonce + plaintext + 16B GCM tag)", len(ct), len(plain)+28)
		}
		nonce := ct[:12]
		if _, dup := seenNonces[string(nonce)]; dup {
			t.Fatalf("duplicate 12-byte nonce detected on iteration %d", i)
		}
		seenNonces[string(nonce)] = struct{}{}

		if _, dup := seenCiphertexts[string(ct)]; dup {
			t.Fatalf("duplicate ciphertext detected on iteration %d", i)
		}
		seenCiphertexts[string(ct)] = struct{}{}

		got, err := Decrypt(key, ct)
		if err != nil {
			t.Fatalf("Decrypt iteration %d failed: %v", i, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("roundtrip mismatch on iteration %d", i)
		}
	}
}

// @owasp OWASP-A04-06, ASVS-V11-05
func TestRandomTokenCSPRNGEntropyAndUniqueness(t *testing.T) {
	// Verify RandomToken uses crypto/rand (never math/rand) in source AST.
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "cipher.go", nil, 0)
	if err != nil {
		t.Fatalf("parse cipher.go: %v", err)
	}
	hasCryptoRand := false
	for _, imp := range file.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		if path == "crypto/rand" {
			hasCryptoRand = true
		}
		if strings.HasPrefix(path, "math/rand") {
			t.Fatalf("cipher.go must never import %s", path)
		}
	}
	if !hasCryptoRand {
		t.Fatal("cipher.go must import crypto/rand")
	}

	const samples = 128
	seen := make(map[string]struct{}, samples)
	for i := 0; i < samples; i++ {
		tok, err := RandomToken("vps_", 32)
		if err != nil {
			t.Fatalf("RandomToken failed: %v", err)
		}
		if !strings.HasPrefix(tok, "vps_") {
			t.Fatalf("expected prefix vps_, got %q", tok)
		}
		encoded := strings.TrimPrefix(tok, "vps_")
		raw, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("token is not valid base64url: %v", err)
		}
		if len(raw) != 32 {
			t.Fatalf("expected 32 bytes (256-bit) entropy, got %d bytes", len(raw))
		}
		if _, dup := seen[tok]; dup {
			t.Fatalf("duplicate random token generated on sample %d", i)
		}
		seen[tok] = struct{}{}
	}
}
