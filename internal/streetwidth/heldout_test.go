package streetwidth

import (
	"bytes"
	"testing"
)

// The held-out readings are written set by set in the order named, each
// crop beside its mark, an unread crop with its mark alone.
func TestWriteHeldOut(t *testing.T) {
	names := []string{"b-set", "a-set"}
	readings := map[string][]HeldOut{
		"b-set": {
			{Crop: "c1", Marked: 7.25, Read: true, Reading: Reading{Left: 20.5, Right: 27.75, LeftConf: 4.5, RightConf: 3.25}},
			{Crop: "c2", Marked: 9},
		},
		"a-set": {{Crop: "c9", Marked: 11.5, Read: true, Reading: Reading{Left: 18, Right: 29, LeftConf: 6, RightConf: 7}}},
	}
	var buf bytes.Buffer
	if err := WriteHeldOut(&buf, names, readings); err != nil {
		t.Fatal(err)
	}
	want := "set,marked_m,crop,left_m,right_m,width_m,left_conf,right_conf\n" +
		"b-set,7.2500,c1,20.5000,27.7500,7.2500,4.5000,3.2500\n" +
		"b-set,9.0000,c2,,,,,\n" +
		"a-set,11.5000,c9,18.0000,29.0000,11.0000,6.0000,7.0000\n"
	if buf.String() != want {
		t.Errorf("wrote\n%s\nwant\n%s", buf.String(), want)
	}
}
