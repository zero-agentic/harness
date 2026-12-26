package frontmatter

import "testing"

func TestSplit(t *testing.T) {
	const noStart, noEnd = "no front matter", "the front matter does not end"
	for _, c := range []struct{ name, file, head, body, err string }{
		{"a header and a body", "---\nname: a\n---\nhello\n", "name: a", "hello\n", ""},
		{"CRLF", "---\r\nname: a\r\n---\r\none\r\ntwo\r\n", "name: a", "one\ntwo\n", ""},
		{"no body", "---\nname: a\n---\n", "name: a", "", ""},
		{"a fence at the end of the file", "---\nname: a\n---", "name: a", "", ""},
		{"later fences", "---\nname: a\n---\none\n---\ntwo\n", "name: a", "one\n---\ntwo\n", ""},
		{"empty", "", "", "", noStart},
		{"no first fence", "name: a\n---\nbody\n", "", "", noStart},
		{"a fence on the second line", "\n---\nname: a\n---\n", "", "", noStart},
		{"a first fence with a space", "--- \nname: a\n---\n", "", "", noStart},
		{"no last fence", "---\nname: a\n", "", "", noEnd},
		{"a last fence with words", "---\nname: a\n--- x\nbody\n", "", "", noEnd},
		{"four hyphens", "---\nname: a\n----", "", "", noEnd},
	} {
		head, body, err := Split([]byte(c.file))
		if string(head) != c.head || string(body) != c.body || message(err) != c.err {
			t.Errorf("%s: head %q, body %q, %v", c.name, head, body, err)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct {
		name, head string
		decode     func([]byte, any) error
		want, err  string
	}{
		{"an unknown key", "name: a\nextra: 1", Decode, "a", ""},
		{"an unknown key, strict", "name: a\nextra: 1", DecodeStrict, "a", `unknown field "extra"`},
		{"empty", "", Decode, "", "the front matter is empty"},
		{"empty, strict", "", DecodeStrict, "", "the front matter is empty"},
	} {
		var v struct{ Name string }
		if err := c.decode([]byte(c.head), &v); message(err) != c.err || v.Name != c.want {
			t.Errorf("%s: name %q, %v", c.name, v.Name, err)
		}
	}
}

func message(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
