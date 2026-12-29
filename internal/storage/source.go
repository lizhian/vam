package storage

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

const sourceMetadata = ".source.json"

type sourceAddress struct {
	Address string `json:"address"`
}

// RecordSourceAddress keeps the address only when the directory name
// alone cannot recover it. An exact, verified address may also come from
// a swap or a current link. Never replace conflicting metadata.
func RecordSourceAddress(dir, address string) error {
	if domain.ValidRepo(address) && !strings.Contains(domain.SafeName(address), legacySeparator) {
		return nil
	}
	if existing, err := readAddressFile(dir); err == nil {
		if existing == address {
			return nil
		}
		return fmt.Errorf("来源地址冲突，保留原内容：%s", dir)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("无法确认来源地址，保留原内容 %s：%w", dir, err)
	}
	data, err := json.Marshal(sourceAddress{Address: address})
	if err != nil {
		return err
	}
	if err := WriteFileAtomicInDir(filepath.Join(dir, sourceMetadata), data); err != nil {
		return fmt.Errorf("保存来源地址失败: %w", err)
	}
	return nil
}

// ReadSourceAddress resolves the identity used by both catalog paths
// and publication. Only unambiguous repository names stand on their own.
// An absent marker in older installations is distinct from a conflict.
func ReadSourceAddress(dir string) (string, error) {
	name := filepath.Base(dir)
	repo := domain.RepoOf(name)
	if repo != "" && !strings.Contains(name, legacySeparator) {
		return repo, nil
	}
	address, err := readAddressFile(dir)
	if os.IsNotExist(err) {
		return repo, nil
	}
	if err != nil {
		return "", fmt.Errorf("来源 %s 的地址元数据不可用：%w", name, err)
	}
	return address, nil
}

// Accept only metadata agreeing with the directory identity, including
// the old full-hash form used by URL sources.
func readAddressFile(dir string) (string, error) {
	f, err := OpenLibraryFile(dir, sourceMetadata)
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
	name := filepath.Base(dir)
	if !domain.ValidInstallSource(address) || !domain.MatchesSourceName(name, address) {
		return "", fmt.Errorf("地址与来源目录不匹配")
	}
	return address, nil
}
