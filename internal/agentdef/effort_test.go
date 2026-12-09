package agentdef

import "testing"

func TestValidate_Effort(t *testing.T) {
	for _, e := range []string{"", "low", "medium", "high", "xhigh", "max"} {
		if err := (Definition{Name: "a", Instructions: "x", Effort: e}).Validate(nil); err != nil {
			t.Errorf("%q: %v", e, err)
		}
	}
	for _, e := range []string{"alto", "HIGH", "--bare"} {
		if err := (Definition{Name: "a", Instructions: "x", Effort: e}).Validate(nil); err == nil {
			t.Errorf("%q accepted", e)
		}
	}
}
