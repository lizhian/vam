package projects

import "github.com/lizhian/vam/internal/pages"

const previewMinHeight = 120

// The row identity and inheritance label are part of the project selection.
type projectPreview struct {
	*pages.Reader
	key, subtitle string
}

func (p *projectPreview) show(key, title, subtitle, body string, err error) {
	p.key, p.subtitle = key, subtitle
	p.Show(title, body, err)
}

func (p *projectPreview) close() {
	p.key, p.subtitle = "", ""
	p.Clear()
}
