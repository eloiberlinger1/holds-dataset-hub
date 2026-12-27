package publish

import "testing"

func TestSet(t *testing.T) {
	for _, tt := range []struct {
		name, in string
		value    any
		want     string // empty: an error
	}{
		{"order and other keys", `{"b":1,"a":"x","c":[1,2]}`, "y", `{"b":1,"a":"y","c":[1,2]}`},
		{"numbers", `{"n":3.50,"a":1,"m":1e3,"i":-2}`, 4, `{"n":3.50,"a":4,"m":1e3,"i":-2}`},
		{"same key in a nested object", `{"x":[1,{"a":"z"}],"a":true}`, "y", `{"x":[1,{"a":"z"}],"a":"y"}`},
		{"escapes", `{"x":"é\"a\\\u00e9\/","a":null}`, "y", `{"x":"é\"a\\\u00e9\/","a":"y"}`},
		{"indented", "{\n  \"x\": [],\n  \"a\": 12 ,\n  \"b\" : 3\n}\n", 5, "{\n  \"x\": [],\n  \"a\": 5 ,\n  \"b\" : 3\n}\n"},
		{"indented, last key", "{\n  \"x\": 1,\n  \"a\": 12\n}\n", 5, "{\n  \"x\": 1,\n  \"a\": 5\n}\n"},
		{"special characters", `{"a":""}`, `A&B <b> "c" é`, `{"a":"A&B <b> \"c\" é"}`},
		{"key twice", `{"a":1,"a":2}`, 5, `{"a":1,"a":5}`},
		{"missing key", "{\"x\":1}\n", "y", "{\"x\":1,\"a\":\"y\"}\n"},
		{"empty object", `{}`, "y", `{"a":"y"}`},
		{"not an object", `[1]`, "y", ""},
		{"cut off", `{"a":1`, "y", ""},
		{"more after the object", `{"a":1} x`, "y", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := set([]byte(tt.in), "a", tt.value)
			if (err != nil) != (tt.want == "") {
				t.Fatalf("error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}
