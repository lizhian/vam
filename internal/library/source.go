package library

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

const sourceMetadata = ".source.json"

type sourceAddress struct {
	Address string `json:"address"`
}

// writeSourceAddress is called on staging directories before publishing them.
func writeSourceAddress(dir, address string) error {
	if domain.ValidRepo(address) {
		return nil
	}
	data, err := json.Marshal(sourceAddress{Address: address})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, sourceMetadata), data, 0o600); err != nil {
		return fmt.Errorf("保存来源地址失败: %w", err)
	}
	return nil
}

// sourceAddress reads URL identity from disk, even with a missing/rebuilt index.
// Invalid metadata leaves the skills visible as local files, never updates them
// from an unverified address.
func (l *Library) sourceAddress(name string) string {
	if repo := domain.RepoOf(name); repo != "" {
		return repo
	}
	address, err := readSourceAddress(filepath.Join(l.config.Root, name))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		log.Printf("library: 来源 %s 的地址元数据不可用: %v", name, err)
		return ""
	}
	return address
}

func readSourceAddress(dir string) (string, error) {
	f, err := storage.OpenLibraryFile(dir, sourceMetadata)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	var metadata sourceAddress
	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", err
	}
	address := metadata.Address
	if !domain.ValidInstallSource(address) || domain.ValidRepo(address) || !domain.MatchesSourceName(filepath.Base(dir), address) {
		return "", fmt.Errorf("地址与来源目录不匹配")
	}
	return address, nil
}
