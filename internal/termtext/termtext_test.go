package termtext

import "testing"

func TestEscaping(t *testing.T) {
	for input, want := range map[string]string{
		"zażółć 模组 'x' \"y\" \\":   "zażółć 模组 'x' \"y\" \\",
		"a\x1b[2K\rb\nc\td":        `a\x1b[2K\rb\nc\td`,
		"\u009b1A\x7f\u202e\u2028": `\u009b1A\x7f\u202e\u2028`,
		"\x9b\xff":                 `\x9b\xff`,
	} {
		if got := Line(input); got != want {
			t.Errorf("Line(%q) = %q, want %q", input, got, want)
		}
	}
	if got, want := Lines("a\x1b\nb"), "a\\x1b\nb"; got != want {
		t.Errorf("Lines = %q, want %q", got, want)
	}
}
