package api

import (
	"encoding/json"
	"testing"
)

func TestSameJSON(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"30", "30.0", true},
		{"30", "3E+1", true},
		{"0.05", "5e-2", true},
		{"-0.0", "0e99", true},
		{"100", "0.0001e6", true},
		{"1e999999999999999999999", "10e999999999999999999998", true},
		{"9007199254740993", "9007199254740992", false},
		{"0.1", "0.10000000000000000001", false},
		{"1e999999999999999999999", "1e999999999999999999998", false},
		{"1e-400", "0", false},
		{"1", "-1", false},
		{"1", `"1"`, false},
		{"10", "1", false},
		{`{"a":[1,null],"b":true}`, `{"b":true, "a":[1.0,null]}`, true},
		{`{"a":[1,2]}`, `{"a":[2,1]}`, false},
		{`{"a":null}`, `{}`, false},
		{"", "", false},
	} {
		if got := sameJSON(json.RawMessage(test.a), json.RawMessage(test.b)); got != test.want {
			t.Errorf("%s and %s: got %v", test.a, test.b, got)
		}
	}
}
