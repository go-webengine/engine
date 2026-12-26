package css

import "testing"

// The declarations that establish a stacking context without the engine
// necessarily drawing their effect.
func TestApplyStackingContextDeclarations(t *testing.T) {
	for _, tc := range []struct {
		prop, value string
		want        bool
	}{
		{"isolation", "isolate", true},
		{"isolation", "auto", false},
		{"will-change", "transform", true},
		{"will-change", "opacity", true},
		{"will-change", "filter", true},
		{"will-change", "scroll-position", false},
		{"transform", "translatez(0)", true},
		{"transform", "none", false},
	} {
		s := initialStyle()
		s.apply(Declaration{Property: tc.prop, Value: tc.value}, 16, nil)
		if got := s.Isolate || s.WillChangeContext || s.HasTransform; got != tc.want {
			t.Errorf("%s:%s establishes = %v, want %v", tc.prop, tc.value, got, tc.want)
		}
	}
}
