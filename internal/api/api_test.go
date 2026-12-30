package api

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

const samplesFile = "../../web/src/samples.json"

// fill gives every field a value, so none is left out of the JSON.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		one := reflect.New(v.Type().Elem()).Elem()
		fill(one)
		v.SetMapIndex(reflect.ValueOf("x"), one)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			fill(v.Field(i))
		}
	default:
		panic("fill doesn't know " + v.Type().String())
	}
}

// The website's tests read web/src/samples.json into their own types and write it
// back. If a name differs on one side, one of the two tests fails.
func TestSamplesForTheWebsite(t *testing.T) {
	out := map[string]any{}
	for _, v := range []any{new(Request), new(Change), new(Watch), new(Live), new(Reply), new(Hello), new(Server), new(Members), new(Blocked), new(Setup), new(Named), new(Song)} {
		r := reflect.ValueOf(v).Elem()
		fill(r)
		out[r.Type().Name()] = v
	}
	var ops []string
	for name := range Ops {
		ops = append(ops, name)
	}
	slices.Sort(ops)
	out["ops"] = ops
	want, err := json.MarshalIndent(out, "", "\t")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE") != "" {
		if err := os.WriteFile(samplesFile, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(samplesFile)
	var a, b any
	if err != nil || json.Unmarshal(got, &a) != nil || json.Unmarshal(want, &b) != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("the API changed. Run web/build.sh, and change web/src/api.rs too (%v)", err)
	}
}
