package hub

import (
	"reflect"
	"testing"
	"time"
)

// Every field counts: a field sameDocument ignores would never be stored on its own change.
func TestSameDocument_EveryField(t *testing.T) {
	base := Document{Authors: []string{"a"}, Labels: []string{"l"}, AddedAt: time.Unix(1, 0)}
	if !sameDocument(base, base) {
		t.Fatal("a document differs from itself")
	}
	for i := range reflect.TypeFor[Document]().NumField() {
		d := base
		d.Authors, d.Labels = []string{"a"}, []string{"l"}
		f := reflect.ValueOf(&d).Elem().Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Int64:
			f.SetInt(1)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Slice:
			f.Set(reflect.ValueOf([]string{"x"}))
		case reflect.Struct:
			f.Set(reflect.ValueOf(time.Unix(2, 0)))
		default:
			t.Fatalf("field %s: kind %s not covered", reflect.TypeFor[Document]().Field(i).Name, f.Kind())
		}
		if sameDocument(base, d) {
			t.Errorf("field %s ignored", reflect.TypeFor[Document]().Field(i).Name)
		}
	}
}
