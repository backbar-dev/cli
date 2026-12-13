package shape

import "testing"

type v1 struct {
	A string `json:"a"`
	B *int   `json:"b"`
	C []struct {
		D bool `json:"d"`
	} `json:"c"`
}

type v2 struct {
	A int `json:"a"`
	C []struct {
		D bool `json:"d"`
	} `json:"c"`
	E string `json:"e"`
}

func TestMissingCatchesRemovalAndRetype(t *testing.T) {
	gone := Missing(Of(v1{}), Of(v2{}))
	want := map[string]bool{"a": true, "b": true}
	if len(gone) != 2 || !want[gone[0].Path] || !want[gone[1].Path] {
		t.Fatalf("%+v", gone)
	}
	if len(Missing(Of(v2{}), Of(v2{}))) != 0 {
		t.Error("a shape is missing from itself")
	}
	for _, f := range Of(v1{}) {
		if f.Path == "b" && f.Type != "integer|null" {
			t.Errorf("pointer field typed %s", f.Type)
		}
		if f.Path == "c[].d" && f.Type != "boolean" {
			t.Errorf("array element typed %s", f.Type)
		}
	}
}
