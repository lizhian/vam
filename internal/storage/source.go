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
	if existing, err := ReadSourceAddress(dir); err == nil {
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

// ReadSourceAddress accepts only metadata agreeing with the directory
// identity, including the old full-hash form used by URL sources.
func ReadSourceAddress(dir string) (string, error) {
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
	if !domain.ValidInstallSource(address) || !domain.MatchesSourceName(filepath.Base(dir), address) {
		return "", fmt.Errorf("地址与来源目录不匹配")
	}
	return address, nil
}
