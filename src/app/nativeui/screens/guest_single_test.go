package screens

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// gtLists visits every list of the guest script's answer.
func gtLists(v reflect.Value, path string, f func(reflect.Value, string)) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		gtLists(v.Elem(), path, f)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			gtLists(v.Field(i), path+"."+v.Type().Field(i).Name, f)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		gtLists(v.Index(0), path, f)
		f(v, path)
	}
}

// PowerShell writes a list with one item as the item alone, and none as null
// or an empty text. Every list of the answer must take all three.
func TestGuestAnswerTakesOneItemForAList(t *testing.T) {
	var full GtResult
	gtLists(reflect.ValueOf(&full), "", func(reflect.Value, string) {})
	b, _ := json.Marshal(full)
	var tree any
	_ = json.Unmarshal(b, &tree)
	lists := 0
	var flat func(v any, none any, only bool) any
	flat = func(v any, none any, only bool) any {
		switch x := v.(type) {
		case map[string]any:
			for k := range x {
				x[k] = flat(x[k], none, only)
			}
		case []any:
			lists++
			if !only {
				return none
			}
			return flat(x[0], none, only)
		}
		return v
	}
	one, _ := json.Marshal(flat(tree, nil, true))
	if strings.Contains(string(one), "[") || lists < 10 {
		t.Fatalf("%d lists: %s", lists, one)
	}
	var got GtResult
	if err := readJSON(one, &got); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(got)
	if string(gb) != string(b) {
		t.Fatalf("one item:\n%s\nwant\n%s", gb, b)
	}
	for _, none := range []any{nil, ""} {
		_ = json.Unmarshal(b, &tree)
		nb, _ := json.Marshal(flat(tree, none, false))
		got = GtResult{}
		heard := ""
		SetOnMismatch(func(err error) { heard = err.Error() })
		if err := readJSON(nb, &got); err != nil || heard != "" {
			t.Fatal(err, heard, string(nb))
		}
		if got.State == nil || len(got.State.Adapters)+len(got.Ghosts)+len(got.MissingAddresses) != 0 {
			t.Fatalf("none: %+v", got)
		}
	}
	SetOnMismatch(func(error) {})
}

// A machine with one network card: its recorded address can be put back.
func TestOneNetworkCardGetsItsAddressBack(t *testing.T) {
	g, _, _, _ := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	var out struct {
		Result *GtResult `json:"result"`
	}
	one := `{"result":{"State":{"ComputerName":"APP01","Adapters":{"InterfaceIndex":7,"Name":"Ethernet","MacAddress":"00-15-5D-01-02-03","Static":false}},
 "Capture":{"CapturedAt":"2026-12-20T15:00:00Z","State":{"Adapters":{"Name":"Ethernet0","MacAddress":"00-50-56-AA-BB-CC","Static":true,"Addresses":{"Address":"192.0.2.10","PrefixLength":24,"Origin":"Manual"},"Gateways":{"NextHop":"192.0.2.1"}}}},
 "MissingAddresses":"192.0.2.10"}}`
	if err := readJSON([]byte(one), &out); err != nil {
		t.Fatal(err)
	}
	g.result = out.Result
	g.renderResult()
	if g.ipText.Text == "No static IP settings were recorded." || g.applyB.Disabled {
		t.Fatalf("%q, button off %v", g.ipText.Text, g.applyB.Disabled)
	}
}
