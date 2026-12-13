package enginebridge

import (
	"errors"
	"fmt"
	"testing"
)

func TestFailurePreservesKnownDiagnosticsAndHidesUnknownDetails(t *testing.T) {
	known := &Error{Code: "authentication_required", Message: "Sign in again.", Action: "authenticate", Rejected: true}
	copy := Failure(fmt.Errorf("wrapped: %w", known), "fallback", "safe fallback")
	if *copy != *known || copy == known {
		t.Fatal("diagnostic was lost or not copied")
	}
	copy.Rejected = false
	if !known.Rejected {
		t.Fatal("caller mutated adapter diagnostic")
	}
	unknown := Failure(errors.New("secret-provider-body"), "engine_unavailable", "safe fallback")
	if unknown.Message != "safe fallback" || unknown.Rejected {
		t.Fatal(unknown)
	}
	if !Failure(NewError("invalid_input", "invalid"), "", "").Rejected {
		t.Fatal("validation rejection lost")
	}
	if (&RunState{Execution: "blocked"}).Terminal() {
		t.Fatal("blocked input is still owned by the engine")
	}
}
