package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

const sourceMetadata = ".source.json"

type addressRecord struct {
	Address      string `json:"address,omitempty"`
	LocalName    string `json:"localName,omitempty"`
	PreviousName string `json:"previousName,omitempty"`
}

// When a legacy spelling decodes to another legacy-looking name, retain
// the actual former directory name. It proves the layout conversion only.
var errRenamePrepared = errors.New("来源目录正在迁移")

func recordRename(root, old, name string) error {
	if !strings.Contains(name, legacySeparator) {
		return nil
	}
	dir := filepath.Join(root, old)
	if _, err := readAddressFile(dir); errors.Is(err, errRenamePrepared) {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("已有来源地址文件，保留原内容：%s", dir)
	}
	return writeAddressFile(dir, addressRecord{PreviousName: old})
}

func ambiguousLocalName(name string) bool {
	return domain.ValidSkillName(name) && HasLegacySpelling(name)
}

// RecordSourceAddress keeps the address only when the directory name
// alone cannot recover it. An exact, verified address may also come from
// a swap or a current link. An empty address means a confirmed local name.
// Never replace conflicting metadata.
func RecordSourceAddress(dir, address string) error {
	record := addressRecord{Address: address}
	if address == "" {
		name := filepath.Base(dir)
		if !ambiguousLocalName(name) {
			return nil
		}
		record.LocalName = name
	} else if domain.ValidRepo(address) && !strings.Contains(domain.SafeName(address), legacySeparator) {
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
	return writeAddressFile(dir, record)
}

func writeAddressFile(dir string, record addressRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := WriteFileAtomicInDir(filepath.Join(dir, sourceMetadata), data); err != nil {
		return fmt.Errorf("保存来源地址失败: %w", err)
	}
	return nil
}

// ReadSourceAddress resolves the identity used by both catalog paths
// and publication. A file, when present, must agree with its position
// even after the directory was moved to an unambiguous repository name.
func ReadSourceAddress(dir string) (string, error) {
	name := filepath.Base(dir)
	repo := domain.RepoOf(name)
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
	var metadata addressRecord
	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", err
	}
	name := filepath.Base(dir)
	if local := metadata.LocalName; local != "" {
		if local != name || !ambiguousLocalName(local) || metadata.Address != "" || metadata.PreviousName != "" {
			return "", fmt.Errorf("本机来源名称与当前位置或其他记录冲突")
		}
		return "", nil
	}
	if old := metadata.PreviousName; old != "" {
		_, repo := legacySource(old)
		if metadata.Address != "" || !domain.ValidRepo(repo) || !strings.Contains(domain.SafeName(repo), legacySeparator) {
			return "", fmt.Errorf("无法确认来源的旧目录名")
		}
		if old == name {
			return "", errRenamePrepared
		}
		if domain.SafeName(repo) != name {
			return "", fmt.Errorf("旧目录名与当前位置不匹配")
		}
		return repo, nil
	}
	address := metadata.Address
	if !domain.ValidInstallSource(address) || !domain.MatchesSourceName(name, address) {
		return "", fmt.Errorf("地址与来源目录不匹配")
	}
	return address, nil
}
