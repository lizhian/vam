package domain

import "testing"

// TestParseDocument checks what a SKILL.md declares about itself, and what is
// left as its body.
func TestParseDocument(t *testing.T) {
	for _, test := range []struct {
		name     string
		source   string
		fallback string
		want     Document
	}{
		{
			name:     "a declared skill",
			source:   "---\nname: Example\ndescription: Does a thing.\n---\n# Body\n",
			fallback: "alpha",
			want:     Document{Name: "Example", Description: "Does a thing.", Body: "# Body\n"},
		},
		{
			name:     "no declaration block",
			source:   "# Body\n\nText.\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Body: "# Body\n\nText.\n"},
		},
		{
			name:     "a block nobody closed",
			source:   "---\nname: Example\n# Body\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Body: "---\nname: Example\n# Body\n"},
		},
		{
			name:     "yaml that does not parse",
			source:   "---\nname: [oops\ndescription: lost\n---\n# Body\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Body: "# Body\n"},
		},
		{
			name:     "a folded description",
			source:   "---\nname: Folded\ndescription: >\n  line one\n  line two\n---\nbody\n",
			fallback: "alpha",
			want:     Document{Name: "Folded", Description: "line one line two", Body: "body\n"},
		},
		{
			name:     "a literal description",
			source:   "---\ndescription: |\n  line one\n  line two\n---\nbody\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Description: "line one\nline two", Body: "body\n"},
		},
		{
			name:     "a byte order mark and windows line endings",
			source:   "\ufeff---\r\nname: Windows\r\n---\r\n# Body\r\n",
			fallback: "alpha",
			want:     Document{Name: "Windows", Body: "# Body\n"},
		},
		{
			name:     "a name of nothing but spaces",
			source:   "---\nname: \"  \"\ndescription: kept\n---\nbody\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Description: "kept", Body: "body\n"},
		},
		{
			name:     "a quoted name",
			source:   "---\nname: \"Quoted Name\"\n---\nbody\n",
			fallback: "alpha",
			want:     Document{Name: "Quoted Name", Body: "body\n"},
		},
		{
			name:     "an empty block",
			source:   "---\n---\nbody\n",
			fallback: "alpha",
			want:     Document{Name: "alpha", Body: "body\n"},
		},
		{
			name:     "an empty file",
			source:   "",
			fallback: "alpha",
			want:     Document{Name: "alpha", Body: ""},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ParseDocument([]byte(test.source), test.fallback)
			got.CharacterCount = 0 // Character counting has its own mixed-language cases.
			if got != test.want {
				t.Fatalf("ParseDocument = %+v, want %+v", got, test.want)
			}
		})
	}
}

// TestParseDocumentTrimsTheGapAfterTheBlock checks that the blank lines a
// document usually leaves after its declaration do not become the first thing
// the reader sees.
func TestParseDocumentTrimsTheGapAfterTheBlock(t *testing.T) {
	document := ParseDocument([]byte("---\nname: Example\n---\n\n\n# Body\n"), "alpha")
	if document.Body != "# Body\n" {
		t.Fatalf("body = %q, want the gap gone", document.Body)
	}
}

func TestCharacterCountIncludesFullFileAndSkipsWhitespace(t *testing.T) {
	for _, test := range []struct {
		text string
		want int
	}{
		{"中文 Ab1!\n\t　😀", 7},
		{"---\nname: 中A\n---\n# 文 B!\n", 17},
		{"", 0},
	} {
		if got := ParseDocument([]byte(test.text), "fallback").CharacterCount; got != test.want {
			t.Fatalf("count(%q) = %d, want %d", test.text, got, test.want)
		}
	}
}

func TestDocumentWithHeading(t *testing.T) {
	d := Document{Description: "Summary", Body: "Body"}
	if got := d.WithHeading("directory"); got != "# directory\n\nSummary\n\nBody" {
		t.Fatalf("fallback: %q", got)
	}
	d.Name = "Declared"
	if got := d.WithHeading("directory"); got != "# Declared\n\nSummary\n\nBody" {
		t.Fatalf("declared: %q", got)
	}
	if got := (Document{Body: "Body"}).WithHeading(""); got != "Body" {
		t.Fatalf("empty heading: %q", got)
	}
}
