package domain

import (
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// SkillFile is the entry document within each skill directory.
const SkillFile = "SKILL.md"

// Document is one skill's SKILL.md: what it declares about itself, and its body.
type Document struct {
	// CharacterCount counts non-whitespace Unicode characters in the full file.
	CharacterCount int
	// Name is what the declaration block calls the skill, or its directory name
	// when it declares none.
	Name string
	// Description is the declaration block's description, empty when it has none.
	Description string
	// Body is the markdown after the declaration block.
	Body string
}

// WithHeading puts the declared name and summary in the selectable,
// scrolling document. A linked file can instead be shown as Body alone.
func (d Document) WithHeading(fallback string) string {
	name := d.Name
	if name == "" {
		name = fallback
	}
	var b strings.Builder
	if name != "" {
		b.WriteString("# ")
		b.WriteString(name)
		b.WriteString("\n\n")
	}
	if d.Description != "" {
		b.WriteString(d.Description)
		b.WriteString("\n\n")
	}
	b.WriteString(d.Body)
	return b.String()
}

// declaration is the block a SKILL.md may open with.
type declaration struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// ParseDocument reads a SKILL.md: an optional block of YAML between two "---"
// lines, then the body.
//
// A block that does not parse is treated as absent, so a document whose YAML is
// broken still reads as text. A block with no closing line is not a block at
// all: the whole file is the body.
func ParseDocument(data []byte, fallbackName string) Document {
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	document := Document{Name: fallbackName, Body: text}
	for _, character := range text {
		if !unicode.IsSpace(character) {
			document.CharacterCount++
		}
	}
	block, body, ok := splitDeclaration(text)
	if !ok {
		return document
	}
	document.Body = strings.TrimLeft(body, "\n")
	var declared declaration
	if yaml.Unmarshal([]byte(block), &declared) != nil {
		return document
	}
	if name := strings.TrimSpace(declared.Name); name != "" {
		document.Name = name
	}
	document.Description = strings.TrimSpace(declared.Description)
	return document
}

// splitDeclaration cuts the leading "---" block off a document, reporting
// whether there was one to cut.
func splitDeclaration(text string) (block, body string, ok bool) {
	lines := strings.Split(text, "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return "", "", false
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[1:i], "\n"), strings.Join(lines[i+1:], "\n"), true
		}
	}
	return "", "", false
}
