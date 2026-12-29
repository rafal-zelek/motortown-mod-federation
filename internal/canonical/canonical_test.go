package canonical

import (
	"encoding/json"
	"testing"
)

func TestJSON(t *testing.T) {
	left := json.RawMessage("  {\"z\":1, \"nested\":{ \"y\": 9007199254740991, \"a\": \"<&>\" }}\r\n")
	right := json.RawMessage("{\"nested\":{\"a\":\"<&>\",\"y\":9007199254740991},\"z\":1}")
	want := "{\"nested\":{\"a\":\"<&>\",\"y\":9007199254740991},\"z\":1}"
	for _, value := range []any{left, right} {
		got, err := JSON(value)
		if err != nil || string(got) != want {
			t.Fatalf("JSON = %q, %v; want %q", got, err, want)
		}
	}
}

func TestRFC8785CompatibleNumbersAndPropertyOrder(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{`[333333333.33333329,1E30,4.50,2e-3,0.000000000000000000000000001,-0]`,
			`[333333333.3333333,1e+30,4.5,0.002,1e-27,0]`},
		{`{"דּ":7,"😀":6,"€":5,"ö":4,"\u0080":3,"1":2,"\r":1}`,
			"{\"\\r\":1,\"1\":2,\"\u0080\":3,\"ö\":4,\"€\":5,\"😀\":6,\"דּ\":7}"},
		{`-0`, `0`},
	} {
		got, err := JSON(json.RawMessage(test.input))
		if err != nil || string(got) != test.want {
			t.Fatalf("JSON(%s) = %q, %v; want %q", test.input, got, err, test.want)
		}
	}
	if _, err := JSON(json.RawMessage(`{"a":1,"\u0061":2}`)); err == nil {
		t.Fatal("duplicate JSON key accepted")
	}
	if _, err := JSON(json.RawMessage(`["\uD800"]`)); err == nil {
		t.Fatal("unpaired surrogate accepted")
	}
}
