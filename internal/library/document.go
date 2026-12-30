package library

import (
	"fmt"
	"io"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

// maxDocumentSize bounds what the window thread reads and parses in one go: a
// skill's document is documentation, and one this large is not one.
const maxDocumentSize = 4 << 20

// Document reads the entry file or another local document linked from it.
func (l *Library) Document(source, skill, file string) (domain.Document, error) {
	dir, err := storage.SkillDirectory(l.config.Root, source, skill)
	if err != nil {
		return domain.Document{}, err
	}
	f, err := storage.OpenLibraryFile(dir, file)
	if err != nil {
		return domain.Document{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return domain.Document{}, err
	}
	tooLarge := func() error { return fmt.Errorf("%s 超过 %d MiB，没有打开", f.Name(), maxDocumentSize>>20) }
	if info.Size() > maxDocumentSize {
		return domain.Document{}, tooLarge()
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDocumentSize+1))
	if err != nil {
		return domain.Document{}, fmt.Errorf("读取 %s 失败: %w", f.Name(), err)
	}
	if len(data) > maxDocumentSize {
		return domain.Document{}, tooLarge()
	}
	return domain.ParseDocument(data, ""), nil
}
