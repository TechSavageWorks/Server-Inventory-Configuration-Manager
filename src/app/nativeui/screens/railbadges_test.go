package screens

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestRailBadges(t *testing.T) {
	var js JobsState
	var pm PlansMore
	for s, to := range map[string]any{
		`{"summary":{"states":{"failed":1,"seeding":2,"cuttingover":1}}}`:                       &js,
		`{"plans":[{"summary":{"copying":1,"failed":0}},{"summary":{"copying":1,"failed":0}}]}`: &pm,
	} {
		if err := json.Unmarshal([]byte(s), to); err != nil {
			t.Fatal(err)
		}
	}
	jobs, dcs := &Jobs{state: &js, plansMore: &pm}, &DomainControllers{state: &DcState{Plans: make([]DcPlan, 2)}}
	state := func(s string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	got := RailBadges(state(`{"vmware":{"running":true,"action":"hvbuild"},"convert":{"running":true}}`), jobs, dcs)
	want := map[string][]string{"servers": {"1 failed", "2 copying"}, "dcmove": {"2"}, "environment": {"Working"}, "hvbuild": {"Working"}, "convert": {"Running"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	got = RailBadges(state(`{"vmware":{"status":"connected","hvBuild":{"verifying":true}},"convert":{"status":"canceled"}}`), &Jobs{}, nil)
	want = map[string][]string{"environment": {"Read"}, "hvbuild": {"Verifying"}, "convert": {"Stopped"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got = RailBadges(state(`{"vmware":{"status":"idle"},"convert":{"status":"idle"}}`), nil, nil); len(got) != 0 {
		t.Errorf("idle shows %v", got)
	}
}
