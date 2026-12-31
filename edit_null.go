package fluxer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

var jsonNull = json.RawMessage("null")

// encodeEdit encodes edit and sets the JSON fields listed in null to null. edit must be a
// struct, and a name it has no field for is an error.
func encodeEdit(edit any, null []string) ([]byte, error) {
	data, err := json.Marshal(edit)
	if err != nil || len(null) == 0 {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for _, name := range null {
		if !hasJSONField(reflect.TypeOf(edit), name) {
			return nil, fmt.Errorf("fluxer: the edit has no field %q", name)
		}
		fields[name] = jsonNull
	}
	return json.Marshal(fields)
}

func hasJSONField(t reflect.Type, name string) bool {
	for f := range t.Fields() {
		if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == name && tag != "-" {
			return true
		}
	}
	return false
}
