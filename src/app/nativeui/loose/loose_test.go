package loose

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type base struct {
	Tags []string `json:"tags"`
}

type item struct {
	base
	Name  string            `json:"Name"`
	Sub   []*item           `json:"Sub"`
	ByKey map[string][]item `json:"byKey"`
	Raw   json.RawMessage   `json:"raw"`
	N     int64             `json:"n"`
}

func TestOneItemStandsForAList(t *testing.T) {
	var got item
	err := Unmarshal([]byte(`{"name":"a","tags":"x","Sub":{"Name":"b","Sub":"","tags":["y","z"]},"byKey":{"k":{"Name":"c"}},"raw":{"Sub":{}},"n":9007199254740993}`), &got)
	if err != nil {
		t.Fatal(err)
	}
	want := item{base: base{Tags: []string{"x"}}, Name: "a", N: 9007199254740993, Raw: json.RawMessage(`{"Sub":{}}`),
		Sub:   []*item{{base: base{Tags: []string{"y", "z"}}, Name: "b"}},
		ByKey: map[string][]item{"k": {{Name: "c"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	var list []item
	if err := Unmarshal([]byte(`{"Name":"only"}`), &list); err != nil || len(list) != 1 || list[0].Name != "only" {
		t.Fatal(err, list)
	}
}

func TestOtherMismatchesAreStillReported(t *testing.T) {
	var got item
	err := Unmarshal([]byte(`{"Name":5,"tags":"x"}`), &got)
	var kind *json.UnmarshalTypeError
	if !errors.As(err, &kind) || len(got.Tags) != 1 {
		t.Fatal(err, got)
	}
	if err := Unmarshal([]byte(`{"Name":`), &got); err == nil || errors.As(err, &kind) && kind == nil {
		t.Fatal("broken text must fail")
	}
}
