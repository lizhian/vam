package projects

import (
	"github.com/lizhian/vam/internal/pages"
	model "github.com/lizhian/vam/internal/projects"
)

const previewMinHeight = 120
const pendingLabel = "追加未生效"

// The row identity and inheritance label are part of the project selection.
type projectPreview struct {
	*pages.Reader
	key, subtitle, body string
}

func (p *projectPreview) show(key, title, subtitle, body string, err error) {
	// Preserve selection and scroll on a refresh that only changes status.
	if p.key == key && p.body == body && err == nil && p.ErrorText == "" {
		p.Title, p.subtitle = title, subtitle
		return
	}
	p.key, p.subtitle, p.body = key, subtitle, body
	p.Show(title, body, err)
}

func (p *projectPreview) close() {
	p.key, p.subtitle, p.body = "", "", ""
	p.Clear()
}

func activationLabel(state model.Activation) string {
	if state.Global {
		return "全局继承"
	}
	if state.Pending() {
		return pendingLabel
	}
	if state.Added() {
		return "项目追加"
	}
	return ""
}

// Resolve both clicks and refreshes from the current project snapshot. A
// removed or expired entry must not leave an old document on screen.
func (p *Page) openPreview(key string) {
	if p.tab == tabSkills {
		for _, group := range p.groups {
			for _, skill := range group.Skills {
				if skill.Key != key {
					continue
				}
				doc, err := p.manager.Document(skill.SkillRef)
				subtitle := group.Label
				if origin := activationLabel(skill.Activation); origin != "" {
					subtitle += " · " + origin
				}
				p.preview.show(key, skill.Name, subtitle, doc.WithHeading(skill.Name), err)
				return
			}
		}
	} else {
		for _, sn := range p.snippets {
			if sn.Key != key {
				continue
			}
			subtitle := activationLabel(sn.Activation)
			if subtitle == "" {
				subtitle = "项目片段"
			}
			p.preview.show(key, sn.Name, subtitle, sn.Body, nil)
			return
		}
		for _, r := range p.retained {
			if r.Key == key {
				p.preview.show(key, r.Name, "本项目保留内容 · "+r.StatusLabel, r.Body, nil)
				return
			}
		}
	}
	p.preview.close()
}
