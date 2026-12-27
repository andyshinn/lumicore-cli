package api

import (
	"encoding/json"
	"testing"
)

func TestObject(t *testing.T) {
	const text = `{"z":1.50,"a":{"b":[1, 2]},"<\n":null}`
	var o Object
	if err := json.Unmarshal([]byte(text), &o); err != nil {
		t.Fatal(err)
	}
	if string(o.Get("z")) != "1.50" || o.Get("b") != nil {
		t.Errorf("got %s", o)
	}
	o.Set("z", json.RawMessage("2"))
	o.Set("n", json.RawMessage(`"x"`))
	got, err := o.MarshalJSON()
	if want := `{"z":2,"a":{"b":[1, 2]},"\u003c\n":null,"n":"x"}`; err != nil || string(got) != want {
		t.Errorf("got %s, %v, want %s", got, err, want)
	}
	for _, bad := range []string{`[]`, `1`, `"x"`} {
		if json.Unmarshal([]byte(bad), &o) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}
