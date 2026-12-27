package api

import (
	"bytes"
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
)

// sameJSON tells whether two JSON values are equal: 30.0 and 3e1 are, and so are objects with another
// order. Numbers are compared exactly, which float64 cannot do. What is not JSON equals nothing.
func sameJSON(a, b json.RawMessage) bool {
	x, errX := exactValue(a)
	y, errY := exactValue(b)
	return errX == nil && errY == nil && reflect.DeepEqual(x, y)
}

func exactValue(text json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return exactNumbers(value), err
}

func exactNumbers(value any) any {
	switch value := value.(type) {
	case json.Number:
		return exactNumber(value.String())
	case []any:
		for i := range value {
			value[i] = exactNumbers(value[i])
		}
	case map[string]any:
		for name := range value {
			value[name] = exactNumbers(value[name])
		}
	}
	return value
}

// decimal is 0.<digits> times 10^<exponent>, without zeros at either end of the digits. So each number has
// one form, and a huge exponent stays a short text.
type decimal struct {
	negative         bool
	digits, exponent string
}

func exactNumber(text string) decimal {
	text, negative := strings.CutPrefix(text, "-")
	digits, power, _ := strings.Cut(strings.ToLower(text), "e")
	whole, fraction, _ := strings.Cut(digits, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	point := int64(len(whole) - (len(whole+fraction) - len(digits)))
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		return decimal{}
	}
	exponent := new(big.Int)
	if power != "" {
		exponent.SetString(power, 10)
	}
	return decimal{negative, digits, exponent.Add(exponent, big.NewInt(point)).String()}
}
