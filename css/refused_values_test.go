package css

import "testing"

// A transform that is one rotate() gives its angle, and "none" is no rotation.
// Anything else is refused, so that it is not applied as a rotation by zero: a
// name without its arguments because it is malformed, a list of functions and
// skew(), which are valid CSS, because the engine does not model them.
func TestTransformRotateValues(t *testing.T) {
	for _, c := range []struct {
		in  string
		deg float64
		ok  bool
	}{
		{"rotate(45deg)", 45, true},
		{" rotateZ(-90deg) ", -90, true},
		{"none", 0, true},
		{"rotate", 0, false},
		{"rotate(45deg) scale(2)", 0, false},
		{"skew(45deg)", 0, false},
	} {
		deg, ok := parseTransformRotate(c.in)
		if deg != c.deg || ok != c.ok {
			t.Errorf("parseTransformRotate(%q) = %v,%v want %v,%v", c.in, deg, ok, c.deg, c.ok)
		}
	}
}

// The same for scale(): scaleX and scaleY take exactly one number each, and a
// list of functions is valid CSS that the engine does not model.
func TestTransformScaleValues(t *testing.T) {
	for _, c := range []struct {
		in     string
		sx, sy float64
		ok     bool
	}{
		{"scaleX(2)", 2, 1, true},
		{"scaleY(3)", 1, 3, true},
		{"none", 1, 1, true},
		{"scale", 0, 0, false},
		{"scale(2) rotate(1deg)", 0, 0, false},
		{"scaleX(2,3)", 0, 0, false},
		{"scaleX(two)", 0, 0, false},
		{"scaleY(2,3)", 0, 0, false},
		{"scaleY(two)", 0, 0, false},
	} {
		sx, sy, ok := parseTransformScale(c.in)
		if sx != c.sx || sy != c.sy || ok != c.ok {
			t.Errorf("parseTransformScale(%q) = %v,%v,%v want %v,%v,%v", c.in, sx, sy, ok, c.sx, c.sy, c.ok)
		}
	}
}

// A signed term is a term; a number with two decimal points, or text left over
// after the sum, is not a calc() at all.
func TestCalcWithBasisTerms(t *testing.T) {
	for _, c := range []struct {
		in string
		px float64
		ok bool
	}{
		{"-5px + 50%", 95, true},
		{"100% + -20px", 180, true},
		{"1.2.3px", 0, false},
		{"1.2.3 * 10px", 0, false},
		{"1.2.3%", 0, false},
		{"10px )", 0, false},
		{"10px 20px", 0, false},
	} {
		px, ok := evalCalcWithBasis(c.in, 200)
		if px != c.px || ok != c.ok {
			t.Errorf("evalCalcWithBasis(%q, 200) = %v,%v want %v,%v", c.in, px, ok, c.px, c.ok)
		}
	}
}

// A viewport unit with no number in front of it is not a font size.
func TestFontSizeViewportUnitWithoutNumber(t *testing.T) {
	for _, in := range []string{"vw", "xvw", "dvw", "xsvw", "1.2.3lvw"} {
		if px, ok := resolveFontSizeLength(in, 1024, 20); ok || px != 0 {
			t.Errorf("resolveFontSizeLength(%q) = %v,%v want 0,false", in, px, ok)
		}
	}
}
