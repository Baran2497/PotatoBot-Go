package storage

import (
	"encoding/json"
	"testing"
)

func TestLevelCurve(t *testing.T) {
	if Needed(1) != 400 || Needed(4) != 500 {
		t.Fatal("curve")
	}
	e := NewEntry(1, 2)
	if g := e.AddPoints(1000); g != 2 || e.Level != 3 || e.Points != 200 {
		t.Errorf("add: %+v %d", e, g)
	}
	if l := e.RemovePoints(900); l != 2 || e.Level != 1 || e.Points != 100 {
		t.Errorf("remove: %+v %d", e, l)
	}
	e.RemovePoints(5000)
	if e.Level != 1 || e.Points != 0 {
		t.Errorf("floor: %+v", e)
	}
}

func TestReadsOldJSON(t *testing.T) {
	var e Entry
	err := json.Unmarshal([]byte(`{"user":"1","usertag":"a#1","xpcounter":1,"guild":"2","points":69.0,"neededpoints":400,"level":158389682968204,"oldmessage":"x"}`), &e)
	if err != nil || e.Points != 69 || e.Level != 158389682968204 || e.User != "1" {
		t.Errorf("%+v %v", e, err)
	}
}
