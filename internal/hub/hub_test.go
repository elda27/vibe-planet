package hub

import (
	"testing"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
)

// @owasp OWASP-A01-03, ASVS-V08-07
func TestStrictUserIsolationBrokers(t *testing.T) {
	eb := NewEventBroker()
	aliceCh, cancelAlice := eb.Subscribe("user-alice")
	defer cancelAlice()
	bobCh, cancelBob := eb.Subscribe("user-bob")
	defer cancelBob()

	// Publish to Bob only
	eb.Publish("user-bob", "task.updated", map[string]string{"secret": "bob-only"})

	select {
	case ev := <-bobCh:
		if ev.Type != "task.updated" {
			t.Fatalf("unexpected bob event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("bob did not receive his event")
	}

	select {
	case leaked := <-aliceCh:
		t.Fatalf("USER ISOLATION BREACH: alice received bob's event: %+v", leaked)
	case <-time.After(80 * time.Millisecond):
		// Good: zero leakage
	}

	// Terminal stream broker isolation even with identical terminal ID!
	tb := NewTerminalBroker()
	aliceTerm, unregA := tb.Register("user-alice", "shared-term-id")
	defer unregA()
	bobTerm, unregB := tb.Register("user-bob", "shared-term-id")
	defer unregB()

	tb.Deliver("user-bob", "shared-term-id", TerminalStreamMsg{DataB64: "Ym9iLXB0eQ=="})

	select {
	case msg := <-bobTerm:
		if msg.DataB64 != "Ym9iLXB0eQ==" {
			t.Fatalf("unexpected bob pty msg")
		}
	case <-time.After(time.Second):
		t.Fatal("bob did not receive terminal output")
	}

	select {
	case leaked := <-aliceTerm:
		t.Fatalf("USER ISOLATION BREACH: alice received bob's PTY stream: %+v", leaked)
	case <-time.After(80 * time.Millisecond):
		// Good
	}
}

// @owasp OWASP-A07-03, ASVS-V06-10
func TestPoPChallengeAndTicketSingleUse(t *testing.T) {
	h := NewHub(nil)
	cid, nonce, err := h.IssuePoPChallenge()
	if err != nil || cid == "" || nonce == "" {
		t.Fatalf("IssuePoPChallenge failed: %v", err)
	}
	got, ok := h.ConsumePoPChallenge(cid)
	if !ok || got != nonce {
		t.Fatalf("first consume failed")
	}
	if _, ok := h.ConsumePoPChallenge(cid); ok {
		t.Fatal("challenge must be single-use")
	}

	ident := vpcrypto.AgentIdentity{UserID: "user-alice", AgentID: "agent-1", SerialHex: "abc"}
	ticket, err := h.IssuePoPTicket(ident)
	if err != nil {
		t.Fatalf("IssuePoPTicket: %v", err)
	}
	gotID, ok := h.ConsumePoPTicket(ticket)
	if !ok || gotID.UserID != "user-alice" {
		t.Fatalf("first ticket consume failed")
	}
	if _, ok := h.ConsumePoPTicket(ticket); ok {
		t.Fatal("PoP ticket must be single-use")
	}
}
