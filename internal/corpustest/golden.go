package corpustest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

// Golden checks that v, encoded as the JSON file at path is (indented by
// indent, keeping the file's "_comment"), is what path holds. With update it
// rewrites path instead. Review the diff an update makes and commit it: a
// committed figure is what a gate measures.
func Golden(t *testing.T, path string, v any, indent string, update bool) {
	t.Helper()
	orig, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next, err := MarshalWithComment(orig, v, indent)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if bytes.Equal(orig, next) {
		return
	}
	if !update {
		t.Errorf("%s is out of date with the corpus: rerun with -update and review the diff", path)
		return
	}
	if err := os.WriteFile(path, next, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}

// commentKey is the key a committed file's prose comment sits under. It is
// no field of the parsed types, so it is carried over from the file as it is.
const commentKey = "_comment"

// MarshalWithComment encodes v, an object, indented by indent with no HTML
// escaping and a final newline, with orig's "_comment", when it has one, as
// the first key, so a rewritten file keeps its comment.
func MarshalWithComment(orig []byte, v any, indent string) ([]byte, error) {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(orig, &top); err != nil {
		return nil, err
	}
	comment, ok := top[commentKey]
	if !ok {
		return body.Bytes(), nil
	}
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, comment); err != nil {
		return nil, err
	}
	if err := json.Indent(&indented, compact.Bytes(), indent, indent); err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(body.Bytes(), []byte("{\n"))
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "{\n%s%q: %s,\n", indent, commentKey, indented.Bytes())
	out.Write(rest)
	return out.Bytes(), nil
}
